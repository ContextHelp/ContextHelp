package federation

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// An encrypted object's content hash is keyed under its own instance's
// hash key, meaningless on the target: the push matches it by id only
// and stores it with no content hash. A target object holding the same
// hash does not stop it; a second push of it is a no-op.
func TestLocalPusher_EncryptedObjectMatchedByIDOnly(t *testing.T) {
	ctx := context.Background()
	target, targetPath := newTestDB(t)
	open := makeObject("open-1", "same-hash")
	if err := target.Objects().Create(ctx, &open); err != nil {
		t.Fatal(err)
	}
	sealed := makeObject("sealed-1", "same-hash")
	sealed.Encrypted = true
	pusher := NewLocalPusher("test-fed", targetPath, nil, storageutil.NewTestBlobStore(t))
	for i := range 2 {
		if err := pusher.Push(ctx, []storage.KnowledgeObject{sealed}, nil, nil); err != nil {
			t.Fatalf("Push[%d]: %v", i, err)
		}
	}
	got, err := target.Objects().Get(ctx, "sealed-1")
	if err != nil || got == nil {
		t.Fatalf("encrypted object not pushed: %v, %v", got, err)
	}
	if got.ContentHash != "" {
		t.Errorf("pushed encrypted object stored the source's content hash %q", got.ContentHash)
	}
	if n := countObjects(t, target); n != 2 {
		t.Errorf("target objects = %d, want 2", n)
	}
}

// A peer that holds an encrypted object under the plain hash of its
// plaintext (pushed before hashes of sealed content were keyed) drops it
// when the source blanks its own and the blanked row is pushed again:
// the source's sync re-sends it, the target blanks the hash it holds.
// A plaintext object with the same id is never touched.
func TestSync_EncryptedRePushDropsThePeersPlainHash(t *testing.T) {
	ctx := context.Background()
	src, _ := newTestDB(t)
	target, targetPath := newTestDB(t)
	sealed := makeObject("sealed-1", "plain-hash")
	sealed.Encrypted = true
	for _, d := range []storage.StorageDriver{src, target} {
		o := sealed
		if err := d.Objects().Create(ctx, &o); err != nil {
			t.Fatal(err)
		}
	}
	p := NewLocalPusher("sealed-repush", targetPath, nil, src.Blobs())
	mustSync(t, src, p, 0)

	row, err := src.Objects().Get(ctx, "sealed-1")
	if err != nil {
		t.Fatal(err)
	}
	row.ContentHash = "" // what the source's migration writes
	if err := src.Objects().Update(ctx, row); err != nil {
		t.Fatal(err)
	}
	if n := mustSync(t, src, p, 0); n != 1 {
		t.Fatalf("sync after the blank pushed %d objects, want 1", n)
	}
	got, err := openPath(t, targetPath).Objects().Get(ctx, "sealed-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.ContentHash != "" {
		t.Errorf("target kept the plain hash %q of the encrypted object", got.ContentHash)
	}
	if !got.Encrypted {
		t.Error("target object lost its encrypted flag")
	}
}

// An encrypted object pushed under an id the target holds as plaintext
// leaves the target's row and its hash alone.
func TestLocalPusher_EncryptedIDMatchLeavesPlaintextAlone(t *testing.T) {
	ctx := context.Background()
	target, targetPath := newTestDB(t)
	open := makeObject("same-id", "open-hash")
	if err := target.Objects().Create(ctx, &open); err != nil {
		t.Fatal(err)
	}
	sealed := makeObject("same-id", "")
	sealed.Encrypted = true
	if err := NewLocalPusher("sealed-open", targetPath, nil, storageutil.NewTestBlobStore(t)).Push(ctx, []storage.KnowledgeObject{sealed}, nil, nil); err != nil {
		t.Fatal(err)
	}
	got, err := target.Objects().Get(ctx, "same-id")
	if err != nil {
		t.Fatal(err)
	}
	if got.ContentHash != "open-hash" || got.Encrypted {
		t.Errorf("plaintext row changed: hash %q encrypted %v", got.ContentHash, got.Encrypted)
	}
}

// lookupFails is a target store whose id lookups fail, as a transient
// read error does; it counts the creates it is asked for.
type lookupFails struct {
	storage.ObjectStore
	creates int
}

func (l *lookupFails) Get(context.Context, string) (*storage.KnowledgeObject, error) {
	return nil, errors.New("disk I/O error")
}

func (l *lookupFails) Create(ctx context.Context, obj *storage.KnowledgeObject) error {
	l.creates++
	return l.ObjectStore.Create(ctx, obj)
}

// An encrypted object whose id lookup on the target fails is not pushed
// blind: the push fails with the lookup's error, so the batch is tried
// again, rather than skipping a held row whose plain hash it must drop.
func TestLocalPusher_EncryptedLookupFailureFailsThePush(t *testing.T) {
	ctx := context.Background()
	target, targetPath := newTestDB(t)
	sealed := makeObject("sealed-1", "")
	sealed.Encrypted = true
	objs := &lookupFails{ObjectStore: target.Objects()}
	p := NewLocalPusher("sealed-lookup", targetPath, nil, storageutil.NewTestBlobStore(t))

	written, err := p.pushObject(ctx, objs, target.Blobs(), &sealed)
	if err == nil || !strings.Contains(err.Error(), "disk I/O error") {
		t.Fatalf("push err = %v, want the lookup's error", err)
	}
	if written || objs.creates != 0 {
		t.Errorf("pushed past a failed lookup: written %v, creates %d", written, objs.creates)
	}
}
