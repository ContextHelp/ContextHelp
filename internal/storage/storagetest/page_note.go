package storagetest

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// PageNoteConformance pins the page note store: a missing key is
// ErrNotFound; Put stores a note as given (text, sealed flag, time),
// replaces the note under its key and drops the note under drop in the
// same write; Delete removes a note and is no error on a missing one;
// keys are exact (a URL is not a prefix of another); HasSealed says
// whether any sealed note is stored; Locked commits what fn wrote,
// rolls it all back on an error and runs the callers of one page one
// after the other; a restricted or nil viewer's store refuses every
// method and nothing lands.
func PageNoteConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	notes := drv.PageNotes()
	at := fixtureTime()
	const page = "https://example.com/post"

	if _, err := notes.Get(ctx, page); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Get(missing) err = %v, want ErrNotFound", err)
	}
	plain := storage.PageNote{Key: page, Note: "the set's point", Version: 1, UpdatedAt: at}
	if err := notes.Put(ctx, plain, ""); err != nil {
		t.Fatalf("Put: %v", err)
	}
	assertPageNote(t, notes, plain)
	if err := notes.Put(ctx, storage.PageNote{Key: page, Note: "no version", UpdatedAt: at}, ""); err == nil {
		t.Fatal("Put(version 0) = nil, want an error")
	}
	assertPageNote(t, notes, plain)
	if _, err := notes.Get(ctx, page+"/more"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Get(longer url) err = %v, want ErrNotFound: keys are exact", err)
	}

	replaced := storage.PageNote{Key: page, Note: "rewritten", Version: 2, UpdatedAt: at.Add(1e9)}
	if err := notes.Put(ctx, replaced, page); err != nil {
		t.Fatalf("Put(replace, drop = own key): %v", err)
	}
	assertPageNote(t, notes, replaced)

	sealed := storage.PageNote{Key: storage.PageNoteSealedKeyPrefix + "ab12", Note: "ctxt:enc:v1:AAAA", Sealed: true, Version: 3, UpdatedAt: at.Add(2e9)}
	if err := notes.Put(ctx, sealed, page); err != nil {
		t.Fatalf("Put(sealed, drop plain): %v", err)
	}
	assertPageNote(t, notes, sealed)
	if _, err := notes.Get(ctx, page); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Get(dropped plain) err = %v, want ErrNotFound", err)
	}

	if err := notes.Delete(ctx, sealed.Key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := notes.Get(ctx, sealed.Key); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Get(deleted) err = %v, want ErrNotFound", err)
	}
	if err := notes.Delete(ctx, sealed.Key); err != nil {
		t.Fatalf("Delete(missing) = %v, want nil", err)
	}

	pageNoteHasSealed(t, notes)
	pageNoteLocked(t, notes)
	pageNoteRestricted(t, drv, plain)
}

// pageNoteHasSealed: no sealed note, no matter how many plain ones, is
// false; one sealed row is true until it is deleted.
func pageNoteHasSealed(t *testing.T, notes storage.PageNoteStore) {
	t.Helper()
	ctx := context.Background()
	has := func() bool {
		t.Helper()
		got, err := notes.HasSealed(ctx)
		if err != nil {
			t.Fatalf("HasSealed: %v", err)
		}
		return got
	}
	if has() {
		t.Fatal("HasSealed on a store with no sealed note = true")
	}
	plain := storage.PageNote{Key: "https://example.com/plain-only", Note: "plain", Version: 1, UpdatedAt: fixtureTime()}
	if err := notes.Put(ctx, plain, ""); err != nil {
		t.Fatalf("Put(plain): %v", err)
	}
	if has() {
		t.Fatal("HasSealed with a plain note only = true")
	}
	sealed := storage.PageNote{Key: storage.PageNoteSealedKeyPrefix + "cd34", Note: "ctxt:enc:v1:BBBB", Sealed: true, Version: 1, UpdatedAt: fixtureTime()}
	if err := notes.Put(ctx, sealed, ""); err != nil {
		t.Fatalf("Put(sealed): %v", err)
	}
	if !has() {
		t.Fatal("HasSealed with a sealed note = false")
	}
	for _, k := range []string{plain.Key, sealed.Key} {
		if err := notes.Delete(ctx, k); err != nil {
			t.Fatalf("Delete(%s): %v", k, err)
		}
	}
	if has() {
		t.Fatal("HasSealed after the sealed note is deleted = true")
	}
}

// pageNoteLocked: what fn writes through the context it receives lands
// when fn returns nil and none of it when fn fails; callers of one page
// queue, so read-modify-write cycles inside Locked lose no update.
func pageNoteLocked(t *testing.T, notes storage.PageNoteStore) {
	t.Helper()
	ctx := context.Background()
	const page = "https://example.com/locked"
	at := fixtureTime()

	boom := errors.New("boom")
	err := notes.Locked(ctx, page, func(ctx context.Context) error {
		if err := notes.Put(ctx, storage.PageNote{Key: page, Note: "rolled back", Version: 1, UpdatedAt: at}, ""); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("Locked(failing fn) err = %v, want fn's error", err)
	}
	if _, err := notes.Get(ctx, page); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Get after a failed Locked err = %v, want ErrNotFound: the write rolls back", err)
	}

	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- notes.Locked(ctx, page, func(ctx context.Context) error {
				n := 0
				cur, err := notes.Get(ctx, page)
				switch {
				case errors.Is(err, storage.ErrNotFound):
				case err != nil:
					return err
				default:
					if n, err = strconv.Atoi(cur.Note); err != nil {
						return fmt.Errorf("note %q: %w", cur.Note, err)
					}
				}
				return notes.Put(ctx, storage.PageNote{Key: page, Note: strconv.Itoa(n + 1), Version: int64(n + 1), UpdatedAt: at}, "")
			})
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("Locked(counter): %v", err)
		}
	}
	got, err := notes.Get(ctx, page)
	if err != nil {
		t.Fatalf("Get(counter): %v", err)
	}
	if got.Note != strconv.Itoa(workers) {
		t.Fatalf("counter = %s after %d locked increments: an update was lost", got.Note, workers)
	}
	if err := notes.Delete(ctx, page); err != nil {
		t.Fatalf("Delete(counter): %v", err)
	}
}

func assertPageNote(t *testing.T, notes storage.PageNoteStore, want storage.PageNote) {
	t.Helper()
	got, err := notes.Get(context.Background(), want.Key)
	if err != nil {
		t.Fatalf("Get(%s): %v", want.Key, err)
	}
	if got.Key != want.Key || got.Note != want.Note || got.Sealed != want.Sealed || got.Version != want.Version || !got.UpdatedAt.Equal(want.UpdatedAt) {
		t.Fatalf("Get(%s) = %+v, want %+v", want.Key, *got, want)
	}
}

// pageNoteRestricted: a restricted or nil viewer's Put, Get, Delete,
// HasSealed and Locked refuse with ErrRestrictedViewer and never reach the driver; the
// owner's land.
func pageNoteRestricted(t *testing.T, drv storage.StorageDriver, n storage.PageNote) {
	t.Helper()
	ctx := context.Background()
	if err := drv.PageNotes().Put(ctx, n, ""); err != nil {
		t.Fatalf("owner Put: %v", err)
	}
	for _, v := range []struct {
		name   string
		viewer storage.Viewer
	}{{"restricted", viewerNothing}, {"nil", nil}} {
		scoped := storage.ScopedDriver(v.viewer, drv).PageNotes()
		if got, err := scoped.Get(ctx, n.Key); !errors.Is(err, storage.ErrRestrictedViewer) || got != nil {
			t.Errorf("%s Get = %v, %v; want nil, ErrRestrictedViewer", v.name, got, err)
		}
		other := n
		other.Note = "overwritten by " + v.name
		if err := scoped.Put(ctx, other, ""); !errors.Is(err, storage.ErrRestrictedViewer) {
			t.Errorf("%s Put err = %v, want ErrRestrictedViewer", v.name, err)
		}
		if err := scoped.Delete(ctx, n.Key); !errors.Is(err, storage.ErrRestrictedViewer) {
			t.Errorf("%s Delete err = %v, want ErrRestrictedViewer", v.name, err)
		}
		if got, err := scoped.HasSealed(ctx); !errors.Is(err, storage.ErrRestrictedViewer) || got {
			t.Errorf("%s HasSealed = %v, %v; want false, ErrRestrictedViewer", v.name, got, err)
		}
		ran := false
		if err := scoped.Locked(ctx, n.Key, func(context.Context) error { ran = true; return nil }); !errors.Is(err, storage.ErrRestrictedViewer) || ran {
			t.Errorf("%s Locked err = %v, fn ran = %v; want ErrRestrictedViewer, not run", v.name, err, ran)
		}
		assertPageNote(t, drv.PageNotes(), n)
	}
	if err := storage.ScopedDriver(viewerUnrestricted, drv).PageNotes().Delete(ctx, n.Key); err != nil {
		t.Fatalf("owner Delete through the scoped driver: %v", err)
	}
	if _, err := drv.PageNotes().Get(ctx, n.Key); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("owner Delete did not land: %v", err)
	}
}
