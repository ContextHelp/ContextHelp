package service

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// lockWatch counts key provider calls made while a page's lock is held.
type lockWatch struct {
	held      atomic.Int32
	underLock atomic.Int32
}

type lockWatchNotes struct {
	storage.PageNoteStore
	w *lockWatch
}

func (n lockWatchNotes) Locked(ctx context.Context, page string, fn func(context.Context) error) error {
	return n.PageNoteStore.Locked(ctx, page, func(ctx context.Context) error {
		n.w.held.Add(1)
		defer n.w.held.Add(-1)
		return fn(ctx)
	})
}

type lockWatchDriver struct {
	storage.StorageDriver
	w *lockWatch
}

func (d lockWatchDriver) PageNotes() storage.PageNoteStore {
	return lockWatchNotes{PageNoteStore: d.StorageDriver.PageNotes(), w: d.w}
}

func (d lockWatchDriver) InstanceKeys() storage.InstanceKeyStore {
	return d.StorageDriver.(storage.InstanceKeysProvider).InstanceKeys()
}

type lockWatchKeys struct {
	keys.Provider
	w *lockWatch
}

func (k lockWatchKeys) note() {
	if k.w.held.Load() > 0 {
		k.w.underLock.Add(1)
	}
}

func (k lockWatchKeys) Current(ctx context.Context) (string, error) {
	k.note()
	return k.Provider.Current(ctx)
}

func (k lockWatchKeys) Wrap(ctx context.Context, id string, m, aad []byte) ([]byte, string, error) {
	k.note()
	return k.Provider.Wrap(ctx, id, m, aad)
}

func (k lockWatchKeys) Unwrap(ctx context.Context, id string, w, aad []byte) ([]byte, error) {
	k.note()
	return k.Provider.Unwrap(ctx, id, w, aad)
}

// Nothing under a page's lock calls the key provider: the key material
// a note step needs is fetched before the lock is taken, and a failure
// met under the lock is not retried there. Covers the set (sealed,
// plain, clear), the owner's read that seals a plain note, the seal of
// an encrypted capture's page and the erasure, with the provider up and
// down.
func TestPageNoteLockCallsNoKeyProvider(t *testing.T) {
	const page = "https://example.com/key-before-lock"
	env := func(t *testing.T, down bool) (*Service, storage.StorageDriver, keys.Provider, *lockWatch) {
		t.Helper()
		w := &lockWatch{}
		base := storageutil.NewTestDriver(t)
		kp := memKeys(t)
		prov := kp
		if down {
			prov = downKeys{kp}
		}
		drv := lockWatchDriver{StorageDriver: base, w: w}
		return noteSvc(drv, lockWatchKeys{Provider: prov, w: w}), base, kp, w
	}
	t.Run("up: sealed set, clear, read, capture seal, erase", func(t *testing.T) {
		svc, drv, kp, w := env(t, false)
		storeHighlight(t, drv, kp, page, "kl-enc")
		_, err := svc.SetPageNote(ownerCtx(), page, "sealed", 0)
		require.NoError(t, err)
		n, err := svc.SetPageNote(ownerCtx(), page, "", 0)
		require.NoError(t, err)
		require.NoError(t, drv.PageNotes().Put(ownerCtx(), storage.PageNote{Key: page, Note: "plain", Version: n.Version + 1, UpdatedAt: time.Now()}, ""))
		assert.Equal(t, "plain", pageNoteOf(ownerCtx(), t, svc, page).SetNote)
		require.NoError(t, drv.PageNotes().Put(ownerCtx(), storage.PageNote{Key: page, Note: "plain again", Version: n.Version + 5, UpdatedAt: time.Now()}, ""))
		require.NoError(t, svc.SealPageNotesFor(ownerCtx(), []storage.KnowledgeObject{{Source: page, Encrypted: true}}))
		_, err = svc.EraseBySourceKey(ownerCtx(), EraseBySourceOptions{SourceKey: page})
		require.NoError(t, err)
		assert.Zero(t, w.underLock.Load(), "key provider calls under a page's lock")
	})
	t.Run("down: sealed set, plain set, erase", func(t *testing.T) {
		svc, drv, kp, w := env(t, true)
		storeHighlight(t, drv, kp, page, "kl-enc")
		_, err := svc.SetPageNote(ownerCtx(), page, "sealed", 0)
		require.ErrorIs(t, err, keys.ErrUnavailable)
		const plainPage = "https://example.com/key-before-lock-plain"
		storeHighlight(t, drv, nil, plainPage, "kl-plain")
		_, err = svc.SetPageNote(ownerCtx(), plainPage, "plain", 0)
		require.NoError(t, err)
		_, err = svc.EraseBySourceKey(ownerCtx(), EraseBySourceOptions{SourceKey: plainPage})
		require.NoError(t, err)
		assert.Zero(t, w.underLock.Load(), "key provider calls (retries) under a page's lock")
	})
}

// blockingKeys holds Wrap, once armed, until released.
type blockingKeys struct {
	keys.Provider
	armed   atomic.Bool
	entered chan struct{}
	release chan struct{}
}

func (b *blockingKeys) Wrap(ctx context.Context, id string, m, aad []byte) ([]byte, string, error) {
	if b.armed.CompareAndSwap(true, false) {
		close(b.entered)
		<-b.release
	}
	return b.Provider.Wrap(ctx, id, m, aad)
}

// A slow key provider does not hold a page's lock: on SQLite that lock
// is the database write lock. The set note is held inside the key
// provider until released; an unrelated capture written meanwhile is
// stored while the set note is still held there, never refused with
// "database is locked" nor left waiting for the release. Only then is
// the provider released and the set note completes.
func TestSlowKeyProviderLeavesUnrelatedWrites(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	kp := memKeys(t)
	gate := &blockingKeys{Provider: kp, entered: make(chan struct{}), release: make(chan struct{})}
	svc := noteSvc(drv, gate)
	const page = "https://example.com/slow-key"
	storeHighlight(t, drv, kp, page, "sk-enc")
	_ = sealedKeyOf(t, svc, page) // the content hash key exists: only the seal waits
	gate.armed.Store(true)
	released := false
	release := func() {
		if !released {
			released = true
			close(gate.release)
		}
	}
	t.Cleanup(release)
	set := make(chan error, 1)
	go func() { _, err := svc.SetPageNote(ownerCtx(), page, "sealed", 0); set <- err }()
	select {
	case <-gate.entered:
	case err := <-set:
		t.Fatalf("the set note returned (%v) without calling its key provider", err)
	}

	at := time.Now().UTC()
	wrote := make(chan error, 1)
	go func() {
		wrote <- drv.Objects().Create(ownerCtx(), &storage.KnowledgeObject{ID: "sk-other", Type: "note", RawContent: "x", Source: "elsewhere",
			ContentHash: "sha256:sk-other", Status: storage.ObjectStatusActive, CreatedAt: at, UpdatedAt: at})
	}()
	var err error
	select {
	case err = <-wrote:
	case err = <-set:
		t.Fatalf("the set note returned (%v) while its key provider call was held", err)
	}
	require.NoError(t, err, "an unrelated write while the key provider is held")
	select {
	case err = <-set:
		t.Fatalf("the set note returned (%v) before its key provider call was released", err)
	default:
	}
	release()
	require.NoError(t, <-set)
}

// countingKeys counts every key provider call; once failWrap is set,
// Wrap fails (keys.ErrUnavailable).
type countingKeys struct {
	keys.Provider
	calls    atomic.Int32
	failWrap atomic.Bool
}

func (c *countingKeys) Current(ctx context.Context) (string, error) {
	c.calls.Add(1)
	return c.Provider.Current(ctx)
}

func (c *countingKeys) Wrap(ctx context.Context, id string, m, aad []byte) ([]byte, string, error) {
	c.calls.Add(1)
	if c.failWrap.Load() {
		return nil, "", keys.ErrUnavailable
	}
	return c.Provider.Wrap(ctx, id, m, aad)
}

func (c *countingKeys) Unwrap(ctx context.Context, id string, w, aad []byte) ([]byte, error) {
	c.calls.Add(1)
	return c.Provider.Unwrap(ctx, id, w, aad)
}

// A set note on a page that is not sealed prepares no envelope: once
// the content hash key is known (it names the page's sealed row), the
// key provider sees no call, a failing one included, and the note is
// stored plain. A page with an encrypted capture still gets a sealed
// note.
func TestSetPageNote_PlainPageCallsNoKeyProvider(t *testing.T) {
	RunSetPageNotePlainPageCallsNoKeyProvider(t, storageutil.NewTestDriver)
}

func RunSetPageNotePlainPageCallsNoKeyProvider(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	const plainPage = "https://example.com/plain-no-envelope"
	const encPage = "https://example.com/enc-envelope"
	for _, failing := range []bool{false, true} {
		name := map[bool]string{false: "provider up", true: "wrap failing"}[failing]
		t.Run(name, func(t *testing.T) {
			drv := newDriver(t)
			kp := memKeys(t)
			ck := &countingKeys{Provider: kp}
			svc := noteSvc(drv, ck)
			storeHighlight(t, drv, nil, plainPage, "pe-plain")
			_ = sealedKeyOf(t, svc, plainPage) // the content hash key is known
			ck.calls.Store(0)
			ck.failWrap.Store(failing)

			n, err := svc.SetPageNote(ownerCtx(), plainPage, "plain text", 0)
			require.NoError(t, err)
			assert.Equal(t, PageNote{Source: plainPage, Note: "plain text", Version: 1}, n)
			n, err = svc.SetPageNote(ownerCtx(), plainPage, "plain again", 1)
			require.NoError(t, err)
			assert.Equal(t, int64(2), n.Version)
			assert.Zero(t, ck.calls.Load(), "key provider calls for a plain page's note")
			row := noteRow(t, drv, plainPage)
			require.NotNil(t, row)
			assert.False(t, row.Sealed)
			assert.Equal(t, "plain again", row.Note)
			assert.Nil(t, noteRow(t, drv, sealedKeyOf(t, svc, plainPage)))

			storeHighlight(t, drv, kp, encPage, "pe-enc")
			_, err = svc.SetPageNote(ownerCtx(), encPage, "sealed text", 0)
			if failing {
				require.ErrorIs(t, err, keys.ErrUnavailable)
				assert.Nil(t, noteRow(t, drv, encPage))
				assert.Nil(t, noteRow(t, drv, sealedKeyOf(t, svc, encPage)))
				return
			}
			require.NoError(t, err)
			assert.Positive(t, ck.calls.Load(), "a sealed note is sealed under the key provider")
			assert.Nil(t, noteRow(t, drv, encPage), "no row names the page")
			sealed := noteRow(t, drv, sealedKeyOf(t, svc, encPage))
			require.NotNil(t, sealed)
			assert.True(t, sealed.Sealed)
			assert.NotContains(t, sealed.Note, "sealed text")
			assert.Equal(t, "sealed text", pageNoteOf(ownerCtx(), t, svc, encPage).SetNote)
		})
	}
}

// A caller that is not the owner gets the same answer on a plain page
// and on an encrypted one, set or clear, and no key provider call: the
// refusal comes before anything is read or prepared.
func TestSetPageNote_NotOwnerSameOnPlainAndEncryptedPage(t *testing.T) {
	const plainPage = "https://example.com/not-owner-plain"
	const encPage = "https://example.com/not-owner-enc"
	drv := storageutil.NewTestDriver(t)
	kp := memKeys(t)
	ck := &countingKeys{Provider: kp}
	svc := noteSvc(drv, ck)
	storeHighlight(t, drv, nil, plainPage, "no-plain")
	storeHighlight(t, drv, kp, encPage, "no-enc")
	_, err := svc.SetPageNote(ownerCtx(), plainPage, "the owner's plain note", 0)
	require.NoError(t, err)
	_, err = svc.SetPageNote(ownerCtx(), encPage, "the owner's sealed note", 0)
	require.NoError(t, err)
	ck.calls.Store(0)

	for _, note := range []string{"not the owner's", ""} {
		_, plainErr := svc.SetPageNote(context.Background(), plainPage, note, 0)
		_, encErr := svc.SetPageNote(context.Background(), encPage, note, 0)
		var fe *OwnerOnlyFieldError
		require.ErrorAs(t, plainErr, &fe)
		require.ErrorAs(t, encErr, &fe)
		assert.Equal(t, plainErr.Error(), encErr.Error(), "note %q", note)
	}
	assert.Zero(t, ck.calls.Load(), "key provider calls for a caller that is not the owner")
	assert.Equal(t, "the owner's plain note", pageNoteOf(ownerCtx(), t, svc, plainPage).SetNote)
	assert.Equal(t, "the owner's sealed note", pageNoteOf(ownerCtx(), t, svc, encPage).SetNote)
}
