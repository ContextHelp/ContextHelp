package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// pageNoteOf reads the set note the owner's page lookup carries.
func pageNoteOf(ctx context.Context, t *testing.T, svc *Service, source string) PageHighlightsResult {
	t.Helper()
	res, err := svc.PageHighlights(ctx, source, "")
	require.NoError(t, err)
	return res
}

// The owner sets a page's set note, reads it back with the page's
// highlights, replaces it and clears it with an empty one; the store
// holds one plain row keyed by the page, each write the next version.
func TestSetPageNote_OwnerSetsReplacesClears(t *testing.T) {
	svc, driver := pcEnv(t)

	got, err := svc.SetPageNote(ownerCtx(), pcPage, "why these three matter", 0)
	require.NoError(t, err)
	assert.Equal(t, PageNote{Source: pcPage, Note: "why these three matter", Version: 1}, got)
	assert.Equal(t, "why these three matter", pageNoteOf(ownerCtx(), t, svc, pcPage).SetNote)
	row, err := driver.PageNotes().Get(context.Background(), pcPage)
	require.NoError(t, err)
	assert.False(t, row.Sealed)
	assert.Equal(t, "why these three matter", row.Note)

	_, err = svc.SetPageNote(ownerCtx(), pcPage, "rewritten", 0)
	require.NoError(t, err)
	assert.Equal(t, "rewritten", pageNoteOf(ownerCtx(), t, svc, pcPage).SetNote)

	got, err = svc.SetPageNote(ownerCtx(), pcPage, "", 0)
	require.NoError(t, err)
	assert.Equal(t, PageNote{Source: pcPage, Version: 3}, got)
	res := pageNoteOf(ownerCtx(), t, svc, pcPage)
	assert.Empty(t, res.SetNote)
	assert.Equal(t, int64(3), res.SetNoteVersion, "a cleared note keeps counting")
	row, err = driver.PageNotes().Get(context.Background(), pcPage)
	require.NoError(t, err)
	assert.Empty(t, row.Note, "the row holds no text once cleared")

	// The set note is the page's, not a highlight's: the highlights'
	// own notes stay.
	assert.Equal(t, "note on pc-hl-1", regrGet(t, driver, "pc-hl-1").InboxNote)
}

// A set note belongs to a page's highlights: a page with none is
// refused one (ErrNotFound) and nothing is stored; clearing there is
// no error.
func TestSetPageNote_PageWithoutHighlights(t *testing.T) {
	svc, driver := pcEnv(t)
	const bare = "https://example.com/never-highlighted"
	_, err := svc.SetPageNote(ownerCtx(), bare, "orphan", 0)
	require.ErrorIs(t, err, storage.ErrNotFound)
	_, err = driver.PageNotes().Get(context.Background(), bare)
	require.ErrorIs(t, err, storage.ErrNotFound)

	_, err = svc.SetPageNote(ownerCtx(), bare, "", 0)
	require.NoError(t, err)
}

// The set note is the owner's, like a highlight's note: a restricted
// caller setting or clearing it is refused with ErrOwnerOnlyField
// naming note before anything is read or written, even on a page whose
// highlights its grant shows; the owner's note stays.
func TestSetPageNote_RestrictedRefused(t *testing.T) {
	svc, driver := pcEnv(t)
	_, err := svc.SetPageNote(ownerCtx(), pcPage, "the owner's note", 0)
	require.NoError(t, err)
	ctx := pcViewerCtx(t, driver)

	for name, note := range map[string]string{"set": "viewer's note", "clear": "", "same": "the owner's note"} {
		t.Run(name, func(t *testing.T) {
			_, err := svc.SetPageNote(ctx, pcPage, note, 0)
			require.ErrorIs(t, err, ErrOwnerOnlyField)
			var fe *OwnerOnlyFieldError
			require.True(t, errors.As(err, &fe))
			assert.Equal(t, "note", fe.Field)
			row, err := driver.PageNotes().Get(context.Background(), pcPage)
			require.NoError(t, err)
			assert.Equal(t, "the owner's note", row.Note)
		})
	}
}

// A restricted viewer's page lookup carries no set note: the key is not
// in the body at all, while the owner's body always has it.
func TestPageHighlights_SetNoteOwnerOnly(t *testing.T) {
	svc, driver := pcEnv(t)
	_, err := svc.SetPageNote(ownerCtx(), pcPage, "the owner's set note", 0)
	require.NoError(t, err)

	viewer := pageNoteOf(pcViewerCtx(t, driver), t, svc, pcPage)
	assert.Empty(t, viewer.SetNote)
	raw, err := json.Marshal(viewer)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "set_note")
	assert.NotContains(t, string(raw), "the owner's set note")

	raw, err = json.Marshal(pageNoteOf(ownerCtx(), t, svc, pcPage))
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"set_note":"the owner's set note"`)

	var back PageHighlightsResult
	require.NoError(t, json.Unmarshal(raw, &back))
	assert.True(t, back.Owner())
	assert.Equal(t, "the owner's set note", back.SetNote)

	empty, err := json.Marshal(pageNoteOf(ownerCtx(), t, svc, "https://example.com/other"))
	require.NoError(t, err)
	assert.Contains(t, string(empty), `"set_note":""`, "the owner's body always carries the key")
}

// The page and the note are checked before anything is read: a missing
// or oversized source is a ParamError naming source, an oversized note
// ErrInvalidPatch.
func TestSetPageNote_Params(t *testing.T) {
	svc, _ := pcEnv(t)
	var pe *ParamError
	_, err := svc.SetPageNote(ownerCtx(), "", "x", 0)
	require.ErrorAs(t, err, &pe)
	assert.Equal(t, "source", pe.Param)
	_, err = svc.SetPageNote(ownerCtx(), "https://example.com/"+strings.Repeat("a", MaxPageSourceBytes), "x", 0)
	require.ErrorAs(t, err, &pe)
	_, err = svc.SetPageNote(ownerCtx(), pcPage, strings.Repeat("n", MaxAnalyzeNoteBytes+1), 0)
	require.ErrorIs(t, err, ErrInvalidPatch)
}

// sealedNoteEnv is a service whose key provider seals, over a page with
// one plain and one encrypted highlight. kp is nil for a service with no
// key provider.
func sealedNoteEnv(t *testing.T, withKeys bool) (*Service, storage.StorageDriver) {
	t.Helper()
	drv := storageutil.NewTestDriver(t)
	kp, err := keys.NewMemory("k1")
	require.NoError(t, err)
	var opts []Option
	if withKeys {
		opts = append(opts, WithKeyProvider(kp))
	}
	svc := NewWithOptions(drv, jobs.NewQueue(drv.Jobs()), pipeline.DefaultRegistry(), search.NewEngine(drv), "", nil, opts, config.Config{})
	at := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	for i, id := range []string{"sn-plain", "sn-sealed"} {
		o := &storage.KnowledgeObject{
			ID: id, Type: "note", RawContent: "quote " + id, Source: encAnchorPage, ContentHash: "sha256:" + id,
			Status: storage.ObjectStatusActive, CreatedAt: at.Add(time.Duration(i) * time.Minute), UpdatedAt: at,
		}
		storage.QuoteAnchor{Exact: "quote " + id}.SetOn(&o.Metadata)
		if id == "sn-sealed" {
			require.NoError(t, EncryptObject(context.Background(), kp, o, "", nil))
		}
		require.NoError(t, drv.Objects().Create(ownerCtx(), o))
	}
	return svc, drv
}

// A page with an encrypted highlight gets a sealed set note: the row is
// keyed by a keyed hash, never the URL, and holds no plaintext; the
// owner reads it back in clear; clearing empties it.
func TestSetPageNote_SealedPage(t *testing.T) {
	svc, drv := sealedNoteEnv(t, true)
	const secret = "the sealed set note"

	_, err := svc.SetPageNote(ownerCtx(), encAnchorPage, secret, 0)
	require.NoError(t, err)
	_, err = drv.PageNotes().Get(context.Background(), encAnchorPage)
	require.ErrorIs(t, err, storage.ErrNotFound, "no row names the page")
	key, err := svc.sealedPageNoteKey(context.Background(), encAnchorPage)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(key, storage.PageNoteSealedKeyPrefix))
	assert.NotContains(t, key, "example.com")
	row, err := drv.PageNotes().Get(context.Background(), key)
	require.NoError(t, err)
	assert.True(t, row.Sealed)
	assert.NotContains(t, row.Note, secret)

	assert.Equal(t, secret, pageNoteOf(ownerCtx(), t, svc, encAnchorPage).SetNote)

	_, err = svc.SetPageNote(ownerCtx(), encAnchorPage, "", 0)
	require.NoError(t, err)
	row, err = drv.PageNotes().Get(context.Background(), key)
	require.NoError(t, err)
	assert.Empty(t, row.Note, "cleared: the sealed key's row holds no text")
	assert.Empty(t, pageNoteOf(ownerCtx(), t, svc, encAnchorPage).SetNote)
}

// The sealed rule fails closed: without a key provider, a page with an
// encrypted highlight is refused a set note (keys.ErrUnavailable) and
// nothing is stored, plain or otherwise.
func TestSetPageNote_SealedPageWithoutKeysFailsClosed(t *testing.T) {
	svc, drv := sealedNoteEnv(t, false)
	_, err := svc.SetPageNote(ownerCtx(), encAnchorPage, "would leak", 0)
	require.ErrorIs(t, err, keys.ErrUnavailable)
	_, err = drv.PageNotes().Get(context.Background(), encAnchorPage)
	require.ErrorIs(t, err, storage.ErrNotFound)
}

// A row whose sealed text does not open is never shown as is: the page
// lookup answers its highlights, the note "" and why it is missing.
func TestPageHighlights_SealedNoteThatDoesNotOpenIsReported(t *testing.T) {
	svc, drv := sealedNoteEnv(t, true)
	key, err := svc.sealedPageNoteKey(context.Background(), encAnchorPage)
	require.NoError(t, err)
	require.NoError(t, drv.PageNotes().Put(context.Background(), storage.PageNote{Key: key, Note: keys.FieldCiphertextPrefix + "AAAA", Sealed: true, Version: 1, UpdatedAt: time.Now()}, ""))
	res, err := svc.PageHighlights(ownerCtx(), encAnchorPage, "")
	require.NoError(t, err)
	assert.Len(t, res.Data, 2)
	assert.Empty(t, res.SetNote)
	assert.Contains(t, res.SetNoteUnavailable, "does not open")
	raw, err := json.Marshal(res)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), keys.FieldCiphertextPrefix)
}

// A plain note written before the page had an encrypted highlight is
// read, and sealed by that read: the plain row is dropped; the next
// write stays sealed.
func TestSetPageNote_PlainNoteMovesToSealed(t *testing.T) {
	svc, drv := sealedNoteEnv(t, true)
	require.NoError(t, drv.PageNotes().Put(context.Background(), storage.PageNote{Key: encAnchorPage, Note: "written in clear", Version: 1, UpdatedAt: time.Now()}, ""))
	assert.Equal(t, "written in clear", pageNoteOf(ownerCtx(), t, svc, encAnchorPage).SetNote)
	_, err := drv.PageNotes().Get(context.Background(), encAnchorPage)
	require.ErrorIs(t, err, storage.ErrNotFound, "the read sealed it")

	_, err = svc.SetPageNote(ownerCtx(), encAnchorPage, "now sealed", 0)
	require.NoError(t, err)
	_, err = drv.PageNotes().Get(context.Background(), encAnchorPage)
	require.ErrorIs(t, err, storage.ErrNotFound, "the plain row is dropped")
	assert.Equal(t, "now sealed", pageNoteOf(ownerCtx(), t, svc, encAnchorPage).SetNote)
}
