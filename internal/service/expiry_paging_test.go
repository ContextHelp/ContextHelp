package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/sqlite"
)

// expiringNote creates note id expiring at at under scope.
func expiringNote(t *testing.T, drv *sqlite.Driver, id, scope string, at time.Time) {
	t.Helper()
	mustCreateExpiryObj(t, drv, &storage.KnowledgeObject{
		ID: id, Type: "note", RawContent: "mail bob@example.com", Status: storage.ObjectStatusActive,
		ExpiresAt: &at, ExpiryScope: scope, CreatedAt: at, UpdatedAt: at,
	})
}

func stays(t *testing.T, drv *sqlite.Driver, kind, id string, at time.Time) {
	t.Helper()
	ctx := ownerCtx()
	if kind == "sealed" {
		expiringNote(t, drv, id, "emails", at)
		p, err := keys.NewMemory("k1")
		require.NoError(t, err)
		obj, err := drv.Objects().Get(ctx, id)
		require.NoError(t, err)
		require.NoError(t, EncryptObject(ctx, p, obj, "", nil))
		require.NoError(t, drv.Objects().Update(ctx, obj))
		return
	}
	if kind == "partial" {
		expiringNote(t, drv, id, "emails", at)
		return
	}
	expiringNote(t, drv, id, "", at)
	_, err := drv.Holds().Place(ctx, &storage.ObjectHold{ID: "hold-" + id, ObjectID: id, HoldID: "hold-" + id, Source: "test", PlacedBy: "t", PlacedAt: at})
	require.NoError(t, err)
}

// Rows a sweep leaves in place do not use up its limit: expiry goes on
// past them.
func TestSweepExpired_RowsLeftInPlaceDoNotFillTheBatch(t *testing.T) {
	for _, kind := range []string{"partial", "sealed", "held"} {
		t.Run(kind, func(t *testing.T) {
			svc, drv, _ := newEraseTestService(t)
			ctx := ownerCtx()
			now := time.Now().UTC().Truncate(time.Second)
			for i := range 3 {
				stays(t, drv, kind, fmt.Sprintf("stuck-%d", i), now.Add(-time.Hour))
			}
			expiringNote(t, drv, "due", "", now.Add(-time.Minute))

			if kind == "sealed" {
				svc.AllowPartialExpiry()
			}
			res, err := svc.SweepExpired(ctx, now, 3)
			require.NoError(t, err)
			assert.Equal(t, []string{"due"}, res.DeletedIDs)
			assert.Equal(t, 4, res.Checked)
			assert.Equal(t, 3, res.SkippedHeld+res.Errors+res.PartialLeft)
		})
	}
}

// Rows with one expiry time that straddle a page are each seen once.
func TestSweepExpired_EqualExpiryAcrossPages(t *testing.T) {
	svc, drv, _ := newEraseTestService(t)
	ctx := ownerCtx()
	now := time.Now().UTC().Truncate(time.Second)
	at := now.Add(-time.Hour)
	want := []string{}
	for i := range 7 {
		id := fmt.Sprintf("row-%d", i)
		if i%2 == 0 {
			stays(t, drv, "held", id, at)
			continue
		}
		expiringNote(t, drv, id, "", at)
		want = append(want, id)
	}
	res, err := svc.SweepExpired(ctx, now, 4)
	require.NoError(t, err)
	assert.Equal(t, want, res.DeletedIDs)
	assert.Equal(t, 7, res.Checked)
	assert.Equal(t, 4, res.SkippedHeld)
}

// A sweep examines a bounded number of rows and the next one goes on from
// there, then starts over once the list ends.
func TestSweepExpired_BoundedAndResumed(t *testing.T) {
	svc, drv, _ := newEraseTestService(t)
	svc.expiryExamineMax = 4
	ctx := ownerCtx()
	now := time.Now().UTC().Truncate(time.Second)
	for i := range 6 {
		stays(t, drv, "held", fmt.Sprintf("stuck-%d", i), now.Add(-time.Hour))
	}
	expiringNote(t, drv, "due", "", now.Add(-time.Minute))

	res, err := svc.SweepExpired(ctx, now, 2)
	require.NoError(t, err)
	assert.Equal(t, 4, res.Checked)
	assert.Empty(t, res.DeletedIDs)

	res, err = svc.SweepExpired(ctx, now, 2)
	require.NoError(t, err)
	assert.Equal(t, 3, res.Checked)
	assert.Equal(t, []string{"due"}, res.DeletedIDs)

	res, err = svc.SweepExpired(ctx, now, 2)
	require.NoError(t, err)
	assert.Equal(t, 4, res.Checked, "the list ended: from the front again")
}

// Rows that go while a sweep pages through the list are neither errors
// nor a reason to skip the ones after them.
func TestSweepExpired_RowsDeletedWhilePaging(t *testing.T) {
	_, drv, _ := newEraseTestService(t)
	ctx := ownerCtx()
	now := time.Now().UTC().Truncate(time.Second)
	for i := range 6 {
		expiringNote(t, drv, fmt.Sprintf("row-%d", i), "", now.Add(time.Duration(i-10)*time.Minute))
	}
	// Another writer deletes a listed row and one on the next page.
	gone := &deleteAfterFirstPage{StorageDriver: drv, ids: []string{"row-1", "row-3"}}
	svc := New(gone, nil, nil, nil, "", nil)

	res, err := svc.SweepExpired(ctx, now, 2)
	require.NoError(t, err)
	assert.Zero(t, res.Errors)
	assert.Equal(t, []string{"row-0", "row-2"}, res.DeletedIDs)

	res, err = svc.SweepExpired(ctx, now, 10)
	require.NoError(t, err)
	assert.Zero(t, res.Errors)
	assert.Equal(t, []string{"row-4", "row-5"}, res.DeletedIDs)
}

// deleteAfterFirstPage deletes ids once the first page has been listed.
type deleteAfterFirstPage struct {
	storage.StorageDriver
	ids    []string
	listed bool
}

func (d *deleteAfterFirstPage) Objects() storage.ObjectStore {
	return deletingList{ObjectStore: d.StorageDriver.Objects(), d: d}
}

type deletingList struct {
	storage.ObjectStore
	d *deleteAfterFirstPage
}

func (l deletingList) ListExpired(ctx context.Context, now time.Time, after storage.ExpiryCursor, limit int) ([]*storage.KnowledgeObject, error) {
	objs, err := l.ObjectStore.ListExpired(ctx, now, after, limit)
	if err != nil || l.d.listed {
		return objs, err
	}
	l.d.listed = true
	for _, id := range l.d.ids {
		if err := l.Delete(ctx, id); err != nil {
			return nil, err
		}
	}
	return objs, nil
}
