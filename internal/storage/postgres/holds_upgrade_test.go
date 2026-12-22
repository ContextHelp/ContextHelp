//go:build integration

package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/bosobligations"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	pgdrv "github.com/ideacrafterslabs/ctxt/internal/storage/postgres"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// TestPgUpgradedHoldsStayReleasable mirrors the SQLite upgrade test:
// holds stored at version 73, when any caller could name a hold's
// source, can still be released after the upgrade. The operator releases
// a third source's hold; a hold under the authority's source, whoever
// placed it, is released by the authority's release obligation naming
// the object's address and the hold id, and not by the operator.
func TestPgUpgradedHoldsStayReleasable(t *testing.T) {
	ctx := context.Background()
	dsn, _ := freshDatabaseDSN(t)
	drv, err := pgdrv.New(dsn, storageutil.NewTestBlobStore(t))
	require.NoError(t, err)
	t.Cleanup(func() { drv.Close(context.Background()) })
	require.NoError(t, drv.MigrateThroughForTest(ctx, 73))
	_, err = drv.DB().ExecContext(ctx, `INSERT INTO object_holds (id, object_id, source_key, hold_id, source, reason, placed_by, placed_at) VALUES
		('h-legal', 'o-legacy', '', 'case-7', 'legal', 'counsel', 'legal', NOW()),
		('h-bos', 'o-legacy-keyed', 'https://example.com/contract', 'lit-9', 'bos', 'litigation', 'bos', NOW())`)
	require.NoError(t, err, "seed v73 holds")
	require.NoError(t, drv.Migrate(ctx))

	octx := sharing.WithViewer(ctx, sharing.Unrestricted)
	now := time.Now().UTC().Truncate(time.Second)
	require.NoError(t, drv.Objects().Create(octx, &storage.KnowledgeObject{
		ID: "o-legacy-keyed", Type: "document", Status: storage.ObjectStatusActive, RawContent: "contract",
		TextContent: "contract", SourceKey: "https://example.com/contract", CreatedAt: now, UpdatedAt: now,
	}))
	svc := service.New(drv, nil, nil, nil, "", nil)
	active := func(holdID string) int {
		got, err := drv.Holds().ListAllActive(octx, storage.HoldFilter{HoldID: holdID})
		require.NoError(t, err)
		return len(got)
	}

	n, err := svc.ReleaseHold(octx, service.ReleaseHoldOptions{HoldID: "case-7", ObjectID: "o-legacy", Reason: "settled"})
	require.NoError(t, err, "the operator releases a third source's hold")
	assert.Equal(t, 1, n)
	assert.Zero(t, active("case-7"))

	_, err = svc.ReleaseHold(octx, service.ReleaseHoldOptions{HoldID: "lit-9", Reason: "try"})
	require.ErrorIs(t, err, service.ErrHoldAuthority, "the authority's source stays the authority's")
	assert.Equal(t, 1, active("lit-9"))

	st, code, err := bosobligations.NewReceiver(svc).Apply(octx, bosobligations.Request{
		ID: "ob-release-legacy", Kind: bosobligations.KindRelease, Hold: "lit-9",
		Subjects: []string{"https://example.com/contract"}, EffectiveAt: now.Format(time.RFC3339),
	})
	require.NoError(t, err)
	assert.Equal(t, 200, code)
	assert.Equal(t, bosobligations.StateApplied, st.State)
	assert.Zero(t, active("lit-9"), "the authority's release obligation releases it")
}
