package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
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

// downKeys is a key provider that is configured but unreachable: every
// key operation fails with keys.ErrUnavailable.
type downKeys struct{ keys.Provider }

func (downKeys) Current(context.Context) (string, error) { return "", keys.ErrUnavailable }
func (downKeys) Wrap(context.Context, string, []byte, []byte) ([]byte, string, error) {
	return nil, "", keys.ErrUnavailable
}
func (downKeys) Unwrap(context.Context, string, []byte, []byte) ([]byte, error) {
	return nil, keys.ErrUnavailable
}

// noteSvc is a service over drv sealing with kp (none when nil).
func noteSvc(drv storage.StorageDriver, kp keys.Provider) *Service {
	var opts []Option
	if kp != nil {
		opts = append(opts, WithKeyProvider(kp))
	}
	return NewWithOptions(drv, jobs.NewQueue(drv.Jobs()), pipeline.DefaultRegistry(), search.NewEngine(drv), "", nil, opts, config.Config{})
}

func memKeys(t *testing.T) keys.Provider {
	t.Helper()
	kp, err := keys.NewMemory("k1")
	require.NoError(t, err)
	return kp
}

// noteHighlight is a highlight of page (selection key page#sel:id),
// encrypted under kp when kp is not nil. Not stored.
func noteHighlight(t *testing.T, kp keys.Provider, page, id string, at time.Time) storage.KnowledgeObject {
	t.Helper()
	o := storage.KnowledgeObject{
		ID: id, Type: "note", RawContent: "quote " + id, Source: page, SourceKey: page + storage.SelectionKeyMark + id,
		ContentHash: "sha256:" + id, Status: storage.ObjectStatusActive, CreatedAt: at, UpdatedAt: at,
	}
	storage.QuoteAnchor{Exact: "quote " + id}.SetOn(&o.Metadata)
	if kp != nil {
		require.NoError(t, EncryptObject(context.Background(), kp, &o, "", nil))
	}
	return o
}

func storeHighlight(t *testing.T, drv storage.StorageDriver, kp keys.Provider, page, id string) storage.KnowledgeObject {
	t.Helper()
	o := noteHighlight(t, kp, page, id, time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC))
	require.NoError(t, drv.Objects().Create(ownerCtx(), &o))
	return o
}

// noteRow is the row stored under key, nil when none is.
func noteRow(t *testing.T, drv storage.StorageDriver, key string) *storage.PageNote {
	t.Helper()
	row, err := drv.PageNotes().Get(context.Background(), key)
	if errors.Is(err, storage.ErrNotFound) {
		return nil
	}
	require.NoError(t, err)
	return row
}

func sealedKeyOf(t *testing.T, svc *Service, page string) string {
	t.Helper()
	key, err := svc.sealedPageNoteKey(context.Background(), page)
	require.NoError(t, err)
	return key
}

func hasSealed(t *testing.T, drv storage.StorageDriver) bool {
	t.Helper()
	has, err := drv.PageNotes().HasSealed(context.Background())
	require.NoError(t, err)
	return has
}

// RunErasePageNotes: erasing a page's highlight by source key, or its
// last capture by id, deletes the page's set note, plain and sealed: no
// row keeps the note's text or the page's address. Without the key
// nothing is erased.
func RunErasePageNotes(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	t.Run("by source key, plain note", func(t *testing.T) {
		drv := newDriver(t)
		kp := memKeys(t)
		svc := noteSvc(drv, kp)
		const page = "https://example.com/erase-plain"
		hl := storeHighlight(t, drv, nil, page, "er-plain")
		_, err := svc.SetPageNote(ownerCtx(), page, "plain note on erased content", 0)
		require.NoError(t, err)

		res, err := svc.EraseBySourceKey(ownerCtx(), EraseBySourceOptions{SourceKey: hl.SourceKey})
		require.NoError(t, err)
		assert.Equal(t, 1, res.PageNotesDeleted)
		assert.Nil(t, noteRow(t, drv, page), "no row names the page")
		assert.Nil(t, noteRow(t, drv, sealedKeyOf(t, svc, page)))
	})

	t.Run("by id, sealed note", func(t *testing.T) {
		drv := newDriver(t)
		kp := memKeys(t)
		svc := noteSvc(drv, kp)
		const page = "https://example.com/erase-sealed"
		plain := storeHighlight(t, drv, nil, page, "es-plain")
		enc := storeHighlight(t, drv, kp, page, "es-enc")
		_, err := svc.SetPageNote(ownerCtx(), page, "sealed note on erased content", 0)
		require.NoError(t, err)
		key := sealedKeyOf(t, svc, page)
		require.NotNil(t, noteRow(t, drv, key), "fixture: the note is sealed")

		res, err := svc.EraseObject(ownerCtx(), enc.ID, "test")
		require.NoError(t, err)
		assert.Zero(t, res.PageNotesDeleted, "the plain highlight is left: the note stays")
		require.NotNil(t, noteRow(t, drv, key), "sealed for good once the encrypted capture is gone")

		res, err = svc.EraseObject(ownerCtx(), plain.ID, "test")
		require.NoError(t, err)
		assert.Equal(t, 1, res.PageNotesDeleted)
		assert.Nil(t, noteRow(t, drv, key))
		assert.Nil(t, noteRow(t, drv, page))
		assert.False(t, hasSealed(t, drv))
	})

	t.Run("deleting single highlights keeps the note", func(t *testing.T) {
		drv := newDriver(t)
		kp := memKeys(t)
		svc := noteSvc(drv, kp)
		const page = "https://example.com/delete-keeps"
		first := storeHighlight(t, drv, nil, page, "dk-first")
		storeHighlight(t, drv, nil, page, "dk-second")
		_, err := svc.SetPageNote(ownerCtx(), page, "kept past a delete", 0)
		require.NoError(t, err)

		require.NoError(t, svc.DeleteObject(ownerCtx(), first.ID))
		assert.Equal(t, "kept past a delete", pageNoteOf(ownerCtx(), t, svc, page).SetNote)
		require.NotNil(t, noteRow(t, drv, page))
	})

	t.Run("key unavailable: nothing erased, by id or by source key", func(t *testing.T) {
		drv := newDriver(t)
		kp := memKeys(t)
		keyed := noteSvc(drv, kp)
		const sealedPage, plainPage = "https://example.com/erase-down-sealed", "https://example.com/erase-down-plain"
		storeHighlight(t, drv, kp, sealedPage, "ed-enc")
		plain := storeHighlight(t, drv, nil, plainPage, "ed-plain")
		_, err := keyed.SetPageNote(ownerCtx(), sealedPage, "sealed elsewhere", 0)
		require.NoError(t, err)
		_, err = keyed.SetPageNote(ownerCtx(), plainPage, "plain here", 0)
		require.NoError(t, err)

		down := noteSvc(drv, downKeys{kp})
		res, err := down.EraseObject(ownerCtx(), plain.ID, "test")
		require.ErrorIs(t, err, ErrSealedPageNoteUnerasable)
		assert.Nil(t, res)
		res, err = down.EraseBySourceKey(ownerCtx(), EraseBySourceOptions{SourceKey: plain.SourceKey, Tombstone: true})
		require.ErrorIs(t, err, ErrSealedPageNoteUnerasable)
		assert.Nil(t, res)

		_, err = drv.Objects().Get(ownerCtx(), plain.ID)
		require.NoError(t, err, "the object is not erased")
		assert.NotNil(t, noteRow(t, drv, plainPage), "the plain note is not erased")
		assert.NotNil(t, noteRow(t, drv, sealedKeyOf(t, keyed, sealedPage)), "the sealed note is not touched")
		erased, err := drv.Tombstones().Exists(ownerCtx(), plain.SourceKey)
		require.NoError(t, err)
		assert.False(t, erased, "no tombstone for an erase not done")
	})
}

// lateSealedNotes is a page notes store whose first HasSealed answers
// write a sealed note (once, through write) and then report none, as a
// check made just before the note was stored would: the note arrives
// between the erase's check and its deletions. After falseFor answers
// it reports what is stored.
type lateSealedNotes struct {
	storage.PageNoteStore
	write    func()
	falseFor int
	calls    int
}

func (s *lateSealedNotes) HasSealed(ctx context.Context) (bool, error) {
	s.calls++
	if s.calls == 1 && s.write != nil {
		s.write()
	}
	if s.calls <= s.falseFor {
		return false, nil
	}
	return s.PageNoteStore.HasSealed(ctx)
}

type lateSealedDriver struct {
	storage.StorageDriver
	notes *lateSealedNotes
}

func (d lateSealedDriver) PageNotes() storage.PageNoteStore { return d.notes }

// RunEraseSealedNoteStoredAfterCheck: the key is down throughout, and a
// sealed note is stored just after the erase checked that none is (the
// store answers the check as it stood before the write). The note the
// key cannot name stops the erase before any object goes, so the page's
// captures are left for the erase run again with the key to find; that
// run erases the captures and the note.
func RunEraseSealedNoteStoredAfterCheck(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	drv := newDriver(t)
	kp := memKeys(t)
	keyed := noteSvc(drv, kp)
	const page = "https://example.com/erase-late-sealed"
	enc := storeHighlight(t, drv, kp, page, "el-enc")
	notes := &lateSealedNotes{PageNoteStore: drv.PageNotes(), falseFor: 1, write: func() {
		_, err := keyed.SetPageNote(ownerCtx(), page, "LATE-SEALED-CANARY", 0)
		require.NoError(t, err)
	}}
	down := noteSvc(lateSealedDriver{StorageDriver: drv, notes: notes}, downKeys{kp})

	res, err := down.EraseBySourceKey(ownerCtx(), EraseBySourceOptions{SourceKey: enc.SourceKey})
	require.ErrorIs(t, err, ErrSealedPageNoteUnerasable)
	assert.Nil(t, res)
	_, err = drv.Objects().Get(ownerCtx(), enc.ID)
	require.NoError(t, err, "the capture is left for the retry to find its page")
	key := sealedKeyOf(t, keyed, page)
	require.NotNil(t, noteRow(t, drv, key), "fixture: the late note is stored, sealed")

	res, err = keyed.EraseBySourceKey(ownerCtx(), EraseBySourceOptions{SourceKey: enc.SourceKey})
	require.NoError(t, err)
	assert.Equal(t, []string{enc.ID}, res.DeletedIDs)
	assert.Equal(t, 1, res.PageNotesDeleted)
	assert.Nil(t, noteRow(t, drv, key))
	assert.False(t, hasSealed(t, drv))
}

func TestEraseSealedNoteStoredAfterCheck(t *testing.T) {
	RunEraseSealedNoteStoredAfterCheck(t, storageutil.NewTestDriver)
}

func TestErasePageNotes(t *testing.T) { RunErasePageNotes(t, storageutil.NewTestDriver) }

// RunPlainNoteSealedWhenPageTurnsEncrypted: a note written while the
// page was plain does not stay in clear once an encrypted highlight
// lands on the page. The capture path seals it (the plain row is gone
// before anything reads the page); a highlight stored any other way is
// caught by the next read. Without the key the capture path fails and
// a later push seals it.
func RunPlainNoteSealedWhenPageTurnsEncrypted(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	t.Run("capture path", func(t *testing.T) {
		drv := newDriver(t)
		kp := memKeys(t)
		svc := noteSvc(drv, kp)
		const page = "https://example.com/turns-encrypted"
		storeHighlight(t, drv, nil, page, "te-plain")
		written, err := svc.SetPageNote(ownerCtx(), page, "written in clear", 0)
		require.NoError(t, err)

		enc := noteHighlight(t, kp, page, "te-enc", time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC))
		_, err = svc.FederationAccept(ownerCtx(), []storage.KnowledgeObject{enc}, nil, nil)
		require.NoError(t, err)

		assert.Nil(t, noteRow(t, drv, page), "the plain row is gone at rest, before any read")
		sealed := noteRow(t, drv, sealedKeyOf(t, svc, page))
		require.NotNil(t, sealed)
		assert.True(t, sealed.Sealed)
		assert.NotContains(t, sealed.Note, "written in clear")
		res := pageNoteOf(ownerCtx(), t, svc, page)
		assert.Equal(t, "written in clear", res.SetNote)
		assert.Equal(t, written.Version, res.SetNoteVersion, "sealing is no new version")
	})

	t.Run("read path", func(t *testing.T) {
		drv := newDriver(t)
		kp := memKeys(t)
		svc := noteSvc(drv, kp)
		const page = "https://example.com/turns-encrypted-read"
		storeHighlight(t, drv, nil, page, "tr-plain")
		_, err := svc.SetPageNote(ownerCtx(), page, "written in clear", 0)
		require.NoError(t, err)
		storeHighlight(t, drv, kp, page, "tr-enc")

		assert.Equal(t, "written in clear", pageNoteOf(ownerCtx(), t, svc, page).SetNote)
		assert.Nil(t, noteRow(t, drv, page), "the read sealed it")
		assert.NotNil(t, noteRow(t, drv, sealedKeyOf(t, svc, page)))
	})

	t.Run("capture path without the key fails closed", func(t *testing.T) {
		drv := newDriver(t)
		kp := memKeys(t)
		keyed := noteSvc(drv, kp)
		const page = "https://example.com/turns-encrypted-down"
		storeHighlight(t, drv, nil, page, "td-plain")
		_, err := keyed.SetPageNote(ownerCtx(), page, "written in clear", 0)
		require.NoError(t, err)

		enc := noteHighlight(t, kp, page, "td-enc", time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC))
		n, err := noteSvc(drv, downKeys{kp}).FederationAccept(ownerCtx(), []storage.KnowledgeObject{enc}, nil, nil)
		require.ErrorIs(t, err, keys.ErrUnavailable)
		assert.Zero(t, n)
		_, err = drv.Objects().Get(ownerCtx(), enc.ID)
		require.ErrorIs(t, err, storage.ErrNotFound, "the encrypted highlight is not stored beside the plain note")
		assert.NotContains(t, err.Error(), page)

		_, err = keyed.FederationAccept(ownerCtx(), []storage.KnowledgeObject{enc}, nil, nil)
		require.NoError(t, err)
		assert.Nil(t, noteRow(t, drv, page), "the next push seals it")
		assert.Equal(t, "written in clear", pageNoteOf(ownerCtx(), t, keyed, page).SetNote)
	})

	t.Run("capture path without the key, nothing to seal", func(t *testing.T) {
		drv := newDriver(t)
		kp := memKeys(t)
		keyed := noteSvc(drv, kp)
		const page, cleared = "https://example.com/no-note-down", "https://example.com/cleared-note-down"
		storeHighlight(t, drv, nil, cleared, "tn-plain")
		_, err := keyed.SetPageNote(ownerCtx(), cleared, "soon cleared", 0)
		require.NoError(t, err)
		_, err = keyed.SetPageNote(ownerCtx(), cleared, "", 0)
		require.NoError(t, err)

		objs := []storage.KnowledgeObject{
			noteHighlight(t, kp, page, "tn-enc-1", time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)),
			noteHighlight(t, kp, cleared, "tn-enc-2", time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)),
		}
		n, err := noteSvc(drv, downKeys{kp}).FederationAccept(ownerCtx(), objs, nil, nil)
		require.NoError(t, err, "no plain note with text on the pages: no key needed")
		assert.Equal(t, 2, n)
	})
}

func TestPlainNoteSealedWhenPageTurnsEncrypted(t *testing.T) {
	RunPlainNoteSealedWhenPageTurnsEncrypted(t, storageutil.NewTestDriver)
}

// RunSealedNoteStaysSealedAfterHighlightsDeleted: a note sealed while
// the page had an encrypted highlight stays sealed once every highlight
// of the page is deleted: the owner still reads it, no plain row is
// written, and every later write and clear keeps it sealed. Without the
// key it is reported unavailable and a write or clear is refused, never
// stored plain beside it.
func RunSealedNoteStaysSealedAfterHighlightsDeleted(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	drv := newDriver(t)
	kp := memKeys(t)
	svc := noteSvc(drv, kp)
	const page = "https://example.com/was-sealed"
	const text = "SEALED-NOTE-CANARY while encrypted"
	plain := storeHighlight(t, drv, nil, page, "ws-plain")
	enc := storeHighlight(t, drv, kp, page, "ws-enc")
	_, err := svc.SetPageNote(ownerCtx(), page, text, 0)
	require.NoError(t, err)
	key := sealedKeyOf(t, svc, page)
	require.NoError(t, drv.Objects().Delete(ownerCtx(), enc.ID))
	require.NoError(t, drv.Objects().Delete(ownerCtx(), plain.ID))

	res := pageNoteOf(ownerCtx(), t, svc, page)
	assert.Empty(t, res.Data, "no highlight is left on the page")
	assert.Equal(t, text, res.SetNote, "the owner still reads the note")
	assert.Equal(t, int64(1), res.SetNoteVersion)
	assertSealedAtRest(t, drv, page, key, "SEALED-NOTE-CANARY")

	storeHighlight(t, drv, nil, page, "ws-plain-again")
	got, err := svc.SetPageNote(ownerCtx(), page, "NEXT-NOTE-CANARY on a plain page", 1)
	require.NoError(t, err)
	assert.Equal(t, int64(2), got.Version)
	assertSealedAtRest(t, drv, page, key, "NEXT-NOTE-CANARY")
	assert.Equal(t, "NEXT-NOTE-CANARY on a plain page", pageNoteOf(ownerCtx(), t, svc, page).SetNote)

	_, err = svc.SetPageNote(ownerCtx(), page, "", 2)
	require.NoError(t, err)
	assert.Nil(t, noteRow(t, drv, page))
	cleared := noteRow(t, drv, key)
	require.NotNil(t, cleared)
	assert.True(t, cleared.Sealed, "a cleared sealed note keeps its sealed state")
	assert.Empty(t, cleared.Note)
	_, err = svc.SetPageNote(ownerCtx(), page, "AFTER-CLEAR-CANARY", 3)
	require.NoError(t, err)
	assertSealedAtRest(t, drv, page, key, "AFTER-CLEAR-CANARY")

	down := noteSvc(drv, downKeys{kp})
	read := pageNoteOf(ownerCtx(), t, down, page)
	assert.Empty(t, read.SetNote)
	assert.Equal(t, sealedNoteUnavailable, read.SetNoteUnavailable)
	for _, note := range []string{"PLAIN-FALLBACK-CANARY", ""} {
		_, err = down.SetPageNote(ownerCtx(), page, note, 0)
		require.ErrorIs(t, err, keys.ErrUnavailable, "%q", note)
	}
	assertSealedAtRest(t, drv, page, key, "PLAIN-FALLBACK-CANARY")
	assert.Equal(t, "AFTER-CLEAR-CANARY", pageNoteOf(ownerCtx(), t, svc, page).SetNote)
}

// assertSealedAtRest: the page has no plain row, its sealed row is
// sealed, and no row holds canary in clear.
func assertSealedAtRest(t *testing.T, drv storage.StorageDriver, page, key, canary string) {
	t.Helper()
	assert.Nil(t, noteRow(t, drv, page), "no plain row")
	row := noteRow(t, drv, key)
	require.NotNil(t, row)
	assert.True(t, row.Sealed)
	assert.NotContains(t, row.Note, canary)
	assert.True(t, strings.HasPrefix(row.Note, keys.FieldCiphertextPrefix), "sealed text at rest")
}

func TestSealedNoteStaysSealedAfterHighlightsDeleted(t *testing.T) {
	RunSealedNoteStaysSealedAfterHighlightsDeleted(t, storageutil.NewTestDriver)
}

// A context no transport attached a viewer to is not the owner, for the
// set note as for the scoped store: refused naming note, nothing
// stored.
func TestSetPageNote_NoViewerRefused(t *testing.T) {
	svc, driver := pcEnv(t)
	for _, note := range []string{"no viewer", ""} {
		_, err := svc.SetPageNote(context.Background(), pcPage, note, 0)
		var fe *OwnerOnlyFieldError
		require.ErrorAs(t, err, &fe)
		assert.Equal(t, "note", fe.Field)
	}
	_, err := driver.PageNotes().Get(context.Background(), pcPage)
	require.ErrorIs(t, err, storage.ErrNotFound)
}

// RunClearPageNoteKeyDown: with the key provider down, a plain note
// is cleared (a page holding a plain note holds no sealed one); a page
// whose note may be sealed (no plain row, and a sealed note is stored
// on the instance) is refused the clear, never answered as cleared.
func RunClearPageNoteKeyDown(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	drv := newDriver(t)
	kp := memKeys(t)
	const page, sealedPage = "https://example.com/clear-down", "https://example.com/clear-down-other"
	storeHighlight(t, drv, nil, page, "cd-plain")
	_, err := noteSvc(drv, nil).SetPageNote(ownerCtx(), page, "plain note", 0)
	require.NoError(t, err)
	got, err := noteSvc(drv, nil).SetPageNote(ownerCtx(), page, "", 0)
	require.NoError(t, err, "no key provider, no sealed note: a plain clear")
	assert.Equal(t, int64(2), got.Version)

	keyed := noteSvc(drv, kp)
	storeHighlight(t, drv, kp, sealedPage, "cd-enc")
	_, err = keyed.SetPageNote(ownerCtx(), sealedPage, "sealed", 0)
	require.NoError(t, err)
	_, err = keyed.SetPageNote(ownerCtx(), page, "plain again", 0)
	require.NoError(t, err)

	down := noteSvc(drv, downKeys{kp})
	got, err = down.SetPageNote(ownerCtx(), page, "", 0)
	require.NoError(t, err, "the plain note is the page's: cleared without the key")
	assert.Empty(t, got.Note)
	row := noteRow(t, drv, page)
	require.NotNil(t, row)
	assert.Empty(t, row.Note)

	_, err = down.SetPageNote(ownerCtx(), sealedPage, "", 0)
	require.ErrorIs(t, err, keys.ErrUnavailable, "a sealed note the key cannot reach is not answered as cleared")
	assert.Equal(t, "sealed", pageNoteOf(ownerCtx(), t, keyed, sealedPage).SetNote)
}

func TestClearPageNoteKeyDown(t *testing.T) { RunClearPageNoteKeyDown(t, storageutil.NewTestDriver) }

// RunPageNoteConcurrentWrites: a write conditioned on a version the
// note has left is refused and writes nothing; of concurrent writers
// conditioned on one version exactly one lands; and a plain write
// racing an encrypted capture of the same page never leaves the note
// in clear.
func RunPageNoteConcurrentWrites(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	t.Run("stale version", func(t *testing.T) {
		drv := newDriver(t)
		svc := noteSvc(drv, nil)
		const page = "https://example.com/versions"
		storeHighlight(t, drv, nil, page, "cv-plain")
		_, err := svc.SetPageNote(ownerCtx(), page, "first", 0)
		require.NoError(t, err)
		got, err := svc.SetPageNote(ownerCtx(), page, "second", 1)
		require.NoError(t, err)
		assert.Equal(t, int64(2), got.Version)

		_, err = svc.SetPageNote(ownerCtx(), page, "lost update", 1)
		var changed *PageNoteChangedError
		require.ErrorAs(t, err, &changed)
		assert.Equal(t, int64(2), changed.Current)
		require.ErrorIs(t, err, storage.ErrObjectChanged)
		_, err = svc.SetPageNote(ownerCtx(), page, "", 1)
		require.ErrorAs(t, err, &changed, "a clear is conditioned too")
		assert.Equal(t, "second", noteRow(t, drv, page).Note)
	})

	t.Run("one of concurrent writers", func(t *testing.T) {
		drv := newDriver(t)
		svc := noteSvc(drv, nil)
		const page = "https://example.com/concurrent"
		storeHighlight(t, drv, nil, page, "cc-plain")
		_, err := svc.SetPageNote(ownerCtx(), page, "base", 0)
		require.NoError(t, err)
		const writers = 6
		var wg sync.WaitGroup
		errs := make([]error, writers)
		for i := range writers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = svc.SetPageNote(ownerCtx(), page, fmt.Sprintf("writer %d", i), 1)
			}()
		}
		wg.Wait()
		landed := 0
		for _, err := range errs {
			var changed *PageNoteChangedError
			switch {
			case err == nil:
				landed++
			case errors.As(err, &changed):
			default:
				t.Fatalf("writer: %v", err)
			}
		}
		assert.Equal(t, 1, landed)
		assert.Equal(t, int64(2), noteRow(t, drv, page).Version)
	})

	t.Run("plain write racing an encrypted capture", func(t *testing.T) {
		drv := newDriver(t)
		kp := memKeys(t)
		svc := noteSvc(drv, kp)
		for i := range 10 {
			page := fmt.Sprintf("https://example.com/race-%d", i)
			storeHighlight(t, drv, nil, page, fmt.Sprintf("rc-plain-%d", i))
			enc := noteHighlight(t, kp, page, fmt.Sprintf("rc-enc-%d", i), time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC))
			var wg sync.WaitGroup
			var setErr, acceptErr error
			wg.Add(2)
			go func() { defer wg.Done(); _, setErr = svc.SetPageNote(ownerCtx(), page, "racing note", 0) }()
			go func() {
				defer wg.Done()
				_, acceptErr = svc.FederationAccept(ownerCtx(), []storage.KnowledgeObject{enc}, nil, nil)
			}()
			wg.Wait()
			require.NoError(t, setErr)
			require.NoError(t, acceptErr)
			assert.Nil(t, noteRow(t, drv, page), "%s: a plain note at rest beside an encrypted highlight", page)
			assert.Equal(t, "racing note", pageNoteOf(ownerCtx(), t, svc, page).SetNote)
		}
	})
}

func TestPageNoteConcurrentWrites(t *testing.T) {
	RunPageNoteConcurrentWrites(t, storageutil.NewTestDriver)
}

// A sealed note that does not open does not take the page's plain
// highlights down with it: they are answered, the note "" and the
// failure reported.
func TestPageHighlights_PlainPageSealedNoteThatDoesNotOpen(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	svc := noteSvc(drv, memKeys(t))
	const page = "https://example.com/plain-with-broken-sealed"
	storeHighlight(t, drv, nil, page, "pb-plain")
	key := sealedKeyOf(t, svc, page)
	require.NoError(t, drv.PageNotes().Put(context.Background(), storage.PageNote{
		Key: key, Note: keys.FieldCiphertextPrefix + "AAAA", Sealed: true, Version: 1, UpdatedAt: time.Now(),
	}, ""))

	res, err := svc.PageHighlights(ownerCtx(), page, "")
	require.NoError(t, err)
	require.Len(t, res.Data, 1)
	assert.Empty(t, res.SetNote)
	assert.True(t, strings.HasPrefix(res.SetNoteUnavailable, "the sealed set note does not open"), res.SetNoteUnavailable)
}

// The highlight note follows the same predicate: a context with no
// viewer is not the owner, and its note or colour is refused before
// anything is read.
func TestPatchObject_NoViewerRefusedOwnerFields(t *testing.T) {
	svc, driver := pcEnv(t)
	for name, p := range map[string]ObjectPatch{
		"note":    {Note: strPtr("no viewer")},
		"version": {Title: strPtr("t"), IfVersion: 1},
	} {
		_, err := svc.PatchObject(context.Background(), "pc-hl-1", p)
		assert.ErrorIs(t, err, ErrOwnerOnlyField, name)
	}
	assert.Equal(t, "note on pc-hl-1", regrGet(t, driver, "pc-hl-1").InboxNote)
}
