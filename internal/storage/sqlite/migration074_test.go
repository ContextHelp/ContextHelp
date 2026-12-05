package sqlite

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// collectionTables are the tables migration 074 adds and their columns in
// order.
var collectionTables = map[string]string{
	"collections":      "id profile_id kind name medium feed_id settings created_at updated_at",
	"collection_items": "collection_id object_id item_key home position added_at",
}

func tableColumns(t *testing.T, d *Driver, table string) []string {
	t.Helper()
	rows, err := d.db.Query(`SELECT name FROM pragma_table_info(?) ORDER BY cid`, table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		cols = append(cols, c)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return cols
}

// TestMigration074_Collections migrates a schema-73 database: the two tables
// appear with the designed columns, a replay is a no-op that keeps what they
// hold, and no table beyond the two is added.
func TestMigration074_Collections(t *testing.T) {
	ctx := context.Background()
	d := openAtVersion(t, filepath.Join(t.TempDir(), "v73.db"), 73)
	t.Cleanup(func() { d.Close(ctx) })
	before := scalarInt(t, d, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table'`)
	for table := range collectionTables {
		if n := scalarInt(t, d, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table); n != 0 {
			t.Fatalf("schema 73 already has %s: nothing for 074 to add", table)
		}
	}
	if err := d.migrateThrough(ctx, latestMigrationVersion()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if got := scalarInt(t, d, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table'`); got != before+len(collectionTables) {
		t.Errorf("tables: %d before, %d after; want exactly %d added", before, got, len(collectionTables))
	}
	for table, want := range collectionTables {
		if got := strings.Join(tableColumns(t, d, table), " "); got != want {
			t.Errorf("%s columns = %q, want %q", table, got, want)
		}
	}
	if _, err := d.db.ExecContext(ctx, `INSERT INTO collections (id, kind, created_at, updated_at) VALUES ('c1', 'feed', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if err := migrate074Collections(ctx, d); err != nil {
		t.Fatalf("re-run 074: %v", err)
	}
	if n := scalarInt(t, d, `SELECT COUNT(*) FROM collections`); n != 1 {
		t.Errorf("the replay changed collections: %d rows", n)
	}
	for _, idx := range []string{"idx_collections_feed", "idx_collections_profile_kind", "idx_collection_items_object"} {
		if n := scalarInt(t, d, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, idx); n != 1 {
			t.Errorf("index %s missing", idx)
		}
	}
}
