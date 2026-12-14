package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSearchHistoryStore_AppendAndList(t *testing.T) {
	db := newTestDriver(t)
	ctx := context.Background()
	require.NoError(t, db.Init(ctx))

	e := &storage.SearchHistoryEntry{
		ID:             "sh_test01",
		Query:          "find me notes",
		ProfileID:      "prof_abc",
		StrategiesUsed: "fts,vector",
		ResultCount:    5,
		SearchedAt:     time.Now().UTC().Truncate(time.Second),
	}
	require.NoError(t, db.SearchHistory().Append(ctx, e))

	results, err := db.SearchHistory().List(ctx, storage.SearchHistoryFilter{ProfileID: "prof_abc"})
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, e.ID, results[0].ID)
	assert.Equal(t, e.Query, results[0].Query)
	assert.Equal(t, e.StrategiesUsed, results[0].StrategiesUsed)
	assert.Equal(t, e.ResultCount, results[0].ResultCount)
}

func TestSearchHistoryStore_List_Pagination(t *testing.T) {
	db := newTestDriver(t)
	ctx := context.Background()
	require.NoError(t, db.Init(ctx))

	for i := 0; i < 5; i++ {
		require.NoError(t, db.SearchHistory().Append(ctx, &storage.SearchHistoryEntry{
			ID:         "sh_page_" + string(rune('a'+i)),
			Query:      "q",
			ProfileID:  "prof_page",
			SearchedAt: time.Now().UTC().Truncate(time.Second),
		}))
	}

	page1, err := db.SearchHistory().List(ctx, storage.SearchHistoryFilter{
		ProfileID: "prof_page", Limit: 3,
	})
	require.NoError(t, err)
	assert.Len(t, page1, 3)

	all, err := db.SearchHistory().List(ctx, storage.SearchHistoryFilter{ProfileID: "prof_page"})
	require.NoError(t, err)
	assert.Len(t, all, 5)
}

func TestSearchHistoryStore_Clear(t *testing.T) {
	db := newTestDriver(t)
	ctx := context.Background()
	require.NoError(t, db.Init(ctx))

	for _, pid := range []string{"prof_a", "prof_b"} {
		require.NoError(t, db.SearchHistory().Append(ctx, &storage.SearchHistoryEntry{
			ID:         "sh_clr_" + pid,
			Query:      "q",
			ProfileID:  pid,
			SearchedAt: time.Now().UTC().Truncate(time.Second),
		}))
	}

	require.NoError(t, db.SearchHistory().Clear(ctx, storage.SearchHistoryFilter{OwnerPrincipal: storage.OwnerPrincipal, ProfileID: "prof_a"}))

	remaining, err := db.SearchHistory().List(ctx, storage.SearchHistoryFilter{})
	require.NoError(t, err)
	require.Len(t, remaining, 1)
	assert.Equal(t, "prof_b", remaining[0].ProfileID)
}

// Clear with no profile removes every matching entry, those recorded with
// no profile included, and only the filtered principal's.
func TestSearchHistoryStore_ClearAllProfilesOfPrincipal(t *testing.T) {
	db := newTestDriver(t)
	ctx := context.Background()
	require.NoError(t, db.Init(ctx))

	now := time.Now().UTC().Truncate(time.Second)
	for _, e := range []storage.SearchHistoryEntry{
		{ID: "c1", Query: "q", ProfileID: "", OwnerPrincipal: "prn_a", SearchedAt: now},
		{ID: "c2", Query: "q", ProfileID: "work", OwnerPrincipal: "prn_a", SearchedAt: now},
		{ID: "c3", Query: "q", ProfileID: "", OwnerPrincipal: "prn_b", SearchedAt: now},
	} {
		e := e
		require.NoError(t, db.SearchHistory().Append(ctx, &e))
	}

	require.NoError(t, db.SearchHistory().Clear(ctx, storage.SearchHistoryFilter{OwnerPrincipal: "prn_a"}))

	left, err := db.SearchHistory().List(ctx, storage.SearchHistoryFilter{})
	require.NoError(t, err)
	require.Len(t, left, 1)
	assert.Equal(t, "c3", left[0].ID)
}

// Clear naming no principal is refused and removes nothing: an empty
// principal never widens the clear to every principal's entries.
func TestSearchHistoryStore_ClearNamesAPrincipal(t *testing.T) {
	db := newTestDriver(t)
	ctx := context.Background()
	require.NoError(t, db.Init(ctx))

	now := time.Now().UTC().Truncate(time.Second)
	for _, e := range []storage.SearchHistoryEntry{
		{ID: "n1", Query: "q", SearchedAt: now},
		{ID: "n2", Query: "q", OwnerPrincipal: "prn_a", SearchedAt: now},
	} {
		e := e
		require.NoError(t, db.SearchHistory().Append(ctx, &e))
	}

	require.Error(t, db.SearchHistory().Clear(ctx, storage.SearchHistoryFilter{}))
	require.Error(t, db.SearchHistory().Clear(ctx, storage.SearchHistoryFilter{ProfileID: "work"}))

	left, err := db.SearchHistory().List(ctx, storage.SearchHistoryFilter{})
	require.NoError(t, err)
	assert.Len(t, left, 2)
}

// ClearAll removes every principal's entries: with a profile that
// profile's, otherwise all of them, those with no profile included.
func TestSearchHistoryStore_ClearAll(t *testing.T) {
	db := newTestDriver(t)
	ctx := context.Background()
	require.NoError(t, db.Init(ctx))

	now := time.Now().UTC().Truncate(time.Second)
	for _, e := range []storage.SearchHistoryEntry{
		{ID: "a1", Query: "q", ProfileID: "work", SearchedAt: now},
		{ID: "a2", Query: "q", ProfileID: "work", OwnerPrincipal: "prn_a", SearchedAt: now},
		{ID: "a3", Query: "q", ProfileID: "", OwnerPrincipal: "prn_b", SearchedAt: now},
	} {
		e := e
		require.NoError(t, db.SearchHistory().Append(ctx, &e))
	}

	require.NoError(t, db.SearchHistory().ClearAll(ctx, "work"))
	left, err := db.SearchHistory().List(ctx, storage.SearchHistoryFilter{})
	require.NoError(t, err)
	require.Len(t, left, 1)
	assert.Equal(t, "a3", left[0].ID)

	require.NoError(t, db.SearchHistory().ClearAll(ctx, ""))
	left, err = db.SearchHistory().List(ctx, storage.SearchHistoryFilter{})
	require.NoError(t, err)
	assert.Empty(t, left)
}
