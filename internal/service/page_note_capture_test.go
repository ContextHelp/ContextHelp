package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// plainNoteOnPage stores a plain highlight of encAnchorPage and sets the
// page's note in clear, returning the note's version.
func plainNoteOnPage(t *testing.T, svc *Service, drv storage.StorageDriver, id string) int64 {
	t.Helper()
	storeHighlight(t, drv, nil, encAnchorPage, id)
	n, err := svc.SetPageNote(ownerCtx(), encAnchorPage, "written in clear", 0)
	require.NoError(t, err)
	require.NotNil(t, noteRow(t, drv, encAnchorPage), "fixture: the note is plain")
	return n.Version
}

// assertNoteSealed checks the page's note is sealed at rest, with no
// plain row left, and still reads back for the owner at version.
func assertNoteSealed(t *testing.T, svc *Service, drv storage.StorageDriver, version int64) {
	t.Helper()
	assert.Nil(t, noteRow(t, drv, encAnchorPage), "the plain row is gone at rest, before any read")
	sealed := noteRow(t, drv, sealedKeyOf(t, svc, encAnchorPage))
	require.NotNil(t, sealed, "the note is sealed")
	assert.True(t, sealed.Sealed)
	assert.NotContains(t, sealed.Note, "written in clear")
	res := pageNoteOf(ownerCtx(), t, svc, encAnchorPage)
	assert.Equal(t, "written in clear", res.SetNote)
	assert.Equal(t, version, res.SetNoteVersion, "sealing is no new version")
}

// RunEncryptedCaptureSealsPageNote: any encrypted capture of a page,
// not only an encrypted highlight arriving from a peer, seals the
// page's plain set note when it is stored: a locally captured encrypted
// selection (which keeps no anchor) on the raw path and on the worker
// path, and an encrypted inbox capture of the page. Without the key the
// capture fails and nothing is stored beside the plain note. An
// encrypted capture stored any other way is caught by the next read.
func RunEncryptedCaptureSealsPageNote(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	selKey := func(id string) string { return encAnchorPage + storage.SelectionKeyMark + id }

	t.Run("raw encrypted selection", func(t *testing.T) {
		drv := newDriver(t)
		svc, run := encAnchorEnv(t, drv)
		v := plainNoteOnPage(t, svc, drv, "ec-raw-plain")
		id := submitAndRun(t, svc, run, AnalyzeRequest{Content: encAnchorText, Encrypt: true, Raw: true, SourceKey: selKey("ec-raw")}, false)
		// At rest first: an owner read (assertNoAnchor) seals it too.
		assertNoteSealed(t, svc, drv, v)
		assertNoAnchor(t, svc, drv, id)
	})

	t.Run("worker encrypted selection", func(t *testing.T) {
		drv := newDriver(t)
		svc, run := encAnchorEnv(t, drv)
		v := plainNoteOnPage(t, svc, drv, "ec-job-plain")
		id := submitAndRun(t, svc, run, AnalyzeRequest{Content: encAnchorText, Encrypt: true, SourceKey: selKey("ec-job")}, false)
		// At rest first: an owner read (assertNoAnchor) seals it too.
		assertNoteSealed(t, svc, drv, v)
		assertNoAnchor(t, svc, drv, id)
	})

	t.Run("encrypted inbox capture", func(t *testing.T) {
		drv := newDriver(t)
		svc, _ := encAnchorEnv(t, drv)
		v := plainNoteOnPage(t, svc, drv, "ec-inbox-plain")
		obj, err := svc.CaptureToInbox(ownerCtx(), InboxCaptureRequest{Content: encAnchorText, Source: encAnchorPage, Encrypt: true})
		require.NoError(t, err)
		require.True(t, obj.Encrypted, "fixture: the capture is encrypted")
		assertNoteSealed(t, svc, drv, v)
	})

	t.Run("worker with no sealer refuses", func(t *testing.T) {
		drv := newDriver(t)
		svc, run := encAnchorEnvNoSealer(t, drv)
		plainNoteOnPage(t, svc, drv, "ec-nos-plain")
		res, err := svc.AnalyzeSubmission(ownerCtx(), AnalyzeRequest{
			Content: encAnchorText, Encrypt: true, SourceKey: selKey("ec-nos"),
			Type: "text", Pipeline: "regr", Source: encAnchorPage, SuppliedContent: true,
		})
		require.NoError(t, err)
		require.NotEmpty(t, res.JobID)
		got := run(res.JobID, false)
		assert.Equal(t, storage.JobFailed, got.Status, "the capture is refused, not stored beside the plain note")
		assert.NotContains(t, got.Error, encAnchorPage)
		stored, err := drv.Objects().GetBySourceKey(ownerCtx(), selKey("ec-nos"), "")
		require.NoError(t, err)
		assert.Nil(t, stored)
		assert.NotNil(t, noteRow(t, drv, encAnchorPage), "the plain note is left as it was")
	})

	t.Run("without the key fails closed", func(t *testing.T) {
		drv := newDriver(t)
		svc, _ := encAnchorEnv(t, drv)
		plainNoteOnPage(t, svc, drv, "ec-down-plain")
		down := noteSvc(drv, downKeys{memKeys(t)})
		_, err := down.AnalyzeSubmission(ownerCtx(), AnalyzeRequest{
			Content: encAnchorText, Encrypt: true, Raw: true, SourceKey: selKey("ec-down"),
			Type: "text", Source: encAnchorPage, SuppliedContent: true,
		})
		require.ErrorIs(t, err, keys.ErrUnavailable)
		_, err = down.CaptureToInbox(ownerCtx(), InboxCaptureRequest{Content: encAnchorText, Source: encAnchorPage, Encrypt: true})
		require.ErrorIs(t, err, keys.ErrUnavailable)
		stored, err := drv.Objects().GetBySourceKey(ownerCtx(), selKey("ec-down"), "")
		require.NoError(t, err)
		assert.Nil(t, stored, "nothing stored")
		assert.NotNil(t, noteRow(t, drv, encAnchorPage), "the plain note is left as it was")
	})

	t.Run("read path, encrypted capture with no anchor", func(t *testing.T) {
		drv := newDriver(t)
		svc, _ := encAnchorEnv(t, drv)
		v := plainNoteOnPage(t, svc, drv, "ec-read-plain")
		at := time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)
		o := storage.KnowledgeObject{
			ID: "ec-read-enc", Type: "note", RawContent: "sealed selection", SourceKey: selKey("ec-read-enc"),
			ContentHash: "sha256:ec-read-enc", Status: storage.ObjectStatusActive, CreatedAt: at, UpdatedAt: at,
		}
		require.NoError(t, EncryptObject(context.Background(), svc.keyProvider, &o, "", nil))
		require.NoError(t, drv.Objects().Create(ownerCtx(), &o))

		res := pageNoteOf(ownerCtx(), t, svc, encAnchorPage)
		assert.Equal(t, "written in clear", res.SetNote)
		assert.Equal(t, v, res.SetNoteVersion)
		assert.Nil(t, noteRow(t, drv, encAnchorPage), "the read sealed it")
		assert.NotNil(t, noteRow(t, drv, sealedKeyOf(t, svc, encAnchorPage)))
	})
}

func TestEncryptedCaptureSealsPageNote(t *testing.T) {
	RunEncryptedCaptureSealsPageNote(t, storageutil.NewTestDriver)
}
