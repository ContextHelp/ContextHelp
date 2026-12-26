package federation

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// newTestDB opens an in-process SQLite DB at a temp path and runs migrations.
func newTestDB(t *testing.T) (storage.StorageDriver, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	drv, err := storageutil.NewDriver("sqlite", path, storageutil.NewTestBlobStore(t))
	if err != nil {
		t.Fatalf("newTestDB: %v", err)
	}
	if err := drv.Init(context.Background()); err != nil {
		t.Fatalf("newTestDB init: %v", err)
	}
	t.Cleanup(func() { drv.Close(context.Background()) })
	return drv, path
}

func makeObject(id, hash string) storage.KnowledgeObject {
	return storage.KnowledgeObject{
		ID:          id,
		Type:        "note",
		RawContent:  "content-" + id,
		ContentHash: hash,
		CreatedAt:   time.Now().UTC(),
		UpdatedAt:   time.Now().UTC(),
	}
}

func makeEdge(id, fromID, toID string) storage.Edge {
	return storage.Edge{
		ID:        id,
		FromType:  "object",
		FromID:    fromID,
		ToType:    "object",
		ToID:      toID,
		EdgeType:  "related",
		CreatedAt: time.Now().UTC(),
	}
}

func countObjects(t *testing.T, drv storage.StorageDriver) int {
	t.Helper()
	objs, _, err := drv.Objects().List(context.Background(), storage.ObjectFilter{})
	if err != nil {
		t.Fatalf("countObjects: %v", err)
	}
	return len(objs)
}

// TestLocalPusher_SingleObject pushes one object and verifies it appears at target.
func TestLocalPusher_SingleObject(t *testing.T) {
	_, targetPath := newTestDB(t)

	obj := makeObject("obj-1", "hash-1")
	pusher := NewLocalPusher("test-fed", targetPath, nil, storageutil.NewTestBlobStore(t))

	if err := pusher.Push(context.Background(), []storage.KnowledgeObject{obj}, nil, nil); err != nil {
		t.Fatalf("Push: %v", err)
	}

	targetDrv, _ := newTestDB(t) // open fresh handle to verify
	// Reopen via path directly to read back.
	targetDrv2, err := storageutil.NewDriver("sqlite", targetPath, storageutil.NewTestBlobStore(t))
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer targetDrv2.Close(context.Background())
	if err := targetDrv2.Init(context.Background()); err != nil {
		t.Fatalf("reopen init: %v", err)
	}
	_ = targetDrv

	got, err := targetDrv2.Objects().Get(context.Background(), "obj-1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.ContentHash != "hash-1" {
		t.Errorf("content_hash: got %q, want %q", got.ContentHash, "hash-1")
	}
}

// TestLocalPusher_Idempotent pushes the same object twice; target must have exactly one copy.
func TestLocalPusher_Idempotent(t *testing.T) {
	_, targetPath := newTestDB(t)

	obj := makeObject("obj-2", "hash-2")
	pusher := NewLocalPusher("test-fed", targetPath, nil, storageutil.NewTestBlobStore(t))

	for i := 0; i < 2; i++ {
		if err := pusher.Push(context.Background(), []storage.KnowledgeObject{obj}, nil, nil); err != nil {
			t.Fatalf("Push[%d]: %v", i, err)
		}
	}

	targetDrv, err := storageutil.NewDriver("sqlite", targetPath, storageutil.NewTestBlobStore(t))
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer targetDrv.Close(context.Background())
	if err := targetDrv.Init(context.Background()); err != nil {
		t.Fatalf("init: %v", err)
	}

	n := countObjects(t, targetDrv)
	if n != 1 {
		t.Errorf("want 1 object after duplicate push, got %d", n)
	}
}

// TestLocalPusher_MultipleObjects pushes several objects; all must appear at target.
func TestLocalPusher_MultipleObjects(t *testing.T) {
	_, targetPath := newTestDB(t)

	objects := []storage.KnowledgeObject{
		makeObject("obj-a", "hash-a"),
		makeObject("obj-b", "hash-b"),
		makeObject("obj-c", "hash-c"),
	}
	pusher := NewLocalPusher("test-fed", targetPath, nil, storageutil.NewTestBlobStore(t))

	if err := pusher.Push(context.Background(), objects, nil, nil); err != nil {
		t.Fatalf("Push: %v", err)
	}

	targetDrv, err := storageutil.NewDriver("sqlite", targetPath, storageutil.NewTestBlobStore(t))
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer targetDrv.Close(context.Background())
	if err := targetDrv.Init(context.Background()); err != nil {
		t.Fatalf("init: %v", err)
	}

	n := countObjects(t, targetDrv)
	if n != 3 {
		t.Errorf("want 3 objects, got %d", n)
	}
}

// TestLocalPusher_AdvancesWatermarkAfterCommit verifies AC #3 of US-0319:
// after a successful Push, the federation_watermarks row at the target DB
// holds the change position of the batch's last object. Drives the same
// code path the async worker invokes (federation.LocalPusher.Push).
func TestLocalPusher_AdvancesWatermarkAfterCommit(t *testing.T) {
	_, targetPath := newTestDB(t)

	objects := []storage.KnowledgeObject{
		makeObject("wm-1", "wm-hash-1"),
		makeObject("wm-2", "wm-hash-2"),
		makeObject("wm-3", "wm-hash-3"),
	}
	for i := range objects {
		objects[i].ChangeSeq = int64(10 + i)
	}
	pusher := NewLocalPusher("wm-fed", targetPath, nil, storageutil.NewTestBlobStore(t))

	if err := pusher.Push(context.Background(), objects, nil, nil); err != nil {
		t.Fatalf("Push: %v", err)
	}

	// Reopen to read watermark + verify objects landed.
	drv, err := storageutil.NewDriver("sqlite", targetPath, storageutil.NewTestBlobStore(t))
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer drv.Close(context.Background())
	if err := drv.Init(context.Background()); err != nil {
		t.Fatalf("init: %v", err)
	}

	if n := countObjects(t, drv); n != 3 {
		t.Errorf("source objects: want 3 at target, got %d", n)
	}

	got, err := drv.Watermarks().GetWatermark(context.Background(), "wm-fed")
	if err != nil {
		t.Fatalf("GetWatermark: %v", err)
	}
	if got != 12 {
		t.Errorf("watermark = %d, want the last object's ChangeSeq 12", got)
	}
	viaPusher, err := pusher.Watermark(context.Background())
	if err != nil || viaPusher != 12 {
		t.Errorf("pusher.Watermark = %d, %v; want 12", viaPusher, err)
	}
}

// TestLocalPusher_NoObjectsLeavesWatermarkUntouched verifies AC #7 of US-0319:
// "Zero objects since last watermark → tick is a no-op (no DB writes,
// no error)." The watermark MUST NOT advance when there is nothing to push.
func TestLocalPusher_NoObjectsLeavesWatermarkUntouched(t *testing.T) {
	_, targetPath := newTestDB(t)

	pusher := NewLocalPusher("noop-fed", targetPath, nil, storageutil.NewTestBlobStore(t))
	if err := pusher.Push(context.Background(), nil, nil, nil); err != nil {
		t.Fatalf("Push on empty: %v", err)
	}

	got, err := pusher.Watermark(context.Background())
	if err != nil {
		t.Fatalf("Watermark: %v", err)
	}
	if got != 0 {
		t.Errorf("no-op tick advanced watermark: got %d, want 0", got)
	}
}

// A target database that does not exist yet has acknowledged nothing;
// reading its watermark does not create it.
func TestLocalPusher_WatermarkOfMissingTargetIsZero(t *testing.T) {
	target := filepath.Join(t.TempDir(), "absent.db")
	got, err := NewLocalPusher("absent-fed", target, nil, nil).Watermark(context.Background())
	if err != nil || got != 0 {
		t.Fatalf("Watermark = %d, %v; want 0, nil", got, err)
	}
	if _, err := os.Stat(target); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("reading the watermark created the target: %v", err)
	}
}

// TestLocalPusher_PushesMentions verifies AC #6 of US-0319: mention edges
// AND the entity rows they reference both land at target. Per ADR-049, the
// edges table is the source of truth for mentions (edge_type='mentions',
// to_type='entity'). Without their target entity rows, mention edges at
// the receiver dangle; the pusher ships them alongside.
func TestLocalPusher_PushesMentions(t *testing.T) {
	_, targetPath := newTestDB(t)

	now := time.Now().UTC()
	obj := storage.KnowledgeObject{
		ID:          "obj-mention-1",
		Type:        "bookmark",
		RawContent:  "alice and bob",
		ContentHash: "hash-mention-1",
		Metadata:    map[string]any{"people": []string{"alice", "bob"}},
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	mentionAlice := storage.Edge{
		ID: "edge-m-alice", FromType: "object", FromID: obj.ID,
		ToType: "entity", ToID: "alice", EdgeType: "mentions",
		Weight: 1.0, CreatedAt: now,
	}
	mentionBob := storage.Edge{
		ID: "edge-m-bob", FromType: "object", FromID: obj.ID,
		ToType: "entity", ToID: "bob", EdgeType: "mentions",
		Weight: 1.0, CreatedAt: now,
	}
	entAlice := storage.Entity{
		Slug: "alice", Title: "Alice", Namespace: "person",
		CreatedAt: now, UpdatedAt: now,
	}
	entBob := storage.Entity{
		Slug: "bob", Title: "Bob", Namespace: "person",
		CreatedAt: now, UpdatedAt: now,
	}

	// An erasure at the target sweeps alice's row just before her edge lands.
	sweepAtTarget(t, targetPath, "alice")

	pusher := NewLocalPusher("test-fed", targetPath, nil, storageutil.NewTestBlobStore(t))
	if err := pusher.Push(context.Background(),
		[]storage.KnowledgeObject{obj},
		[]storage.Edge{mentionAlice, mentionBob},
		[]storage.Entity{entAlice, entBob},
	); err != nil {
		t.Fatalf("Push: %v", err)
	}

	drv, err := storageutil.NewDriver("sqlite", targetPath, storageutil.NewTestBlobStore(t))
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer drv.Close(context.Background())
	if err := drv.Init(context.Background()); err != nil {
		t.Fatalf("init: %v", err)
	}

	// (1) object lands with metadata.people round-tripped.
	got, err := drv.Objects().Get(context.Background(), obj.ID)
	if err != nil {
		t.Fatalf("Get object: %v", err)
	}
	people, ok := got.Metadata["people"].([]any)
	if !ok || len(people) != 2 {
		t.Errorf("metadata.people: got %v (%T), want 2 entries",
			got.Metadata["people"], got.Metadata["people"])
	}

	// (2) mention edges land with edge_type='mentions' to entity.
	edges, err := drv.Edges().ListFrom(context.Background(), "object", obj.ID)
	if err != nil {
		t.Fatalf("ListFrom: %v", err)
	}
	mentionEdges := 0
	for _, e := range edges {
		if e.EdgeType == "mentions" && e.ToType == "entity" {
			mentionEdges++
		}
	}
	if mentionEdges != 2 {
		t.Errorf("want 2 mention edges at target, got %d", mentionEdges)
	}

	// (3) entity rows land — mention edges have valid targets.
	for _, slug := range []string{"alice", "bob"} {
		ent, err := drv.Entities().Get(context.Background(), slug)
		if err != nil {
			t.Fatalf("Entities().Get(%q): %v", slug, err)
		}
		if ent == nil {
			t.Errorf("entity %q missing at target — mention edge dangles", slug)
		}
	}
}

// TestLocalPusher_StoresNoNameOfAnErasedSource: the target refuses the
// object of a source erased there, and keeps no name only it holds.
func TestLocalPusher_StoresNoNameOfAnErasedSource(t *testing.T) {
	ctx := context.Background()
	_, target := newTestDB(t)
	open := func() storage.StorageDriver {
		drv, err := storageutil.NewDriver("sqlite", target, storageutil.NewTestBlobStore(t))
		if err != nil {
			t.Fatalf("open target: %v", err)
		}
		if err := drv.Init(ctx); err != nil {
			t.Fatalf("init target: %v", err)
		}
		return drv
	}
	drv := open()
	if err := drv.Tombstones().Put(ctx, &storage.ErasureTombstone{SourceKey: "src-erased", Source: "test"}); err != nil {
		t.Fatal(err)
	}
	if err := drv.Close(ctx); err != nil {
		t.Fatal(err)
	}
	obj := makeObject("obj-erased", "hash-erased")
	obj.SourceKey = "src-erased"
	edge := storage.Edge{ID: "edge-erased", FromType: "object", FromID: obj.ID, ToType: "entity", ToID: "jane", EdgeType: "mentions", CreatedAt: obj.CreatedAt}
	err := NewLocalPusher("test-fed", target, nil, storageutil.NewTestBlobStore(t)).Push(ctx,
		[]storage.KnowledgeObject{obj}, []storage.Edge{edge}, []storage.Entity{{Slug: "jane", Title: "Jane", Namespace: "person"}})
	if !errors.Is(err, storage.ErrSourceErased) {
		t.Fatalf("Push = %v, want ErrSourceErased", err)
	}
	drv = open()
	defer drv.Close(ctx)
	if _, err := drv.Entities().Get(ctx, "jane"); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("Get(jane) = %v, want ErrNotFound", err)
	}
}

// sweepAtTarget makes the target database delete the entity slug as the
// first edge naming it is stored.
func sweepAtTarget(t *testing.T, path, slug string) {
	t.Helper()
	ctx := context.Background()
	drv, err := storageutil.NewDriver("sqlite", path, storageutil.NewTestBlobStore(t))
	if err != nil {
		t.Fatalf("open target: %v", err)
	}
	defer drv.Close(ctx)
	if err := drv.Init(ctx); err != nil {
		t.Fatalf("init target: %v", err)
	}
	db := drv.(interface{ DB() *sql.DB }).DB()
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER sweep_at_target AFTER INSERT ON edges WHEN NEW.to_id = '`+slug+`'
		BEGIN DELETE FROM entities WHERE slug = NEW.to_id; END`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}
}

// TestLocalPusher_EdgesTravelWithObjects verifies edges are inserted alongside their objects.
func TestLocalPusher_EdgesTravelWithObjects(t *testing.T) {
	_, targetPath := newTestDB(t)

	obj1 := makeObject("obj-x", "hash-x")
	obj2 := makeObject("obj-y", "hash-y")
	edge := makeEdge("edge-xy", "obj-x", "obj-y")

	pusher := NewLocalPusher("test-fed", targetPath, nil, storageutil.NewTestBlobStore(t))

	if err := pusher.Push(
		context.Background(),
		[]storage.KnowledgeObject{obj1, obj2},
		[]storage.Edge{edge},
		nil,
	); err != nil {
		t.Fatalf("Push: %v", err)
	}

	targetDrv, err := storageutil.NewDriver("sqlite", targetPath, storageutil.NewTestBlobStore(t))
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer targetDrv.Close(context.Background())
	if err := targetDrv.Init(context.Background()); err != nil {
		t.Fatalf("init: %v", err)
	}

	edges, err := targetDrv.Edges().ListFrom(context.Background(), "object", "obj-x")
	if err != nil {
		t.Fatalf("ListFrom: %v", err)
	}
	if len(edges) != 1 {
		t.Errorf("want 1 edge, got %d", len(edges))
	}
	if edges[0].ID != "edge-xy" {
		t.Errorf("edge ID: got %q, want %q", edges[0].ID, "edge-xy")
	}
}

// TestFederation_EntityPageDupeDoesNotAbortBatch verifies that when one
// object in the batch hits a UNIQUE-id collision at the target (e.g. an
// entity_page that auto-generates with the same id on two consecutive ticks
// and has an empty ContentHash so the dedup-by-hash check at line 83 misses),
// the LocalPusher logs + continues with the rest of the batch. Before the
// fix, the first failing Create() bubbled out and aborted the loop, so any
// objects later in the slice — and the watermark — were left behind.
func TestFederation_EntityPageDupeDoesNotAbortBatch(t *testing.T) {
	_, targetPath := newTestDB(t)

	now := time.Now().UTC()

	// Pre-seed the target with an entity_page id that is about to collide
	// in the next batch. Empty ContentHash matches the real entity_page
	// row produced by service.PageUpsert (no content hashing on those).
	preexisting := storage.KnowledgeObject{
		ID:          "ep-dup-1",
		Type:        "entity_page",
		RawContent:  "preexisting page",
		ContentHash: "", // entity_page rows have no content hash
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	{
		drv, err := storageutil.NewDriver("sqlite", targetPath, storageutil.NewTestBlobStore(t))
		if err != nil {
			t.Fatalf("seed open: %v", err)
		}
		if err := drv.Init(context.Background()); err != nil {
			t.Fatalf("seed init: %v", err)
		}
		if err := drv.Objects().Create(context.Background(), &preexisting); err != nil {
			t.Fatalf("seed create: %v", err)
		}
		drv.Close(context.Background())
	}

	// Source batch: the same entity_page id (would collide), plus two
	// fresh capture objects that must still land + drive the watermark.
	colliding := storage.KnowledgeObject{
		ID:          "ep-dup-1",
		Type:        "entity_page",
		RawContent:  "regenerated entity_page body",
		ContentHash: "",
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	objects := []storage.KnowledgeObject{
		colliding,
		makeObject("capture-A", "hash-cap-A"),
		makeObject("capture-B", "hash-cap-B"),
	}
	for i := range objects {
		objects[i].ChangeSeq = int64(i + 1)
	}

	pusher := NewLocalPusher("dupe-fed", targetPath, nil, storageutil.NewTestBlobStore(t))

	if err := pusher.Push(context.Background(), objects, nil, nil); err != nil {
		t.Fatalf("Push: %v", err)
	}

	drv, err := storageutil.NewDriver("sqlite", targetPath, storageutil.NewTestBlobStore(t))
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer drv.Close(context.Background())
	if err := drv.Init(context.Background()); err != nil {
		t.Fatalf("init: %v", err)
	}

	for _, id := range []string{"capture-A", "capture-B"} {
		got, err := drv.Objects().Get(context.Background(), id)
		if err != nil || got == nil {
			t.Errorf("object %q missing at target: %v (got=%v) — batch aborted on dupe id",
				id, err, got)
		}
	}

	// Watermark MUST advance: the batch as a whole was a success, even
	// though one row was a no-op skip.
	wm, err := drv.Watermarks().GetWatermark(context.Background(), "dupe-fed")
	if err != nil {
		t.Fatalf("GetWatermark: %v", err)
	}
	if wm != 3 {
		t.Errorf("watermark not advanced after dupe-skip batch: got %d, want 3", wm)
	}
}

// TestLocalPusher_FileURLPrefixStripped verifies that when a federation
// target URL is configured as `file:///abs/path/to/db.sqlite`, the LocalPusher
// strips the `file://` prefix before opening the SQLite driver. Without the
// strip, the SQLite driver receives a literal `file:///…` path and fails with
// "no such file or directory" because it does not unwrap the URI scheme.
func TestLocalPusher_FileURLPrefixStripped(t *testing.T) {
	dir := t.TempDir()
	absPath := filepath.Join(dir, "fileurl.sqlite")
	target := "file://" + absPath

	obj := makeObject("obj-fileurl", "hash-fileurl")
	pusher := NewLocalPusher("file-url-fed", target, nil, storageutil.NewTestBlobStore(t))

	if err := pusher.Push(context.Background(), []storage.KnowledgeObject{obj}, nil, nil); err != nil {
		t.Fatalf("Push with file:// URL: %v", err)
	}

	// Reopen using bare absolute path to verify object landed.
	drv, err := storageutil.NewDriver("sqlite", absPath, storageutil.NewTestBlobStore(t))
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer drv.Close(context.Background())
	if err := drv.Init(context.Background()); err != nil {
		t.Fatalf("init: %v", err)
	}

	got, err := drv.Objects().Get(context.Background(), "obj-fileurl")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got == nil || got.ContentHash != "hash-fileurl" {
		t.Errorf("object did not round-trip via file:// URL target")
	}
}
