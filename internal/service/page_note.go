package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// PageNote is a page's set note: the owner's one note on the page's
// highlights, as SetPageNote stored it ("" when cleared), and its
// version (0 when the page never had one).
type PageNote struct {
	Source  string `json:"source"`
	Note    string `json:"note"`
	Version int64  `json:"version"`
}

// PageNoteChangedError is a conditional set note write refused because
// the page's note is no longer at the version the caller named.
type PageNoteChangedError struct {
	Source  string
	Want    int64
	Current int64
}

func (e *PageNoteChangedError) Error() string {
	return fmt.Sprintf("the set note of %s is at version %d, not %d", e.Source, e.Current, e.Want)
}

func (e *PageNoteChangedError) Unwrap() error { return storage.ErrObjectChanged }

// sealedNoteUnavailable is what a result reports for a sealed note the
// key provider cannot reach.
const sealedNoteUnavailable = "the sealed set note was not reached: the key is unavailable"

// SetPageNote replaces the set note of the page at source (its
// canonical URL, as PageHighlights takes it) with note; "" clears it.
// The set note is the owner's alone: any other caller, a context with
// no viewer included, is refused with an *OwnerOnlyFieldError naming
// note before anything is read. source is required and at most
// MaxPageSourceBytes (else *ParamError); note is at most
// MaxAnalyzeNoteBytes and ifVersion not negative (else
// ErrInvalidPatch). ifVersion > 0 writes only while the note is at
// that version (*PageNoteChangedError otherwise; nothing is written).
// A page with no highlight is refused a note (storage.ErrNotFound);
// clearing there is no error.
//
// The check of the page's highlights and the write run under the
// page's lock (PageNoteStore.Locked). The envelope a sealed note needs
// is prepared only once that check finds the note sealed: outside the
// lock, which is then taken again and the page read afresh; a plain
// note calls no key provider for it. A page with an encrypted
// capture, a highlight or not, or whose note is sealed already, gets a
// sealed note, sealed under the key provider and keyed by a keyed hash
// of source, never by the URL, and the page's plain note is dropped in
// the same write. The sealed state is the note's own: it stays once the page's
// encrypted captures are gone. Without the key such a write fails
// (keys.ErrUnavailable) and nothing is stored; so does any write or
// clear that cannot rule out a sealed note of the page (no plain row,
// and a sealed note is stored on the instance). Any other page gets a
// plain note. A clear empties the note under the key that holds it.
//
// A page's note is held with the page: while the page key or any
// capture of the page is under an active hold (checkPageNoteHolds),
// a set and a clear are refused with an error wrapping
// storage.ErrObjectHeld and nothing is written.
func (s *Service) SetPageNote(ctx context.Context, source, note string, ifVersion int64) (PageNote, error) {
	own, ok := s.asOwner(ctx)
	if !ok {
		return PageNote{}, &OwnerOnlyFieldError{Field: "note"}
	}
	if err := checkPageNoteParams(source, note, ifVersion); err != nil {
		return PageNote{}, err
	}
	drv := s.Store(ctx)
	store := drv.PageNotes()
	k := s.noteKeysFor(ctx, source, false)
	defer func() { k.close() }()
	for prepared := false; ; prepared = true {
		var out PageNote
		needSeal := false
		err := store.Locked(ctx, source, func(ctx context.Context) error {
			if err := s.checkPageNoteHolds(ctx, own, []string{source}); err != nil {
				return err
			}
			st, err := s.loadPageNote(ctx, drv, source, k)
			if err != nil {
				return err
			}
			if cur := st.version(); ifVersion > 0 && cur != ifVersion {
				return &PageNoteChangedError{Source: source, Want: ifVersion, Current: cur}
			}
			if note == "" {
				out, err = s.clearPageNote(ctx, store, st)
				return err
			}
			if !st.has {
				return fmt.Errorf("no highlight on the page: %w", storage.ErrNotFound)
			}
			if st.sealedNote() && !st.noKey() && !prepared {
				needSeal = true
				return nil
			}
			out, err = s.writePageNote(ctx, store, st, note, k)
			return err
		})
		if err != nil {
			return PageNote{}, fmt.Errorf("set page note: %w", err)
		}
		if !needSeal {
			return out, nil
		}
		k.close()
		k = s.noteKeysFor(ctx, source, true)
	}
}

func checkPageNoteParams(source, note string, ifVersion int64) error {
	if source == "" {
		return &ParamError{Param: "source", Msg: "source is required"}
	}
	if err := checkPageSource(source); err != nil {
		return err
	}
	if !storage.IsPageAddress(source) {
		return &ParamError{Param: "source", Msg: "source must be an http or https page address"}
	}
	if len(note) > MaxAnalyzeNoteBytes {
		return fmt.Errorf("%w: note is %d bytes, the limit is %d", ErrInvalidPatch, len(note), MaxAnalyzeNoteBytes)
	}
	if ifVersion < 0 {
		return fmt.Errorf("%w: version %d: want 1 or more", ErrInvalidPatch, ifVersion)
	}
	return nil
}

// pageNoteState is what the store holds for one page: whether the page
// has a highlight and an encrypted one, its plain row and, when the key
// is there to name it, its sealed row. A page holds one of the two:
// every write drops the other.
type pageNoteState struct {
	source    string
	has, enc  bool
	plain     *storage.PageNote
	sealedKey string // "" when keyErr says why
	keyErr    error
	sealed    *storage.PageNote
	// maySeal, without the key only: no plain row, and the page has an
	// encrypted capture or a sealed note is stored on the instance,
	// so the page's note may be a sealed one nobody can name.
	maySeal bool
}

// current is the row holding the page's note: the one written last
// (the higher version) of the two, nil when neither is stored.
func (st pageNoteState) current() *storage.PageNote {
	switch {
	case st.plain == nil:
		return st.sealed
	case st.sealed == nil || st.plain.Version > st.sealed.Version:
		return st.plain
	}
	return st.sealed
}

func (st pageNoteState) version() int64 {
	var v int64
	for _, r := range []*storage.PageNote{st.plain, st.sealed} {
		if r != nil && r.Version > v {
			v = r.Version
		}
	}
	return v
}

// noKey reports whether the key provider could not name the page's
// sealed key (keyErr says why).
func (st pageNoteState) noKey() bool { return st.keyErr != nil }

// sealedNote reports whether the page's next note is sealed: the page
// has an encrypted capture, or its note is sealed already (the note
// keeps its sealed state whatever the highlights are). Without the key
// a note that may be sealed counts as sealed.
func (st pageNoteState) sealedNote() bool {
	return st.enc || st.sealed != nil || st.maySeal
}

// loadPageNote reads the page at source through drv: the caller's
// scoped driver, or the instance's own for the system's housekeeping.
// The sealed key is k's, fetched before any lock: it calls no key
// provider.
func (s *Service) loadPageNote(ctx context.Context, drv storage.StorageDriver, source string, k noteKeys) (pageNoteState, error) {
	st := pageNoteState{source: source}
	store := drv.PageNotes()
	var err error
	if st.has, st.enc, err = pageHighlightKinds(ctx, drv.Objects(), source); err != nil {
		return st, err
	}
	if st.plain, err = getPageNote(ctx, store, source); err != nil {
		return st, err
	}
	if st.sealedKey, st.keyErr = k.sealedKey, k.keyErr; !st.noKey() {
		st.sealed, err = getPageNote(ctx, store, st.sealedKey)
		return st, err
	}
	if st.plain == nil {
		if st.maySeal = st.enc; !st.maySeal {
			if st.maySeal, err = store.HasSealed(ctx); err != nil {
				return st, fmt.Errorf("page note: %w", err)
			}
		}
	}
	return st, nil
}

func getPageNote(ctx context.Context, store storage.PageNoteStore, key string) (*storage.PageNote, error) {
	row, err := store.Get(ctx, key)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("page note: %w", err)
	}
	return row, nil
}

// writePageNote stores note as the page's next version: sealed when
// the page's note is (pageNoteState.sealedNote), else plain; the row
// under the other key is dropped in the same write.
func (s *Service) writePageNote(ctx context.Context, store storage.PageNoteStore, st pageNoteState, note string, k noteKeys) (PageNote, error) {
	next := st.version() + 1
	row := storage.PageNote{Key: st.source, Note: note, Version: next, UpdatedAt: time.Now().UTC()}
	drop := st.sealedKey
	if st.sealedNote() {
		if st.noKey() {
			return PageNote{}, st.keyErr
		}
		text, err := k.seal(note)
		if err != nil {
			return PageNote{}, err
		}
		row.Key, row.Note, row.Sealed, drop = st.sealedKey, text, true, st.source
	}
	if err := store.Put(ctx, row, drop); err != nil {
		return PageNote{}, err
	}
	return PageNote{Source: st.source, Note: note, Version: next}, nil
}

// clearPageNote empties the page's note under the key that holds it
// and keeps the version counting: an empty row, a sealed one keeping
// its sealed state (it holds no text, and a sealed key names no page).
// A page with no note stays without one. Without the key, a page whose
// note may be sealed is refused (keys.ErrUnavailable): a clear is never
// answered for a note it could not reach.
func (s *Service) clearPageNote(ctx context.Context, store storage.PageNoteStore, st pageNoteState) (PageNote, error) {
	if st.maySeal {
		return PageNote{}, st.keyErr
	}
	out := PageNote{Source: st.source, Version: st.version()}
	if out.Version == 0 {
		return out, nil
	}
	out.Version++
	now := time.Now().UTC()
	for _, r := range []*storage.PageNote{st.plain, st.sealed} {
		if r == nil {
			continue
		}
		if err := store.Put(ctx, storage.PageNote{Key: r.Key, Sealed: r.Sealed, Version: out.Version, UpdatedAt: now}, ""); err != nil {
			return PageNote{}, err
		}
	}
	return out, nil
}

// pageSetNote is the set note of the page at source for the owner and
// its version: the page's plain or sealed row. A sealed note stays the
// page's, and sealed, after its encrypted captures are gone. A plain
// note on a page with an encrypted capture (stored by a path that
// could not seal it) is sealed here, under the page's lock, and the
// plain row dropped. What cannot be read is reported in unavailable,
// the note left "", never shown in its sealed form: a sealed note that
// does not open, or one the key cannot reach (a plain note on a page
// with an encrypted capture included: it is not shown while it
// cannot be sealed).
func (s *Service) pageSetNote(ctx context.Context, source string) (note string, version int64, unavailable string, err error) {
	drv := s.Store(ctx)
	st, err := s.loadPageNote(ctx, drv, source, s.noteKeysFor(ctx, source, false))
	if err != nil {
		return "", 0, "", err
	}
	if st.enc && st.plain != nil {
		if st, unavailable = s.sealForRead(ctx, drv, st); unavailable != "" {
			return "", st.version(), unavailable, nil
		}
	}
	if st.maySeal {
		return "", st.version(), sealedNoteUnavailable, nil
	}
	cur := st.current()
	if cur == nil {
		return "", 0, "", nil
	}
	note, unavailable = s.openForRead(ctx, cur)
	return note, cur.Version, unavailable, nil
}

// sealForRead seals, under the page's lock, the plain note a read found
// on a page with an encrypted capture (sealPlainPageNote), and returns
// the page as it is now. What stops it is returned as the reason the
// note is unavailable: the read reports it and shows no note.
func (s *Service) sealForRead(ctx context.Context, drv storage.StorageDriver, st pageNoteState) (pageNoteState, string) {
	if st.noKey() {
		return st, sealedNoteUnavailable
	}
	k := s.noteKeysFor(ctx, st.source, true)
	defer k.close()
	err := drv.PageNotes().Locked(ctx, st.source, func(ctx context.Context) error {
		var lerr error
		st, lerr = s.sealPlainPageNote(ctx, drv, st.source, false, k)
		return lerr
	})
	if err != nil {
		return st, "the set note could not be sealed: " + err.Error()
	}
	return st, ""
}

// openForRead is the text of row for the owner's read: as stored when
// plain or empty, opened when sealed. Sealed text that does not open is
// never returned: the note is "" and the reason is returned instead.
func (s *Service) openForRead(ctx context.Context, row *storage.PageNote) (note, unavailable string) {
	if !row.Sealed || row.Note == "" {
		return row.Note, ""
	}
	opened, err := s.openPageNote(ctx, row.Key, row.Note)
	if err != nil {
		return "", "the sealed set note does not open: " + err.Error()
	}
	return opened, ""
}

// sealPlainPageNote moves the plain note of the page at source under
// its sealed key when the page has an encrypted capture, or when
// incoming says one is about to be stored: the plain text, when it is
// the newer, sealed at its version; the plain row dropped either way.
// It runs under the page's lock and reads the page afresh; a page with
// no plain note, or none of the two reasons, is left. Without the key a
// plain note with text stays and keys.ErrUnavailable is returned; a
// cleared plain row, holding no text, is left as it is.
func (s *Service) sealPlainPageNote(ctx context.Context, drv storage.StorageDriver, source string, incoming bool, k noteKeys) (pageNoteState, error) {
	store := drv.PageNotes()
	st, err := s.loadPageNote(ctx, drv, source, k)
	if err != nil || (!st.enc && !incoming) || st.plain == nil {
		return st, err
	}
	if st.noKey() {
		if st.plain.Note == "" {
			return st, nil
		}
		return st, st.keyErr
	}
	if st.current() != st.plain {
		if err := store.Delete(ctx, source); err != nil {
			return st, fmt.Errorf("page note: %w", err)
		}
		st.plain = nil
		return st, nil
	}
	row := storage.PageNote{Key: st.sealedKey, Sealed: true, Version: st.plain.Version, UpdatedAt: st.plain.UpdatedAt}
	if st.plain.Note != "" {
		if row.Note, err = k.seal(st.plain.Note); err != nil {
			return st, err
		}
	}
	if err := store.Put(ctx, row, source); err != nil {
		return st, fmt.Errorf("page note: %w", err)
	}
	st.sealed, st.plain = &row, nil
	return st, nil
}

// SealPageNotesFor seals, as the system (the instance's own driver,
// whoever stores the captures: captureSeal), the plain note of every
// page an encrypted capture in objs lands on, a highlight or not
// (storage.EncryptedCapturePages; sealPlainPageNote), each under its
// page's lock. Every path that stores such a capture (a local capture,
// raw, inbox or through the worker, and federation) calls it before it
// stores anything, so the capture fails closed: without the key, a page
// holding a plain note with text fails it (keys.ErrUnavailable) and
// nothing is stored; and once a note is sealed every later write of it
// stays sealed. It calls it again once the captures are stored, for a
// note a concurrent writer stored plain in between. The error names no
// page. A page with no plain note costs one keyed read under its lock:
// its captures are not listed and the key provider is not called.
func (s *Service) SealPageNotesFor(ctx context.Context, objs []storage.KnowledgeObject) error {
	pages := storage.EncryptedCapturePages(objs)
	if len(pages) == 0 {
		return nil
	}
	cs := captureSeal{drv: s.store}
	for _, page := range pages {
		if err := s.sealForCapture(ctx, cs, page); err != nil {
			return fmt.Errorf("seal the set note of an encrypted capture's page: %w", err)
		}
	}
	return nil
}

// captureSeal is the instance's own driver for the seal step of an
// encrypted capture, whoever stores it: the step only moves a plain
// note under its sealed key and reports nothing of it.
type captureSeal struct{ drv storage.StorageDriver }

// sealForCapture seals the plain note of page, if any. Under the page's
// lock it first reads the plain note: none, and it is done. One found,
// it fetches the key material outside the lock (noteKeysFor: nothing
// under a lock calls the key provider) and seals under the lock again,
// reading the page afresh.
func (s *Service) sealForCapture(ctx context.Context, cs captureSeal, page string) error {
	store := cs.drv.PageNotes()
	var k *noteKeys
	defer func() {
		if k != nil {
			k.close()
		}
	}()
	for {
		needKeys := false
		err := store.Locked(ctx, page, func(ctx context.Context) error {
			plain, err := getPageNote(ctx, store, page)
			if err != nil || plain == nil {
				return err
			}
			if k == nil {
				needKeys = true
				return nil
			}
			_, err = s.sealPlainPageNote(ctx, cs.drv, page, true, *k)
			return err
		})
		if err != nil || !needKeys {
			return err
		}
		fetched := s.noteKeysFor(ctx, page, true)
		k = &fetched
	}
}

// pagesOf names the pages whose highlights o can be (storage.PagesOf).
func pagesOf(o *storage.KnowledgeObject) []string { return storage.PagesOf(o) }

// pageHighlightKinds reports whether the page at source has a highlight
// in objs (an active capture carrying an anchor: what PageHighlights
// shows), and whether any capture of the page, a highlight or not, in
// any status, is encrypted (an encrypted selection keeps no anchor; an
// encrypted capture in the inbox, raw or discarded is the page's
// encrypted content as much as an active one). The listing lifts the
// status filter (storage.ObjectStatusAll) for the sealed decision.
func pageHighlightKinds(ctx context.Context, objs storage.ObjectStore, source string) (has, sealed bool, err error) {
	var pos *storage.ObjectPosition
	for {
		rows, _, err := objs.List(ctx, storage.ObjectFilter{
			PageSource: source, Status: storage.ObjectStatusAll,
			Sort: storage.SortCreatedID, Dir: "asc", AfterKey: pos, Limit: MaxPageHighlights,
		})
		if err != nil {
			return false, false, fmt.Errorf("page highlights: %w", err)
		}
		for _, o := range rows {
			if _, ok := storage.AnchorOf(o.Metadata); ok && o.Status == storage.ObjectStatusActive {
				has = true
			}
			sealed = sealed || o.Encrypted
			if has && sealed {
				return true, true, nil
			}
		}
		if len(rows) < MaxPageHighlights {
			return has, sealed, nil
		}
		last := rows[len(rows)-1]
		pos = &storage.ObjectPosition{CreatedAt: last.CreatedAt, ID: last.ID}
	}
}

// sealedPageNoteKey is the key of the sealed note of the page at
// source: a keyed hash of the URL under the content hash key of
// encrypted captures, so the row names the page to no one without the
// key. keys.ErrUnavailable without a key provider; never a plain hash.
func (s *Service) sealedPageNoteKey(ctx context.Context, source string) (string, error) {
	key, err := s.sealHashKey(ctx)
	if err != nil {
		return "", err
	}
	m := hmac.New(sha256.New, key)
	_, _ = m.Write([]byte("page-note\x00" + source)) // hash.Hash.Write never fails
	return storage.PageNoteSealedKeyPrefix + hex.EncodeToString(m.Sum(nil)), nil
}

// noteKeys is the key material the note steps of one page use under
// the page's lock, fetched before the lock is taken (noteKeysFor): the
// page's sealed key and, for a step that may seal, a prepared envelope.
// Nothing under the lock calls the key provider, so a slow or failing
// provider never holds the lock (on SQLite, the database write lock),
// and a failure is met once, before it, never retried under it.
type noteKeys struct {
	sealedKey string // "" when keyErr says why
	keyErr    error
	env       *keys.PreparedEnvelope // nil when sealErr says why
	sealErr   error
}

// noteKeysFor fetches the key material of the page at source: its
// sealed key (the content hash key: on first use created and stored, a
// write that on SQLite would queue behind the lock's own transaction)
// and, when seal is true, an envelope prepared under the key provider,
// bound to the sealed key. A failure is kept in the result for the
// locked code to meet.
func (s *Service) noteKeysFor(ctx context.Context, source string, seal bool) noteKeys {
	var k noteKeys
	if k.sealedKey, k.keyErr = s.sealedPageNoteKey(ctx, source); k.keyErr != nil || !seal {
		return k
	}
	if s.keyProvider == nil {
		k.sealErr = fmt.Errorf("seal page note: %w", keys.ErrUnavailable)
		return k
	}
	if k.env, k.sealErr = keys.PrepareEnvelope(ctx, s.keyProvider, pageNoteAAD(k.sealedKey)); k.sealErr != nil {
		k.sealErr = fmt.Errorf("seal page note: %w", k.sealErr)
	}
	return k
}

// close zeroes the prepared envelope's key.
func (k noteKeys) close() { k.env.Close() }

// seal seals note with the prepared envelope, bound to the sealed key;
// it calls no key provider.
func (k noteKeys) seal(note string) (string, error) {
	if k.keyErr != nil {
		return "", k.keyErr
	}
	if k.env == nil {
		if k.sealErr == nil {
			return "", errors.New("seal page note: no envelope prepared")
		}
		return "", k.sealErr
	}
	env, err := k.env.Seal([]byte(note))
	if err != nil {
		return "", fmt.Errorf("seal page note: %w", err)
	}
	return keys.FieldCiphertextPrefix + base64.StdEncoding.EncodeToString(env), nil
}

func pageNoteAAD(key string) []byte { return []byte("page_note:" + key) }

// openPageNote opens the sealed text of the row at key.
func (s *Service) openPageNote(ctx context.Context, key, text string) (string, error) {
	if s.keyProvider == nil {
		return "", fmt.Errorf("open page note: %w", keys.ErrUnavailable)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(text, keys.FieldCiphertextPrefix))
	if err != nil || !strings.HasPrefix(text, keys.FieldCiphertextPrefix) {
		return "", errors.New("open page note: not sealed text")
	}
	plain, err := keys.OpenEnvelope(ctx, s.keyProvider, raw, pageNoteAAD(key))
	if err != nil {
		return "", fmt.Errorf("open page note: %w", err)
	}
	return string(plain), nil
}

// ErrSealedPageNoteUnerasable says an erasure cannot be complete now: a
// sealed set note is stored and the key provider cannot name it, so the
// note of an erased page could be left. It wraps keys.ErrUnavailable.
var ErrSealedPageNoteUnerasable = fmt.Errorf("a sealed set note cannot be erased until the key is available: %w", keys.ErrUnavailable)

// SealedPageNotesErasable reports whether an erasure by the caller of
// ctx can delete every set note it meets: nil when the key provider
// names sealed note keys, or no sealed note is stored;
// ErrSealedPageNoteUnerasable otherwise. Every owner's erasure checks
// it before it deletes anything (eraseNotesFirst): once a page's
// captures are erased nothing names the page, and its sealed note could
// no longer be found when the key is back. Any other caller's erasure
// meets no note: nil, nothing read.
func (s *Service) SealedPageNotesErasable(ctx context.Context) error {
	own, ok := s.asOwner(ctx)
	if !ok {
		return nil
	}
	return s.sealedNotesErasable(ctx, own)
}

func (s *Service) sealedNotesErasable(ctx context.Context, own ownerNotes) error {
	if _, err := s.sealHashKey(ctx); err == nil {
		return nil
	}
	has, err := own.drv.PageNotes().HasSealed(ctx)
	if err != nil {
		return fmt.Errorf("page note: %w", err)
	}
	if has {
		return ErrSealedPageNoteUnerasable
	}
	return nil
}

// eraseNoteStep is an owner's erasure's set note step: the owner's
// access to the notes and the pages whose notes go with the erasure.
// Any other caller's erasure has none (nil): it never deletes, counts
// or checks a note, nor the holds on one.
type eraseNoteStep struct {
	own   ownerNotes
	pages []string
}

// eraseNotesFirst runs an erasure's set note step before it deletes
// any object. An erasure with no note step, or naming no page, meets no
// note: nothing is checked. Otherwise it refuses, nothing deleted, while a page's note is
// held (checkPageNoteHolds: storage.ErrObjectHeld); checks that every
// sealed note can be named (SealedPageNotesErasable); then deletes the
// notes of pages (erasePageNotes). A sealed note that cannot be named,
// found by the check or by the deletion (stored after the check), stops
// the erasure with ErrSealedPageNoteUnerasable while the objects are
// all still stored: they name the page, so the erasure run again once
// the key is back finds its note. Notes deleted before the stop stay
// deleted; erasing them was the intent.
func (s *Service) eraseNotesFirst(ctx context.Context, step *eraseNoteStep) (int, error) {
	if step == nil || len(step.pages) == 0 {
		return 0, nil
	}
	if err := s.checkNoteHoldsOfErased(ctx, step); err != nil {
		return 0, err
	}
	if err := s.sealedNotesErasable(ctx, step.own); err != nil {
		return 0, err
	}
	deleted, sealedUnavailable, err := s.erasePageNotes(ctx, step.own, step.pages)
	if err != nil {
		return deleted, err
	}
	if sealedUnavailable {
		return deleted, ErrSealedPageNoteUnerasable
	}
	return deleted, nil
}

// eraseNotesAfter runs an erasure's set note step again once its
// objects are deleted: a note set for one of the pages after the first
// step, while the page's captures were still stored (SetPageNote
// allows it then), is deleted too. Once the captures are gone a note
// can no longer be set for a page left with no highlight. A sealed note
// the key cannot name now is left and logged: the objects are gone and
// the erasure stands.
func (s *Service) eraseNotesAfter(ctx context.Context, step *eraseNoteStep) (int, error) {
	if step == nil {
		return 0, nil
	}
	deleted, sealedUnavailable, err := s.erasePageNotes(ctx, step.own, step.pages)
	if sealedUnavailable {
		slog.Warn("erase: a sealed set note stored during the erasure could not be named: the key became unavailable")
	}
	return deleted, err
}

// checkNoteHoldsOfErased refuses an erasure while the note of one of
// its pages is held (checkPageNoteHolds), checking only the pages that
// have a note (pagesWithNote): a page with none has no note to hold,
// and the holds on its captures are their own.
func (s *Service) checkNoteHoldsOfErased(ctx context.Context, step *eraseNoteStep) error {
	pages, err := s.pagesWithNote(ctx, step.own, step.pages)
	if err != nil {
		return err
	}
	return s.checkPageNoteHolds(ctx, step.own, pages)
}

// pagesWithNote keeps, of pages, those that have a note: a plain row,
// or a sealed row under the page's sealed key, a cleared one included;
// without the key, every page while a sealed note is stored on the
// instance (it may be the page's).
func (s *Service) pagesWithNote(ctx context.Context, own ownerNotes, pages []string) ([]string, error) {
	store := own.drv.PageNotes()
	var with []string
	for _, page := range pages {
		has, err := hasPageNoteRow(ctx, store, page)
		if err == nil && !has {
			if key, kerr := s.sealedPageNoteKey(ctx, page); kerr == nil {
				has, err = hasPageNoteRow(ctx, store, key)
			} else {
				has, err = store.HasSealed(ctx)
			}
		}
		if err != nil {
			return nil, fmt.Errorf("page note: %w", err)
		}
		if has {
			with = append(with, page)
		}
	}
	return with, nil
}

func hasPageNoteRow(ctx context.Context, store storage.PageNoteStore, key string) (bool, error) {
	row, err := getPageNote(ctx, store, key)
	return row != nil, err
}

// checkPageNoteHolds refuses a change to (a set, a clear, an erasure
// of) the notes of pages while one is held: the page key itself (an address-level hold or a capture
// stored under it), or any capture of the page (storage.ObjectFilter
// PageSource), has an active hold. A page's note is the page's, not one
// capture's: a hold on any of its captures holds it. Read through the
// owner's access (the instance's own driver): only the owner, whose
// note it is, meets these holds.
func (s *Service) checkPageNoteHolds(ctx context.Context, own ownerNotes, pages []string) error {
	holds := own.drv.Holds()
	if holds == nil {
		return nil
	}
	for _, page := range pages {
		active, err := holds.ListActiveBySourceKey(ctx, page)
		if err != nil {
			return fmt.Errorf("check holds on a page's set note: %w", err)
		}
		if len(active) > 0 {
			return &storage.HoldError{ObjectID: active[0].ObjectID, Holds: active}
		}
		if err := eachPageCapture(ctx, own, page, func(o *storage.KnowledgeObject) (bool, error) {
			active, err := holds.ListActive(ctx, o.ID)
			if err != nil {
				return false, err
			}
			if len(active) > 0 {
				return false, &storage.HoldError{ObjectID: o.ID, Holds: active}
			}
			return true, nil
		}); err != nil {
			var held *storage.HoldError
			if errors.As(err, &held) {
				return err
			}
			return fmt.Errorf("check holds on a page's set note: %w", err)
		}
	}
	return nil
}

// eachPageCapture calls fn with every capture of the page, a highlight
// or not, in any status (storage.ObjectFilter PageSource), read
// through the owner's access (the instance's own driver), until fn
// returns false or an error.
func eachPageCapture(ctx context.Context, own ownerNotes, page string, fn func(o *storage.KnowledgeObject) (bool, error)) error {
	var pos *storage.ObjectPosition
	for {
		rows, _, err := own.drv.Objects().List(ctx, storage.ObjectFilter{
			PageSource: page, Status: storage.ObjectStatusAll,
			Sort: storage.SortCreatedID, Dir: "asc", AfterKey: pos, Limit: MaxPageHighlights,
		})
		if err != nil {
			return err
		}
		for _, o := range rows {
			more, err := fn(o)
			if err != nil || !more {
				return err
			}
		}
		if len(rows) < MaxPageHighlights {
			return nil
		}
		last := rows[len(rows)-1]
		pos = &storage.ObjectPosition{CreatedAt: last.CreatedAt, ID: last.ID}
	}
}

// pagesLeftBare keeps, of pages, those no capture is left on once the
// objects in erased are gone: the pages whose set note goes with an
// erasure by id or an expiry (EraseObject). A page with any other
// capture keeps its note: the note goes with the page's last capture.
func pagesLeftBare(ctx context.Context, own ownerNotes, pages []string, erased map[string]bool) ([]string, error) {
	var bare []string
	for _, page := range pages {
		left := false
		if err := eachPageCapture(ctx, own, page, func(o *storage.KnowledgeObject) (bool, error) {
			left = !erased[o.ID]
			return !left, nil
		}); err != nil {
			return nil, fmt.Errorf("list a page's captures: %w", err)
		}
		if !left {
			bare = append(bare, page)
		}
	}
	return bare, nil
}

// erasePageNotes deletes, through the owner's access (the instance's
// own driver), every note of the pages the erased objects were
// highlights of (pagesOf, and the erased
// source key itself): the plain row and the sealed one. An erasure
// leaves neither the note's text nor the page's address. A sealed row
// the key cannot name, when one may be stored, is not deleted and
// reported: sealedUnavailable is true and the erasure does not claim it.
func (s *Service) erasePageNotes(ctx context.Context, own ownerNotes, pages []string) (deleted int, sealedUnavailable bool, err error) {
	if len(pages) == 0 {
		return 0, false, nil
	}
	store := own.drv.PageNotes()
	for _, page := range pages {
		key, kerr := s.sealedPageNoteKey(ctx, page)
		err := store.Locked(ctx, page, func(ctx context.Context) error {
			keysOf := []string{page}
			if kerr == nil {
				keysOf = append(keysOf, key)
			} else if !sealedUnavailable {
				has, err := store.HasSealed(ctx)
				if err != nil {
					return fmt.Errorf("page note: %w", err)
				}
				sealedUnavailable = has
			}
			for _, k := range keysOf {
				row, err := getPageNote(ctx, store, k)
				if err != nil {
					return err
				}
				if row == nil {
					continue
				}
				if err := store.Delete(ctx, k); err != nil {
					return fmt.Errorf("page note: %w", err)
				}
				deleted++
			}
			return nil
		})
		if err != nil {
			return deleted, sealedUnavailable, fmt.Errorf("erase the set note of a page: %w", err)
		}
	}
	return deleted, sealedUnavailable, nil
}

// ownerNotes is the owner's access to the set notes: the instance's own
// driver, handed out by asOwner alone. Every step that reads or writes
// the notes, or the holds and captures of their pages, as the instance
// takes one, so it runs for the owner (and the system, which acts as
// the owner) and no other caller.
type ownerNotes struct{ drv storage.StorageDriver }

// asOwner hands out the owner's access to the set notes when the caller
// of ctx is the owner (ownerOf); any other caller gets ok false.
func (s *Service) asOwner(ctx context.Context) (own ownerNotes, ok bool) {
	if !ownerOf(ctx) {
		return ownerNotes{}, false
	}
	return ownerNotes{drv: s.store}, true
}

// ownerOf reports whether the caller of ctx is the owner: the
// unrestricted viewer. A context with no viewer is not, as the scoped
// store treats it.
func ownerOf(ctx context.Context) bool {
	v, ok := sharing.FromContext(ctx)
	return ok && v.IsUnrestricted()
}
