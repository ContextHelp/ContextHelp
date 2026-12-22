package sqlite_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/bosaccess"
	"github.com/ideacrafterslabs/ctxt/internal/bosobligations"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/sqlite"
)

// TestUpgradedHoldsStayReleasable pins that holds stored at version 92,
// when any caller could name a hold's source, can still be released
// after the upgrade. With an access authority bound, the operator
// releases a third source's hold, and a hold under the authority's
// source, whoever placed it, is released by the authority's release
// obligation naming the object's address and the hold id; the operator
// may not release it, and one with no source key no obligation names.
// With no authority bound, the operator releases every one of them.
func TestUpgradedHoldsStayReleasable(t *testing.T) {
	for name, bound := range map[string]bool{"authority bound": true, "no authority bound": false} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			d := sqlite.OpenAtVersionForTest(t, filepath.Join(t.TempDir(), "v92.db"), 92)
			t.Cleanup(func() { d.Close(ctx) })
			for _, stmt := range []string{
				`INSERT INTO object_holds (id, object_id, source_key, hold_id, source, reason, placed_by, placed_at)
				 VALUES ('h-legal', 'o-legacy', '', 'case-7', 'legal', 'counsel', 'legal', 1000)`,
				`INSERT INTO object_holds (id, object_id, source_key, hold_id, source, reason, placed_by, placed_at)
				 VALUES ('h-bos', 'o-legacy-keyed', 'https://example.com/contract', 'lit-9', 'bos', 'litigation', 'bos', 2000)`,
				`INSERT INTO object_holds (id, object_id, source_key, hold_id, source, reason, placed_by, placed_at)
				 VALUES ('h-bos-bare', 'o-legacy', '', 'lit-bare', 'bos', 'litigation', 'admin', 3000)`,
			} {
				_, err := d.DB().ExecContext(ctx, stmt)
				require.NoError(t, err, "seed v92 holds")
			}
			require.NoError(t, d.MigrateLatestForTest(ctx))
			releaseUpgradedHolds(t, d, bound)
		})
	}
}

// upgradedHoldsService is a service over drv, with an access authority
// bound (its access state held, sharing.authority principal and scope
// set) or none.
func upgradedHoldsService(t *testing.T, drv storage.StorageDriver, bound bool) *service.Service {
	t.Helper()
	if !bound {
		return service.New(drv, nil, nil, nil, "", nil)
	}
	peer, err := bosaccess.Open(bosaccess.DeclaredProfile("test"), &bosaccess.MemStore{}, nil)
	require.NoError(t, err)
	cfg := config.Config{Search: config.DefaultSearchConfig()}
	cfg.Sharing.Authority.Principal = "prn_authority"
	cfg.Sharing.Authority.Scope = "bos://core.business_scopes/business_scopes_00000000000000000000000001"
	return service.NewWithOptions(drv, nil, nil, nil, "", nil, []service.Option{service.WithAuthorityAccess(peer)}, cfg)
}

// releaseUpgradedHolds releases the seeded holds as the upgrade leaves
// them: the third source's by the operator; the authority's, with an
// authority bound, by its release obligation, and with none bound by the
// operator.
func releaseUpgradedHolds(t *testing.T, drv storage.StorageDriver, bound bool) {
	t.Helper()
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	now := time.Now().UTC().Truncate(time.Second)
	for _, o := range []*storage.KnowledgeObject{
		{ID: "o-legacy-keyed", SourceKey: "https://example.com/contract"},
		{ID: "o-legacy"},
	} {
		o.Type, o.Status, o.RawContent, o.TextContent, o.CreatedAt, o.UpdatedAt =
			"document", storage.ObjectStatusActive, "contract", "contract", now, now
		require.NoError(t, drv.Objects().Create(ctx, o))
	}
	svc := upgradedHoldsService(t, drv, bound)
	active := func(holdID string) int {
		got, err := drv.Holds().ListAllActive(ctx, storage.HoldFilter{HoldID: holdID})
		require.NoError(t, err)
		return len(got)
	}

	n, err := svc.ReleaseHold(ctx, service.ReleaseHoldOptions{HoldID: "case-7", ObjectID: "o-legacy", Reason: "settled"})
	require.NoError(t, err, "the operator releases a third source's hold")
	assert.Equal(t, 1, n)
	assert.Zero(t, active("case-7"))

	if !bound {
		for _, holdID := range []string{"lit-9", "lit-bare"} {
			n, err := svc.ReleaseHold(ctx, service.ReleaseHoldOptions{HoldID: holdID, Reason: "no authority"})
			require.NoError(t, err, "with no authority bound the operator releases %s", holdID)
			assert.Equal(t, 1, n, holdID)
			assert.Zero(t, active(holdID), holdID)
		}
		return
	}

	for _, holdID := range []string{"lit-9", "lit-bare"} {
		_, err = svc.ReleaseHold(ctx, service.ReleaseHoldOptions{HoldID: holdID, Reason: "try"})
		require.ErrorIs(t, err, service.ErrHoldAuthority, "the authority's source stays the authority's: %s", holdID)
		assert.Equal(t, 1, active(holdID), holdID)
	}

	rcv := bosobligations.NewReceiver(svc)
	st, code, err := rcv.Apply(ctx, bosobligations.Request{
		ID: "ob-release-legacy", Kind: bosobligations.KindRelease, Hold: "lit-9",
		Subjects: []string{"https://example.com/contract"}, EffectiveAt: now.Format(time.RFC3339),
	})
	require.NoError(t, err)
	assert.Equal(t, 200, code)
	assert.Equal(t, bosobligations.StateApplied, st.State)
	assert.Zero(t, active("lit-9"), "the authority's release obligation releases it")

	// A hold with no source key: an obligation's subject is an address,
	// and no address names it.
	_, _, err = rcv.Apply(ctx, bosobligations.Request{
		ID: "ob-release-bare", Kind: bosobligations.KindRelease, Hold: "lit-bare",
		Subjects: []string{"o-legacy"}, EffectiveAt: now.Format(time.RFC3339),
	})
	require.NoError(t, err)
	assert.Equal(t, 1, active("lit-bare"), "no obligation releases a hold with no source key")
}
