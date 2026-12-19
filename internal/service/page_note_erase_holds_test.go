package service

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// RunPageNoteErasureRespectsHolds: a page's set note is held while any
// capture of the page, or the page key itself, is under an active hold.
// Erasing or expiring another capture of the page is then refused
// (storage.ErrObjectHeld), nothing erased, the note kept; once the hold
// is released the erasure deletes the capture and the note.
func RunPageNoteErasureRespectsHolds(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	t.Run("a held capture of the page", func(t *testing.T) {
		drv := newDriver(t)
		svc := noteSvc(drv, memKeys(t))
		const page = "https://example.com/held-sibling"
		h1 := storeHighlight(t, drv, nil, page, "hs-1")
		h2 := storeHighlight(t, drv, nil, page, "hs-2")
		_, err := svc.SetPageNote(ownerCtx(), page, "held page note", 0)
		require.NoError(t, err)
		require.NoError(t, drv.Objects().SetExpiry(ownerCtx(), h1.ID, time.Now().Add(-time.Hour), ""))
		_, err = svc.PlaceHold(ownerCtx(), PlaceHoldOptions{ObjectID: h2.ID, HoldID: "lh-sibling", Reason: "litigation"})
		require.NoError(t, err)

		_, err = svc.EraseBySourceKey(ownerCtx(), EraseBySourceOptions{SourceKey: h1.SourceKey, Tombstone: true})
		require.ErrorIs(t, err, storage.ErrObjectHeld, "by source key")
		_, err = svc.EraseObject(ownerCtx(), h1.ID, "test")
		require.ErrorIs(t, err, storage.ErrObjectHeld, "by id")
		sweep, err := svc.SweepExpired(ownerCtx(), time.Now(), 10)
		require.NoError(t, err)
		assert.Equal(t, 1, sweep.SkippedHeld, "expiry skips it as held")
		assert.Empty(t, sweep.DeletedIDs)

		_, err = drv.Objects().Get(ownerCtx(), h1.ID)
		require.NoError(t, err, "nothing erased")
		require.NotNil(t, noteRow(t, drv, page), "the held page keeps its note")
		erased, err := drv.Tombstones().Exists(ownerCtx(), h1.SourceKey)
		require.NoError(t, err)
		assert.False(t, erased)

		_, err = svc.ReleaseHold(ownerCtx(), ReleaseHoldOptions{ObjectID: h2.ID, HoldID: "lh-sibling", Reason: "settled"})
		require.NoError(t, err)
		res, err := svc.EraseObject(ownerCtx(), h1.ID, "test")
		require.NoError(t, err)
		assert.Equal(t, 1, res.PageNotesDeleted)
		assert.Nil(t, noteRow(t, drv, page))
	})

	t.Run("a hold on the page key", func(t *testing.T) {
		drv := newDriver(t)
		svc := noteSvc(drv, memKeys(t))
		const page = "https://example.com/held-page-key"
		h1 := storeHighlight(t, drv, nil, page, "hp-1")
		_, err := svc.SetPageNote(ownerCtx(), page, "held page note", 0)
		require.NoError(t, err)
		_, err = svc.PlaceHold(ownerCtx(), PlaceHoldOptions{SourceKey: page, HoldID: "lh-page", Reason: "litigation"})
		require.NoError(t, err)

		_, err = svc.EraseBySourceKey(ownerCtx(), EraseBySourceOptions{SourceKey: h1.SourceKey})
		require.ErrorIs(t, err, storage.ErrObjectHeld, "by source key")
		_, err = svc.EraseObject(ownerCtx(), h1.ID, "test")
		require.ErrorIs(t, err, storage.ErrObjectHeld, "by id")
		_, err = drv.Objects().Get(ownerCtx(), h1.ID)
		require.NoError(t, err, "nothing erased")
		require.NotNil(t, noteRow(t, drv, page), "the held page keeps its note")
	})

	t.Run("a held sealed note's page, key down", func(t *testing.T) {
		drv := newDriver(t)
		kp := memKeys(t)
		keyed := noteSvc(drv, kp)
		const page = "https://example.com/held-sealed"
		h1 := storeHighlight(t, drv, kp, page, "hz-1")
		h2 := storeHighlight(t, drv, kp, page, "hz-2")
		_, err := keyed.SetPageNote(ownerCtx(), page, "held sealed note", 0)
		require.NoError(t, err)
		_, err = keyed.PlaceHold(ownerCtx(), PlaceHoldOptions{ObjectID: h2.ID, HoldID: "lh-sealed", Reason: "litigation"})
		require.NoError(t, err)

		down := noteSvc(drv, downKeys{kp})
		_, err = down.EraseObject(ownerCtx(), h1.ID, "test")
		require.ErrorIs(t, err, storage.ErrObjectHeld, "the hold answers before the key")
		require.NotNil(t, noteRow(t, drv, sealedKeyOf(t, keyed, page)))
	})
}

func TestPageNoteErasureRespectsHolds(t *testing.T) {
	RunPageNoteErasureRespectsHolds(t, storageutil.NewTestDriver)
}

// deleteHookObjects runs before once, ahead of the first object delete.
type deleteHookObjects struct {
	storage.ObjectStore
	before func()
	once   sync.Once
}

func (o *deleteHookObjects) Delete(ctx context.Context, id string) error {
	o.once.Do(o.before)
	return o.ObjectStore.Delete(ctx, id)
}

type deleteHookDriver struct {
	storage.StorageDriver
	objs *deleteHookObjects
}

func (d deleteHookDriver) Objects() storage.ObjectStore { return d.objs }

// InstanceKeys passes the wrapped driver's key store through: the
// erasing service names sealed notes with the same key.
func (d deleteHookDriver) InstanceKeys() storage.InstanceKeyStore {
	return d.StorageDriver.(storage.InstanceKeysProvider).InstanceKeys()
}

// RunNoteSetDuringEraseGoes: a note set for the page after the
// erasure's note step and before its object deletes (the page's
// captures are still stored, so the set is allowed) is erased too: the
// erasure leaves no note on the page, plain or sealed.
func RunNoteSetDuringEraseGoes(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	for _, tc := range []struct {
		name     string
		sealed   bool
		bySource bool
	}{
		{"plain note, by source key", false, true},
		{"sealed note, by id", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			drv := newDriver(t)
			kp := memKeys(t)
			keyed := noteSvc(drv, kp)
			page := "https://example.com/reset-" + map[bool]string{true: "sealed", false: "plain"}[tc.sealed]
			var hl storage.KnowledgeObject
			if tc.sealed {
				hl = storeHighlight(t, drv, kp, page, "rs-hl")
			} else {
				hl = storeHighlight(t, drv, nil, page, "rs-hl")
			}
			_, err := keyed.SetPageNote(ownerCtx(), page, "first note", 0)
			require.NoError(t, err)

			set := false
			objs := &deleteHookObjects{ObjectStore: drv.Objects(), before: func() {
				_, err := keyed.SetPageNote(ownerCtx(), page, "RESET-DURING-ERASE", 0)
				require.NoError(t, err, "fixture: the capture is still stored, the set is allowed")
				set = true
			}}
			erasing := noteSvc(deleteHookDriver{StorageDriver: drv, objs: objs}, kp)

			var res *EraseResult
			if tc.bySource {
				res, err = erasing.EraseBySourceKey(ownerCtx(), EraseBySourceOptions{SourceKey: hl.SourceKey})
			} else {
				res, err = erasing.EraseObject(ownerCtx(), hl.ID, "test")
			}
			require.NoError(t, err)
			require.True(t, set, "fixture: the note was set between the note step and the deletes")
			assert.Equal(t, []string{hl.ID}, res.DeletedIDs)
			assert.Nil(t, noteRow(t, drv, page), "no plain note left")
			assert.Nil(t, noteRow(t, drv, sealedKeyOf(t, keyed, page)), "no sealed note left")
			assert.Equal(t, 2, res.PageNotesDeleted, "the first note and the one set during the erase")
		})
	}
}

func TestNoteSetDuringEraseGoes(t *testing.T) {
	RunNoteSetDuringEraseGoes(t, storageutil.NewTestDriver)
}

// RunEraseNamingNoPageSkipsSealedCheck: an object that names no page
// (no source, no source key) can carry no set note, so its erasure, by
// id or by expiry, does not wait for the key while a sealed note is
// stored elsewhere on the instance.
func RunEraseNamingNoPageSkipsSealedCheck(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	drv := newDriver(t)
	kp := memKeys(t)
	keyed := noteSvc(drv, kp)
	const page = "https://example.com/sealed-elsewhere"
	storeHighlight(t, drv, kp, page, "ne-enc")
	_, err := keyed.SetPageNote(ownerCtx(), page, "sealed elsewhere", 0)
	require.NoError(t, err)
	require.True(t, hasSealed(t, drv), "fixture: a sealed note is stored")

	at := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	for _, id := range []string{"ne-byid", "ne-expired"} {
		require.NoError(t, drv.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
			ID: id, Type: "note", RawContent: "names no page " + id, Status: storage.ObjectStatusActive, CreatedAt: at, UpdatedAt: at,
		}))
	}
	require.NoError(t, drv.Objects().SetExpiry(ownerCtx(), "ne-expired", time.Now().Add(-time.Hour), ""))

	down := noteSvc(drv, downKeys{kp})
	res, err := down.EraseObject(ownerCtx(), "ne-byid", "test")
	require.NoError(t, err, "erased while the key is down")
	assert.Equal(t, []string{"ne-byid"}, res.DeletedIDs)
	sweep, err := down.SweepExpired(ownerCtx(), time.Now(), 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"ne-expired"}, sweep.DeletedIDs, "expiry is not stalled")
	assert.Zero(t, sweep.Errors)
	assert.True(t, hasSealed(t, drv), "the sealed note elsewhere is left")
}

func TestEraseNamingNoPageSkipsSealedCheck(t *testing.T) {
	RunEraseNamingNoPageSkipsSealedCheck(t, storageutil.NewTestDriver)
}

// RunPageNoteSetRefusedUnderHold: while the page key or any capture of
// the page is under an active hold, setting and clearing the page's set
// note are refused (storage.ErrObjectHeld) and the stored note is
// unchanged; once the hold is released the note can be set again.
func RunPageNoteSetRefusedUnderHold(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	for _, tc := range []struct {
		name  string
		place func(svc *Service, page string, h2 *storage.KnowledgeObject) PlaceHoldOptions
	}{
		{"a held capture of the page", func(_ *Service, _ string, h2 *storage.KnowledgeObject) PlaceHoldOptions {
			return PlaceHoldOptions{ObjectID: h2.ID, HoldID: "lh-set", Reason: "litigation"}
		}},
		{"a hold on the page key", func(_ *Service, page string, _ *storage.KnowledgeObject) PlaceHoldOptions {
			return PlaceHoldOptions{SourceKey: page, HoldID: "lh-set", Reason: "litigation"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			drv := newDriver(t)
			svc := noteSvc(drv, memKeys(t))
			page := "https://example.com/held-set/" + strings.ReplaceAll(tc.name, " ", "-")
			storeHighlight(t, drv, nil, page, "hset-1")
			h2 := storeHighlight(t, drv, nil, page, "hset-2")
			_, err := svc.SetPageNote(ownerCtx(), page, "HELD-NOTE-CANARY", 0)
			require.NoError(t, err)
			hold := tc.place(svc, page, &h2)
			_, err = svc.PlaceHold(ownerCtx(), hold)
			require.NoError(t, err)

			for _, note := range []string{"overwrite", ""} {
				_, err = svc.SetPageNote(ownerCtx(), page, note, 0)
				require.ErrorIs(t, err, storage.ErrObjectHeld, "note %q", note)
				row := noteRow(t, drv, page)
				require.NotNil(t, row)
				assert.Equal(t, "HELD-NOTE-CANARY", row.Note, "the held note is unchanged")
				assert.Equal(t, int64(1), row.Version)
			}

			rel := ReleaseHoldOptions{ObjectID: hold.ObjectID, SourceKey: hold.SourceKey, HoldID: hold.HoldID, Reason: "settled"}
			_, err = svc.ReleaseHold(ownerCtx(), rel)
			require.NoError(t, err)
			got, err := svc.SetPageNote(ownerCtx(), page, "after release", 0)
			require.NoError(t, err)
			assert.Equal(t, int64(2), got.Version)
		})
	}
}

func TestPageNoteSetRefusedUnderHold(t *testing.T) {
	RunPageNoteSetRefusedUnderHold(t, storageutil.NewTestDriver)
}
