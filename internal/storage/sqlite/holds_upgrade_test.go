package sqlite_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/bosobligations"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/sqlite"
)

// TestUpgradedHoldsStayReleasable pins that holds stored at version 92,
// when any caller could name a hold's source, can still be released
// after the upgrade: the operator releases a third source's hold, and a
// hold under the authority's source, whoever placed it, is released by
// the authority's release obligation naming the object's address and the
// hold id. The operator still may not release the authority's hold.
func TestUpgradedHoldsStayReleasable(t *testing.T) {
	ctx := context.Background()
	d := sqlite.OpenAtVersionForTest(t, filepath.Join(t.TempDir(), "v92.db"), 92)
	t.Cleanup(func() { d.Close(ctx) })
	for _, stmt := range []string{
		`INSERT INTO object_holds (id, object_id, source_key, hold_id, source, reason, placed_by, placed_at)
		 VALUES ('h-legal', 'o-legacy', '', 'case-7', 'legal', 'counsel', 'legal', 1000)`,
		`INSERT INTO object_holds (id, object_id, source_key, hold_id, source, reason, placed_by, placed_at)
		 VALUES ('h-bos', 'o-legacy-keyed', 'https://example.com/contract', 'lit-9', 'bos', 'litigation', 'bos', 2000)`,
	} {
		_, err := d.DB().ExecContext(ctx, stmt)
		require.NoError(t, err, "seed v92 holds")
	}
	require.NoError(t, d.MigrateLatestForTest(ctx))
	releaseUpgradedHolds(t, d)
}

// releaseUpgradedHolds releases the two seeded holds as the upgrade
// leaves them: the third source's by the operator, the authority's by
// its release obligation.
func releaseUpgradedHolds(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	now := time.Now().UTC().Truncate(time.Second)
	require.NoError(t, drv.Objects().Create(ctx, &storage.KnowledgeObject{
		ID: "o-legacy-keyed", Type: "document", Status: storage.ObjectStatusActive, RawContent: "contract",
		TextContent: "contract", SourceKey: "https://example.com/contract", CreatedAt: now, UpdatedAt: now,
	}))
	svc := service.New(drv, nil, nil, nil, "", nil)
	active := func(holdID string) int {
		got, err := drv.Holds().ListAllActive(ctx, storage.HoldFilter{HoldID: holdID})
		require.NoError(t, err)
		return len(got)
	}

	n, err := svc.ReleaseHold(ctx, service.ReleaseHoldOptions{HoldID: "case-7", ObjectID: "o-legacy", Reason: "settled"})
	require.NoError(t, err, "the operator releases a third source's hold")
	assert.Equal(t, 1, n)
	assert.Zero(t, active("case-7"))

	_, err = svc.ReleaseHold(ctx, service.ReleaseHoldOptions{HoldID: "lit-9", Reason: "try"})
	require.ErrorIs(t, err, service.ErrHoldAuthority, "the authority's source stays the authority's")
	assert.Equal(t, 1, active("lit-9"))

	st, code, err := bosobligations.NewReceiver(svc).Apply(ctx, bosobligations.Request{
		ID: "ob-release-legacy", Kind: bosobligations.KindRelease, Hold: "lit-9",
		Subjects: []string{"https://example.com/contract"}, EffectiveAt: now.Format(time.RFC3339),
	})
	require.NoError(t, err)
	assert.Equal(t, 200, code)
	assert.Equal(t, bosobligations.StateApplied, st.State)
	assert.Zero(t, active("lit-9"), "the authority's release obligation releases it")
}
