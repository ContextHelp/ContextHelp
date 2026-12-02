package sqlite

import (
	"context"
	"path/filepath"
	"testing"
)

// TestMigration073_DropContentTestDetectors deletes the detectors of the
// retired content_test kind and keeps the others; a replay changes nothing.
func TestMigration073_DropContentTestDetectors(t *testing.T) {
	ctx := context.Background()
	d := openAtVersion(t, filepath.Join(t.TempDir(), "v72.db"), 72)
	t.Cleanup(func() { d.Close(ctx) })

	for id, kind := range map[string]string{"a": "content_test", "b": "extension", "c": "url_pattern", "d": "content_test"} {
		if _, err := d.db.Exec(`INSERT INTO detectors (id, kind, name, pipeline_name, pattern, priority, enabled, created_at, updated_at)
			VALUES (?, ?, 'n', 'text.short', 'p', 100, 1, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, id, kind); err != nil {
			t.Fatal(err)
		}
	}
	count := func() map[string]int {
		rows, err := d.db.Query(`SELECT kind, COUNT(*) FROM detectors GROUP BY kind`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]int{}
		for rows.Next() {
			var k string
			var n int
			if err := rows.Scan(&k, &n); err != nil {
				t.Fatal(err)
			}
			out[k] = n
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if err := d.migrateThrough(ctx, latestMigrationVersion()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if got := count(); got["content_test"] != 0 || got["extension"] != 1 || got["url_pattern"] != 1 {
		t.Fatalf("after migrate: %v", got)
	}
	if err := d.migrateThrough(ctx, latestMigrationVersion()); err != nil {
		t.Fatalf("replay: %v", err)
	}
	if got := count(); got["extension"] != 1 || got["url_pattern"] != 1 {
		t.Fatalf("after replay: %v", got)
	}
}
