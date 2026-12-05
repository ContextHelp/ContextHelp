package service_test

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/sqlite"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// A store backup carries both collections tables: a collection with its
// settings and its items come back from the archived database.
func TestBackupCarriesCollections(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "ctxt.db")
	drv, err := sqlite.New(dbPath, storageutil.NewTestBlobStore(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := drv.Init(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := drv.Objects().Create(ctx, &storage.KnowledgeObject{ID: "ep1", Type: "note", Status: "active", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	col := &storage.Collection{
		ID:       "col1",
		Kind:     storage.CollectionKindSelection,
		Name:     "picks",
		Settings: storage.CollectionSettings{Pipeline: "text.short", Language: "en-US"},
	}
	st := drv.Collections()
	if err := st.Create(ctx, col); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddItem(ctx, &storage.CollectionItem{CollectionID: "col1", ObjectID: "ep1", ItemKey: "rss:ep1", Home: true}); err != nil {
		t.Fatal(err)
	}
	if err := drv.Close(ctx); err != nil {
		t.Fatal(err)
	}

	res, err := service.Backup(ownerCtx(), service.BackupOpts{DBPath: dbPath, OutputDir: filepath.Join(dir, "out")})
	if err != nil {
		t.Fatalf("Backup: %v", err)
	}
	restored := extractBackupDB(t, res.Path, filepath.Join(dir, "restored.db"))
	db, err := sql.Open("sqlite3", restored)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for table, want := range map[string]int{"collections": 1, "collection_items": 1} {
		var n int
		if err := db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil || n != want {
			t.Errorf("backed-up %s: %d rows, %v; want %d", table, n, err, want)
		}
	}
	var settings, itemKey string
	var home int
	if err := db.QueryRow(`SELECT c.settings, i.item_key, i.home FROM collections c JOIN collection_items i ON i.collection_id = c.id`).Scan(&settings, &itemKey, &home); err != nil {
		t.Fatal(err)
	}
	if settings != `{"pipeline":"text.short","language":"en-US"}` || itemKey != "rss:ep1" || home != 1 {
		t.Errorf("backed-up values: settings=%s item_key=%s home=%d", settings, itemKey, home)
	}
}

// extractBackupDB writes the archive's ctxt-backup/ctxt.db to dst.
func extractBackupDB(t *testing.T, archive, dst string) string {
	t.Helper()
	f, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			t.Fatal("ctxt-backup/ctxt.db not in the archive")
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Name != "ctxt-backup/ctxt.db" {
			continue
		}
		out, err := os.Create(dst)
		if err != nil {
			t.Fatal(err)
		}
		_, copyErr := io.Copy(out, tr)
		closeErr := out.Close()
		if copyErr != nil {
			t.Fatal(copyErr)
		}
		if closeErr != nil {
			t.Fatal(closeErr)
		}
		return dst
	}
}
