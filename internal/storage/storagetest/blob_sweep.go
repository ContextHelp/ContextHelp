package storagetest

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
)

// BlobSweepConformance pins the orphan-blob sweep: blob.Sweep lists the
// blob store and deletes each blob no object refers to that is older
// than the grace period. A younger one may belong to an ingest that has
// put its blob and not yet written its row, so it is kept; so is one of
// unknown age. A dry run deletes nothing and reports the same blobs.
func BlobSweepConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)
	const grace = time.Hour
	ages := map[string]time.Time{
		bk("swpreferenced"): now.Add(-48 * time.Hour),
		bk("swpmetaref"):    now.Add(-48 * time.Hour),
		bk("swporphan"):     now.Add(-2 * time.Hour),
		bk("swpyoung"):      now.Add(-time.Minute),
		bk("swpunknown"):    {},
	}
	seedSweep(t, drv, ages)
	aged := agedDriver{StorageDriver: drv, ages: ages}
	exists := func(t *testing.T, key string) bool {
		t.Helper()
		return blobExists(t, drv, key)
	}
	check := func(t *testing.T, res blob.SweepResult) {
		t.Helper()
		checkSweep(t, res, len(ages))
	}

	t.Run("dry run", func(t *testing.T) {
		res, err := blob.Sweep(ctx, aged, blob.SweepOptions{Grace: grace, Now: now, DryRun: true})
		if err != nil {
			t.Fatalf("Sweep: %v", err)
		}
		check(t, res)
		for key := range ages {
			if !exists(t, key) {
				t.Errorf("dry run deleted %s", key)
			}
		}
	})
	t.Run("sweep", func(t *testing.T) {
		res, err := blob.Sweep(ctx, aged, blob.SweepOptions{Grace: grace, Now: now})
		if err != nil {
			t.Fatalf("Sweep: %v", err)
		}
		check(t, res)
		for key := range ages {
			if want := key != bk("swporphan"); exists(t, key) != want {
				t.Errorf("after sweep, %s exists = %v, want %v", key, !want, want)
			}
		}
	})
	t.Run("delete failure", func(t *testing.T) {
		if err := drv.Blobs().Put(ctx, bk("swporphan"), strings.NewReader("again"), storage.BlobMeta{}); err != nil {
			t.Fatalf("put: %v", err)
		}
		res, err := blob.Sweep(ctx, failingDeleteDriver{StorageDriver: aged}, blob.SweepOptions{Grace: grace, Now: now})
		if err != nil {
			t.Fatalf("Sweep: %v", err)
		}
		if len(res.Deleted) != 0 || len(res.Failed) != 1 || res.Failed[0].Key != bk("swporphan") {
			t.Errorf("Deleted = %v, Failed = %v, want swporphan failed", res.Deleted, res.Failed)
		}
	})

	// An ingest of an old orphan's content landing after the sweep has
	// listed it (old) and counted its references (none), before the
	// sweep deletes it: the sweep puts it back once it finds the
	// ingest's row, or the ingest does once it finds its blob gone.
	for _, tc := range []struct {
		name, key string
		rowFirst  bool // the ingest's row and check land before the delete
	}{
		{name: "ingest row lands before the blob delete", key: bk("swpracerow"), rowFirst: true},
		{name: "ingest row lands after the blob delete", key: bk("swpracelate")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sweepIngestRace(t, drv, now, grace, tc.key, tc.rowFirst)
		})
	}
}

// sweepIngestRace runs one sweep with an ingest of key's content landing
// after the sweep has counted the blob's references and before it deletes
// the blob. rowFirst lands the ingest's row and check inside that window;
// otherwise they follow the sweep. Either way the blob must survive.
func sweepIngestRace(t *testing.T, drv storage.StorageDriver, now time.Time, grace time.Duration, key string, rowFirst bool) {
	ctx := context.Background()
	const content = "content the ingest holds"
	if err := drv.Blobs().Put(ctx, key, strings.NewReader(content), storage.BlobMeta{}); err != nil {
		t.Fatalf("put: %v", err)
	}
	row := ingested("swp-"+key, key, content)
	fired := false
	hooked := countHookDriver{StorageDriver: NewAgedBlobs(drv, now.Add(-48*time.Hour)), after: func(counted string) {
		if counted != key || fired {
			return
		}
		fired = true
		if err := drv.Blobs().Put(ctx, key, strings.NewReader(content), storage.BlobMeta{}); err != nil {
			t.Fatalf("ingest put: %v", err)
		}
		if rowFirst {
			ingestRow(t, drv, row)
		}
	}}
	res, err := blob.Sweep(ctx, hooked, blob.SweepOptions{Grace: grace, Now: now})
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if !fired {
		t.Fatal("the sweep never counted the blob's references")
	}
	if !rowFirst {
		ingestRow(t, drv, row)
	}
	if !blobExists(t, drv, key) {
		t.Fatalf("an ingest racing the sweep lost its blob: %s names a deleted key", row.ID)
	}
	if got := blobContent(t, drv.Blobs(), key); got != content {
		t.Errorf("blob content = %q, want %q", got, content)
	}
	if rowFirst && slices.Contains(res.Deleted, key) {
		t.Errorf("Deleted = %v lists %s, which the sweep put back", res.Deleted, key)
	}
}

// agedDriver is drv with a blob store that lists each blob with the
// age in ages instead of its real modification time.
type agedDriver struct {
	storage.StorageDriver
	ages map[string]time.Time
}

func (d agedDriver) Blobs() storage.BlobStore {
	return agedStore{BlobStore: d.StorageDriver.Blobs(), ages: d.ages}
}

type agedStore struct {
	storage.BlobStore
	ages map[string]time.Time
}

func (s agedStore) List(ctx context.Context, prefix string) ([]storage.BlobInfo, error) {
	items, err := s.BlobStore.List(ctx, prefix)
	for i := range items {
		items[i].UpdatedAt = s.ages[items[i].Key]
	}
	return items, err
}

// seedSweep puts a blob per key of ages and the objects referring to
// swpreferenced (by raw ref) and swpmetaref (by metadata.blob_key).
func seedSweep(t *testing.T, drv storage.StorageDriver, ages map[string]time.Time) {
	t.Helper()
	ctx := context.Background()
	for key := range ages {
		if err := drv.Blobs().Put(ctx, key, strings.NewReader("content of "+key), storage.BlobMeta{}); err != nil {
			t.Fatalf("put blob %s: %v", key, err)
		}
	}
	for _, obj := range []*storage.KnowledgeObject{
		{ID: "swp-raw", RawContent: "blob://" + bk("swpreferenced"), TextContent: "prefix"},
		{ID: "swp-meta", RawContent: "inline", Metadata: map[string]any{"blob_key": bk("swpmetaref")}},
	} {
		obj.Type = "note"
		obj.CreatedAt, obj.UpdatedAt = fixtureTime(), fixtureTime()
		if err := drv.Objects().Create(ctx, serverStored(obj)); err != nil {
			t.Fatalf("Create %s: %v", obj.ID, err)
		}
	}
}

// checkSweep checks a sweep of the seedSweep store: only swporphan is
// deleted, swpyoung and swpunknown are kept as young.
func checkSweep(t *testing.T, res blob.SweepResult, scanned int) {
	t.Helper()
	if res.Scanned != scanned {
		t.Errorf("Scanned = %d, want %d", res.Scanned, scanned)
	}
	if !slices.Equal(res.Deleted, []string{bk("swporphan")}) {
		t.Errorf("Deleted = %v, want [swporphan]", res.Deleted)
	}
	if res.Young != 2 {
		t.Errorf("Young = %d, want 2 (swpyoung, swpunknown)", res.Young)
	}
	if len(res.Failed) != 0 {
		t.Errorf("Failed = %v", res.Failed)
	}
}

func blobExists(t *testing.T, drv storage.StorageDriver, key string) bool {
	t.Helper()
	ok, err := drv.Blobs().Exists(context.Background(), key)
	if err != nil {
		t.Fatalf("exists %s: %v", key, err)
	}
	return ok
}
