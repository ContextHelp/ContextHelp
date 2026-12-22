package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const reViewer = "prn_re_viewer"

// restrictedEraseEnv is a service over drv with a restricted viewer
// that sees every note object and nothing else.
func restrictedEraseEnv(t *testing.T, drv storage.StorageDriver) (*Service, context.Context) {
	t.Helper()
	svc := noteSvc(drv, memKeys(t))
	sharingtest.EnsurePrincipal(t, drv, reViewer, storage.PrincipalKindPerson, authn.RoleReader)
	sharingtest.Grant(t, drv, sharing.Policy{Name: "re-notes", Data: "type==note", Fields: map[string][]string{"note": {sharing.FieldAll}}}, reViewer)
	v, err := sharing.CompileFor(context.Background(), drv.Sharing(), reViewer, "", time.Now())
	require.NoError(t, err)
	return svc, sharing.WithViewer(context.Background(), v)
}

// assertNothingHidden fails when text names any hidden detail.
func assertNothingHidden(t *testing.T, text string, hidden ...string) {
	t.Helper()
	for _, h := range hidden {
		assert.NotContains(t, text, h)
	}
}

// RunRestrictedEraseLeavesPageNotes: a restricted caller's erasure never
// touches a set note and never learns one, or a hold on what it cannot
// see, exists: by source key, by id, and the hold check. Its result
// counts no note. The owner's erasure keeps the full behaviour.
func RunRestrictedEraseLeavesPageNotes(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	drv := newDriver(t)
	svc, viewer := restrictedEraseEnv(t, drv)
	const page = "https://example.com/restricted-erase"
	hl := storeHighlight(t, drv, nil, page, "re-h1")
	at := time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)
	require.NoError(t, drv.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
		ID: "re-hid", Type: "contact", RawContent: "hidden", Source: page, SourceKey: page,
		ContentHash: "sha256:re-hid", Status: storage.ObjectStatusInbox, CreatedAt: at, UpdatedAt: at,
	}))
	_, err := svc.SetPageNote(ownerCtx(), page, "owner note", 0)
	require.NoError(t, err)
	hidden := []string{"re-hid", "lh-secret", "secret case", "owner note"}

	noteKept := func(t *testing.T) {
		t.Helper()
		row := noteRow(t, drv, page)
		require.NotNil(t, row, "the owner's note is kept")
		assert.Equal(t, "owner note", row.Note)
	}

	t.Run("by source key, nothing visible matched", func(t *testing.T) {
		res, err := svc.EraseBySourceKey(viewer, EraseBySourceOptions{SourceKey: page})
		require.NoError(t, err)
		assert.Zero(t, res.PageNotesDeleted, "a restricted erase claims no note")
		noteKept(t)
	})

	_, err = svc.PlaceHold(ownerCtx(), PlaceHoldOptions{ObjectID: "re-hid", HoldID: "lh-secret", Reason: "secret case"})
	require.NoError(t, err)

	t.Run("by source key, hidden capture held", func(t *testing.T) {
		res, err := svc.EraseBySourceKey(viewer, EraseBySourceOptions{SourceKey: page})
		require.NoError(t, err, "a hold on what the caller cannot see is not its refusal")
		body, jerr := json.Marshal(res)
		require.NoError(t, jerr)
		assertNothingHidden(t, string(body), hidden...)
		assert.Zero(t, res.PageNotesDeleted)
		noteKept(t)
	})

	// A restricted caller that matches a capture it can see is refused at
	// the hold check: holds are the owner's to read. The refusal names
	// nothing hidden and the note is kept.
	t.Run("by source key of a visible capture", func(t *testing.T) {
		res, err := svc.EraseBySourceKey(viewer, EraseBySourceOptions{SourceKey: hl.SourceKey})
		require.ErrorIs(t, err, storage.ErrRestrictedViewer)
		assert.Nil(t, res)
		assertNothingHidden(t, err.Error(), hidden...)
		stored, gerr := drv.Objects().Get(ownerCtx(), hl.ID)
		require.NoError(t, gerr)
		assert.NotNil(t, stored, "the visible capture is not erased")
		noteKept(t)
	})

	t.Run("hold check", func(t *testing.T) {
		err := svc.CheckEraseBySourceKey(viewer, page)
		require.NoError(t, err)
		require.NoError(t, svc.SealedPageNotesErasable(viewer))
	})

	t.Run("by id", func(t *testing.T) {
		res, err := svc.EraseObject(viewer, hl.ID, "test")
		require.ErrorIs(t, err, storage.ErrRestrictedViewer, "refused at the hold check, as by source key")
		assert.Nil(t, res)
		assertNothingHidden(t, err.Error(), hidden...)
		stored, gerr := drv.Objects().Get(ownerCtx(), hl.ID)
		require.NoError(t, gerr)
		assert.NotNil(t, stored, "the visible capture is not erased")
		noteKept(t)
	})

	t.Run("owner keeps the full behaviour", func(t *testing.T) {
		_, err := svc.EraseBySourceKey(ownerCtx(), EraseBySourceOptions{SourceKey: page})
		require.ErrorIs(t, err, storage.ErrObjectHeld)
		_, err = svc.ReleaseHold(ownerCtx(), ReleaseHoldOptions{ObjectID: "re-hid", HoldID: "lh-secret"})
		require.NoError(t, err)
		res, err := svc.EraseBySourceKey(ownerCtx(), EraseBySourceOptions{SourceKey: page})
		require.NoError(t, err)
		assert.Equal(t, 1, res.PageNotesDeleted)
		assert.Nil(t, noteRow(t, drv, page))
	})
}

func TestRestrictedEraseLeavesPageNotes(t *testing.T) {
	RunRestrictedEraseLeavesPageNotes(t, storageutil.NewTestDriver)
}
