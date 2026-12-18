package federation

import (
	"context"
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
