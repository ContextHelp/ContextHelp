package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

func storeCapture(t *testing.T, drv storage.StorageDriver, id, source, key string) {
	t.Helper()
	at := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	require.NoError(t, drv.Objects().Create(ownerCtx(), &storage.KnowledgeObject{ID: id, Type: "note", RawContent: "body " + id,
		Source: source, SourceKey: key, ContentHash: "sha256:" + id, Status: storage.ObjectStatusActive, CreatedAt: at, UpdatedAt: at}))
}

// RunNoteHoldsOnlyWhereANoteIs: only an http or https page address is a
// page, and a page's note holds stop an erasure only while the page has
// a note (or, without the key, may have a sealed one). A held message
// under a shared label does not stop erasing another message with that
// label; a held capture of a page with no note does not stop erasing
// another capture of the page; once the page has a note it does.
func RunNoteHoldsOnlyWhereANoteIs(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	t.Run("label source is no page", func(t *testing.T) {
		drv := newDriver(t)
		svc := noteSvc(drv, memKeys(t))
		storeCapture(t, drv, "lb-1", "slack:general", "slack:general:1")
		storeCapture(t, drv, "lb-2", "slack:general", "slack:general:2")
		_, err := svc.PlaceHold(ownerCtx(), PlaceHoldOptions{ObjectID: "lb-2", HoldID: "lh", Reason: "r"})
		require.NoError(t, err)
		require.NoError(t, svc.CheckEraseBySourceKey(ownerCtx(), "slack:general:1"))
		res, err := svc.EraseBySourceKey(ownerCtx(), EraseBySourceOptions{SourceKey: "slack:general:1"})
		require.NoError(t, err)
		assert.Equal(t, []string{"lb-1"}, res.DeletedIDs)
		_, err = drv.Objects().Get(ownerCtx(), "lb-2")
		require.NoError(t, err, "the held message stays")
		_, err = svc.SetPageNote(ownerCtx(), "slack:general", "n", 0)
		var pe *ParamError
		require.ErrorAs(t, err, &pe, "a set note is for a page address only")
		assert.Empty(t, storage.PagesOf(&storage.KnowledgeObject{Source: "slack:general", SourceKey: "slack:general:2"}))
	})

	t.Run("page with no note", func(t *testing.T) {
		drv := newDriver(t)
		svc := noteSvc(drv, memKeys(t))
		const page = "https://example.com/held-no-note"
		storeHighlight(t, drv, nil, page, "nn-1")
		storeHighlight(t, drv, nil, page, "nn-2")
		_, err := svc.PlaceHold(ownerCtx(), PlaceHoldOptions{ObjectID: "nn-2", HoldID: "lh", Reason: "r"})
		require.NoError(t, err)
		res, err := svc.EraseBySourceKey(ownerCtx(), EraseBySourceOptions{SourceKey: page + storage.SelectionKeyMark + "nn-1"})
		require.NoError(t, err, "no note on the page: its holds are the held capture's own")
		assert.Equal(t, []string{"nn-1"}, res.DeletedIDs)

		storeHighlight(t, drv, nil, page, "nn-3")
		_, err = svc.ReleaseHold(ownerCtx(), ReleaseHoldOptions{ObjectID: "nn-2", HoldID: "lh"})
		require.NoError(t, err)
		_, err = svc.SetPageNote(ownerCtx(), page, "now a note", 0)
		require.NoError(t, err)
		_, err = svc.PlaceHold(ownerCtx(), PlaceHoldOptions{ObjectID: "nn-2", HoldID: "lh2", Reason: "r"})
		require.NoError(t, err)
		_, err = svc.EraseBySourceKey(ownerCtx(), EraseBySourceOptions{SourceKey: page + storage.SelectionKeyMark + "nn-3"})
		require.ErrorIs(t, err, storage.ErrObjectHeld, "the page's note is held with the page")
	})

	t.Run("key down, a sealed note may be the page's", func(t *testing.T) {
		drv := newDriver(t)
		kp := memKeys(t)
		svc := noteSvc(drv, kp)
		const other = "https://example.com/sealed-elsewhere"
		storeHighlight(t, drv, kp, other, "kd-enc")
		_, err := svc.SetPageNote(ownerCtx(), other, "sealed", 0)
		require.NoError(t, err)
		require.True(t, hasSealed(t, drv))
		const page = "https://example.com/held-key-down"
		storeHighlight(t, drv, nil, page, "kd-1")
		storeHighlight(t, drv, nil, page, "kd-2")
		_, err = svc.PlaceHold(ownerCtx(), PlaceHoldOptions{ObjectID: "kd-2", HoldID: "lh", Reason: "r"})
		require.NoError(t, err)
		down := noteSvc(drv, downKeys{kp})
		err = down.CheckEraseBySourceKey(ownerCtx(), page+storage.SelectionKeyMark+"kd-1")
		require.ErrorIs(t, err, storage.ErrObjectHeld, "a sealed note nobody can name may be the page's")
	})

	t.Run("key down, no hold: the check refuses as the erasure does", func(t *testing.T) {
		drv := newDriver(t)
		kp := memKeys(t)
		svc := noteSvc(drv, kp)
		const other = "https://example.com/sealed-elsewhere-unheld"
		storeHighlight(t, drv, kp, other, "ku-enc")
		_, err := svc.SetPageNote(ownerCtx(), other, "sealed", 0)
		require.NoError(t, err)
		require.True(t, hasSealed(t, drv))
		const page = "https://example.com/unheld-key-down"
		storeHighlight(t, drv, nil, page, "ku-1")
		storeCapture(t, drv, "ku-lb", "slack:general", "slack:general:ku")
		down := noteSvc(drv, downKeys{kp})

		key := page + storage.SelectionKeyMark + "ku-1"
		require.ErrorIs(t, down.CheckEraseBySourceKey(ownerCtx(), key), ErrSealedPageNoteUnerasable,
			"the check answers the refusal the erasure answers")
		_, err = down.EraseBySourceKey(ownerCtx(), EraseBySourceOptions{SourceKey: key})
		require.ErrorIs(t, err, ErrSealedPageNoteUnerasable)
		_, err = drv.Objects().Get(ownerCtx(), "ku-1")
		require.NoError(t, err, "nothing is erased")

		// A key that names no page meets no note: the check and the
		// erasure both go ahead.
		require.NoError(t, down.CheckEraseBySourceKey(ownerCtx(), "slack:general:ku"))
		res, err := down.EraseBySourceKey(ownerCtx(), EraseBySourceOptions{SourceKey: "slack:general:ku"})
		require.NoError(t, err)
		assert.Equal(t, []string{"ku-lb"}, res.DeletedIDs)
	})
}

func TestNoteHoldsOnlyWhereANoteIs(t *testing.T) {
	RunNoteHoldsOnlyWhereANoteIs(t, storageutil.NewTestDriver)
}
