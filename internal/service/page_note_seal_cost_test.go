package service

import (
	"context"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/sqlite"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// pageListObjects counts the object listings of a page (PageSource).
type pageListObjects struct {
	storage.ObjectStore
	lists *atomic.Int32
}

func (o pageListObjects) List(ctx context.Context, f storage.ObjectFilter) ([]*storage.KnowledgeObject, int, error) {
	if f.PageSource != "" {
		o.lists.Add(1)
	}
	return o.ObjectStore.List(ctx, f)
}

type pageListDriver struct {
	storage.StorageDriver
	lists *atomic.Int32
}

func (d pageListDriver) Objects() storage.ObjectStore {
	return pageListObjects{ObjectStore: d.StorageDriver.Objects(), lists: d.lists}
}

func (d pageListDriver) InstanceKeys() storage.InstanceKeyStore {
	return d.StorageDriver.(storage.InstanceKeysProvider).InstanceKeys()
}

type wrapCount struct {
	keys.Provider
	wraps *atomic.Int32
}

func (k wrapCount) Wrap(ctx context.Context, id string, m, aad []byte) ([]byte, string, error) {
	k.wraps.Add(1)
	return k.Provider.Wrap(ctx, id, m, aad)
}

// The seal step of an encrypted capture (SealPageNotesFor) reads the
// page's plain note first: a page with none is left with no listing of
// its captures and no key provider call; a page with one is sealed.
func TestSealPageNotesFor_PlainNoteFirst(t *testing.T) {
	base := storageutil.NewTestDriver(t)
	var lists, wraps atomic.Int32
	kp := memKeys(t)
	svc := noteSvc(pageListDriver{StorageDriver: base, lists: &lists}, wrapCount{Provider: kp, wraps: &wraps})
	const page = "https://example.com/seal-cost"
	for i := 0; i < 3; i++ {
		storeHighlight(t, base, nil, page, fmt.Sprintf("sc-%d", i))
	}
	_ = sealedKeyOf(t, svc, page)
	lists.Store(0)
	wraps.Store(0)
	enc := []storage.KnowledgeObject{{Source: page, Encrypted: true}}

	require.NoError(t, svc.SealPageNotesFor(ownerCtx(), enc))
	assert.Zero(t, lists.Load(), "no plain note: the page's captures are not listed")
	assert.Zero(t, wraps.Load(), "no plain note: no key provider call")

	require.NoError(t, base.PageNotes().Put(ownerCtx(), storage.PageNote{Key: page, Note: "plain", Version: 1, UpdatedAt: time.Now()}, ""))
	require.NoError(t, svc.SealPageNotesFor(ownerCtx(), enc))
	assert.Nil(t, noteRow(t, base, page), "a plain note is sealed")
	require.NotNil(t, noteRow(t, base, sealedKeyOf(t, svc, page)))
}

// BenchmarkSealPageNotesFor20k: the seal step of an encrypted capture
// on a page with 20 000 captures and no plain note, run twice per
// capture: one keyed read each, whatever the page holds.
func BenchmarkSealPageNotesFor20k(b *testing.B) {
	drv, err := sqlite.New(filepath.Join(b.TempDir(), "bench.db"), storageutil.NewTestBlobStore(b))
	if err != nil {
		b.Fatal(err)
	}
	if err := drv.Init(context.Background()); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = drv.Close(context.Background()) })
	kp, err := keys.NewMemory("k1")
	if err != nil {
		b.Fatal(err)
	}
	svc := noteSvc(drv, kp)
	const page = "https://example.com/seal-20k"
	at := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	for i := 0; i < 20000; i++ {
		id := fmt.Sprintf("c%06d", i)
		if err := drv.Objects().Create(ownerCtx(), &storage.KnowledgeObject{ID: id, Type: "note", RawContent: "x " + id,
			Source: page, ContentHash: "sha256:" + id, Status: storage.ObjectStatusActive,
			CreatedAt: at.Add(time.Duration(i) * time.Second), UpdatedAt: at}); err != nil {
			b.Fatal(err)
		}
	}
	enc := []storage.KnowledgeObject{{Source: page, Encrypted: true}}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := svc.SealPageNotesFor(ownerCtx(), enc); err != nil {
			b.Fatal(err)
		}
	}
}
