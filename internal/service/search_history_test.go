package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// seedClearHistory records two owner searches (one under profile work)
// and two of the writer principal's (one under work), straight into the
// driver.
func seedClearHistory(t *testing.T, driver storage.StorageDriver) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	for _, e := range []storage.SearchHistoryEntry{
		{ID: "sh_own1", Query: "owner q", SearchedAt: now},
		{ID: "sh_own2", Query: "owner work q", ProfileID: "work", SearchedAt: now},
		{ID: "sh_wr1", Query: "writer q", OwnerPrincipal: jpWriter, SearchedAt: now},
		{ID: "sh_wr2", Query: "writer work q", ProfileID: "work", OwnerPrincipal: jpWriter, SearchedAt: now},
	} {
		e := e
		require.NoError(t, driver.SearchHistory().Append(context.Background(), &e))
	}
}

func historyLeft(t *testing.T, driver storage.StorageDriver) []string {
	t.Helper()
	all, err := driver.SearchHistory().List(context.Background(), storage.SearchHistoryFilter{})
	require.NoError(t, err)
	ids := make([]string, 0, len(all))
	for _, e := range all {
		ids = append(ids, e.ID)
	}
	return ids
}

// The owner's clear removes the owner's own searches only: one
// profile's, or all of them; another principal's stay.
func TestClearSearchHistory_OwnerClearsOwnOnly(t *testing.T) {
	svc, driver := jpEnv(t)
	seedClearHistory(t, driver)

	require.NoError(t, svc.ClearSearchHistory(ownerCtx(), HistoryClear{ProfileID: "work"}))
	assert.ElementsMatch(t, []string{"sh_own1", "sh_wr1", "sh_wr2"}, historyLeft(t, driver))

	require.NoError(t, svc.ClearSearchHistory(ownerCtx(), HistoryClear{}))
	assert.ElementsMatch(t, []string{"sh_wr1", "sh_wr2"}, historyLeft(t, driver))
}

// With AllPrincipals the owner's clear removes every principal's
// searches: one profile's, or all of them.
func TestClearSearchHistory_OwnerAllPrincipals(t *testing.T) {
	svc, driver := jpEnv(t)
	seedClearHistory(t, driver)

	require.NoError(t, svc.ClearSearchHistory(ownerCtx(), HistoryClear{ProfileID: "work", AllPrincipals: true}))
	assert.ElementsMatch(t, []string{"sh_own1", "sh_wr1"}, historyLeft(t, driver))

	require.NoError(t, svc.ClearSearchHistory(ownerCtx(), HistoryClear{AllPrincipals: true}))
	assert.Empty(t, historyLeft(t, driver))
}

// Another principal clears its own searches; AllPrincipals is refused
// for it as every owner-only write is (ErrRestrictedViewer), and removes
// nothing. A context with no viewer is refused either way.
func TestClearSearchHistory_OtherPrincipal(t *testing.T) {
	svc, driver := jpEnv(t)
	seedClearHistory(t, driver)
	ctx := writerCtx(t, driver)

	err := svc.ClearSearchHistory(ctx, HistoryClear{AllPrincipals: true})
	require.ErrorIs(t, err, storage.ErrRestrictedViewer)
	assert.Len(t, historyLeft(t, driver), 4)

	for _, req := range []HistoryClear{{}, {AllPrincipals: true}} {
		require.ErrorIs(t, svc.ClearSearchHistory(context.Background(), req), storage.ErrRestrictedViewer, "%+v", req)
	}
	assert.Len(t, historyLeft(t, driver), 4)

	require.NoError(t, svc.ClearSearchHistory(ctx, HistoryClear{}))
	assert.ElementsMatch(t, []string{"sh_own1", "sh_own2"}, historyLeft(t, driver))
}

// A search the owner runs is recorded as the owner principal's.
func TestAppendSearchHistory_OwnerPrincipal(t *testing.T) {
	svc, driver := jpEnv(t)
	require.NoError(t, svc.AppendSearchHistory(ownerCtx(), "q", "", "fts", 1))
	all, err := driver.SearchHistory().List(context.Background(), storage.SearchHistoryFilter{})
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.Equal(t, storage.OwnerPrincipal, all[0].OwnerPrincipal)
}
