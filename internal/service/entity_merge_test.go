package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func seedEntity(t *testing.T, svc *Service, slug, title string, aliases []string, age time.Duration) {
	t.Helper()
	ns := slug[:indexByte(slug, '/')]
	at := time.Now().Add(-age)
	require.NoError(t, svc.store.Entities().Upsert(ownerCtx(), &storage.Entity{
		Slug: slug, Title: title, Namespace: ns, Aliases: aliases,
		ContentStatus: storage.ContentStatusFull, CreatedAt: at, UpdatedAt: at,
	}))
}

func indexByte(s string, b byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == b {
			return i
		}
	}
	return -1
}

func TestMergeEntitiesDryRunWritesNothing(t *testing.T) {
	svc := newFanOutService(t)
	ctx := ownerCtx()
	seedEntity(t, svc, "concept/germany", "Germany", nil, 2*time.Hour)
	seedEntity(t, svc, "concept/allemagne", "Allemagne", nil, time.Hour)

	res, err := svc.MergeEntities(ctx, "concept/allemagne", "concept/germany", true)
	require.NoError(t, err)
	assert.True(t, res.DryRun)
	assert.False(t, res.Merged)
	assert.Equal(t, storage.MergeManual, res.Method)
	e, _ := svc.GetEntity(ctx, "concept/allemagne")
	assert.Empty(t, e.MergedInto, "a dry run changes nothing")

	res, err = svc.MergeEntities(ctx, "concept/allemagne", "concept/germany", false)
	require.NoError(t, err)
	assert.True(t, res.Merged)
	e, _ = svc.GetEntity(ctx, "concept/allemagne")
	assert.Equal(t, "concept/germany", e.MergedInto)
}

func TestMergeEntitiesRefusals(t *testing.T) {
	svc := newFanOutService(t)
	ctx := ownerCtx()
	seedEntity(t, svc, "org/orange", "Orange", nil, time.Hour)
	seedEntity(t, svc, "concept/orange", "Orange", nil, time.Hour)

	// The namespace gate holds for a dry run too: it is refused before anything is written.
	for _, dry := range []bool{true, false} {
		_, err := svc.MergeEntities(ctx, "concept/orange", "org/orange", dry)
		require.ErrorIs(t, err, storage.ErrCrossNamespace, "dry=%v", dry)
	}
	_, err := svc.MergeEntities(ctx, "concept/orange", "concept/nothing", false)
	require.ErrorIs(t, err, storage.ErrNotFound)
	e, _ := svc.GetEntity(ctx, "concept/orange")
	assert.Empty(t, e.MergedInto)
}

func TestUnmergeEntityAndDryRun(t *testing.T) {
	svc := newFanOutService(t)
	ctx := ownerCtx()
	seedEntity(t, svc, "concept/germany", "Germany", nil, 2*time.Hour)
	seedEntity(t, svc, "concept/allemagne", "Allemagne", nil, time.Hour)
	_, err := svc.MergeEntities(ctx, "concept/allemagne", "concept/germany", false)
	require.NoError(t, err)

	res, err := svc.UnmergeEntity(ctx, "concept/allemagne", true)
	require.NoError(t, err)
	assert.True(t, res.DryRun)
	assert.Equal(t, "concept/germany", res.Winner)
	e, _ := svc.GetEntity(ctx, "concept/allemagne")
	assert.Equal(t, "concept/germany", e.MergedInto, "a dry run changes nothing")

	_, err = svc.UnmergeEntity(ctx, "concept/allemagne", false)
	require.NoError(t, err)
	e, _ = svc.GetEntity(ctx, "concept/allemagne")
	assert.Empty(t, e.MergedInto)
	_, err = svc.UnmergeEntity(ctx, "concept/allemagne", false)
	require.ErrorIs(t, err, storage.ErrNotMerged)
	_, err = svc.UnmergeEntity(ctx, "concept/nothing", false)
	require.ErrorIs(t, err, storage.ErrNotFound)
}

func TestAutoMergeEntitiesListsThenApplies(t *testing.T) {
	svc := newFanOutService(t)
	ctx := ownerCtx()
	seedEntity(t, svc, "concept/germany", "Germany", []string{"Allemagne"}, 3*time.Hour)
	seedEntity(t, svc, "concept/allemagne", "Allemagne", nil, time.Hour)
	seedEntity(t, svc, "org/orange", "Orange", nil, time.Hour)
	seedEntity(t, svc, "concept/orange", "Orange", nil, time.Hour)

	dry, err := svc.AutoMergeEntities(ctx, "", true)
	require.NoError(t, err)
	require.Len(t, dry, 1)
	assert.Equal(t, "concept/allemagne", dry[0].Loser)
	assert.False(t, dry[0].Merged)
	e, _ := svc.GetEntity(ctx, "concept/allemagne")
	assert.Empty(t, e.MergedInto)

	done, err := svc.AutoMergeEntities(ctx, "", false)
	require.NoError(t, err)
	require.Len(t, done, 1)
	assert.True(t, done[0].Merged)
	e, _ = svc.GetEntity(ctx, "concept/allemagne")
	assert.Equal(t, "concept/germany", e.MergedInto)
	for _, slug := range []string{"org/orange", "concept/orange"} {
		e, _ = svc.GetEntity(ctx, slug)
		assert.Empty(t, e.MergedInto, "%s: the false friends stay apart", slug)
	}
}

func TestEntityLabelsReadsThroughTheDotForm(t *testing.T) {
	svc := newFanOutService(t)
	seedEntity(t, svc, "concept/germany", "Germany", []string{"Allemagne"}, time.Hour)
	labels, err := svc.EntityLabels(ownerCtx(), "@concept.germany")
	require.NoError(t, err)
	assert.NotEmpty(t, labels)
	_, err = svc.EntityLabels(ownerCtx(), "concept/nothing")
	require.ErrorIs(t, err, storage.ErrNotFound)
}
