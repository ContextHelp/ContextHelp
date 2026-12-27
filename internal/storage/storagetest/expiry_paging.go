package storagetest

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// ExpiryPagingConformance pins the order and the cursor of ListExpired:
// by expiry time then id, each row once across pages, rows of one time
// that straddle a page included, and rows deleted on the way skipped.
func ExpiryPagingConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	objs := drv.Objects()
	now := time.Now().UTC().Truncate(time.Second)
	early, late := now.Add(-2*time.Hour), now.Add(-time.Hour)
	create := func(id string, at time.Time) {
		require.NoError(t, objs.Create(ctx, &storage.KnowledgeObject{ID: id, Type: restrictedVisibleType,
			RawContent: "x", ExpiresAt: &at, CreatedAt: now, UpdatedAt: now}))
	}
	// Created out of order: ids decide within one time.
	for _, i := range []int{3, 0, 4, 2, 1} {
		create("page-late-"+strconv.Itoa(i), late)
	}
	create("page-early", early)
	create("page-future", now.Add(time.Hour))
	want := make([]string, 0, 6)
	want = append(want, "page-early")
	for i := range 5 {
		want = append(want, "page-late-"+strconv.Itoa(i))
	}

	var got []string
	var after storage.ExpiryCursor
	for range 10 {
		page, err := objs.ListExpired(ctx, now, after, 2)
		require.NoError(t, err)
		if len(page) == 0 {
			break
		}
		for _, o := range page {
			got = append(got, o.ID)
		}
		after = storage.ExpiryCursorOf(page[len(page)-1])
	}
	assert.Equal(t, want, got)

	first, err := objs.ListExpired(ctx, now, storage.ExpiryCursor{}, 3)
	require.NoError(t, err)
	require.Len(t, first, 3)
	after = storage.ExpiryCursorOf(first[2])
	require.NoError(t, objs.Delete(ctx, first[2].ID))
	require.NoError(t, objs.Delete(ctx, "page-late-2"))
	rest, err := objs.ListExpired(ctx, now, after, 0)
	require.NoError(t, err)
	got = make([]string, 0, len(rest))
	for _, o := range rest {
		got = append(got, o.ID)
	}
	assert.Equal(t, []string{"page-late-3", "page-late-4"}, got, "after a cursor whose row is gone")
}
