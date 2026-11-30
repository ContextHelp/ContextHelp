package storagetest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// UpdateUnchangedConformance pins ObjectStore.UpdateUnchanged: the write
// lands while the row's change_seq is the one the caller read; once
// another write moved it, the call is storage.ErrObjectChanged and the
// row keeps the other write; a missing object is storage.ErrNotFound.
func UpdateUnchangedConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	objs := drv.Objects()
	at := fixtureTime()
	if err := objs.Create(ctx, &storage.KnowledgeObject{
		ID: "uu-1", Type: "note", RawContent: "v1", Status: "active", CreatedAt: at, UpdatedAt: at,
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	load := func(t *testing.T) *storage.KnowledgeObject {
		t.Helper()
		o, err := objs.Get(ctx, "uu-1")
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		return o
	}

	t.Run("unchanged row takes the write", func(t *testing.T) {
		o := load(t)
		o.RawContent = "v2"
		o.UpdatedAt = at.Add(time.Minute)
		if err := objs.UpdateUnchanged(ctx, o, o.ChangeSeq); err != nil {
			t.Fatalf("UpdateUnchanged: %v", err)
		}
		if got := load(t); got.RawContent != "v2" || got.ChangeSeq == o.ChangeSeq {
			t.Errorf("after write: raw %q seq %d (read at %d)", got.RawContent, got.ChangeSeq, o.ChangeSeq)
		}
	})

	t.Run("a write in between refuses it", func(t *testing.T) {
		stale := load(t)
		other := load(t)
		other.RawContent = "from the other writer"
		if err := objs.Update(ctx, other); err != nil {
			t.Fatalf("Update: %v", err)
		}
		// Within the same second as the other write: updated_at alone
		// could not tell them apart.
		stale.RawContent = "stale write"
		if err := objs.UpdateUnchanged(ctx, stale, stale.ChangeSeq); !errors.Is(err, storage.ErrObjectChanged) {
			t.Fatalf("UpdateUnchanged over a newer row = %v, want ErrObjectChanged", err)
		}
		if got := load(t); got.RawContent != "from the other writer" {
			t.Errorf("row = %q, the refused write landed", got.RawContent)
		}
	})

	t.Run("missing object", func(t *testing.T) {
		gone := &storage.KnowledgeObject{ID: "uu-missing", Type: "note", Status: "active", CreatedAt: at, UpdatedAt: at}
		if err := objs.UpdateUnchanged(ctx, gone, 1); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("UpdateUnchanged(missing) = %v, want ErrNotFound", err)
		}
	})
}
