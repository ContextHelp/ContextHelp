package sqlite

import (
	"context"
	"path/filepath"
	"testing"
)

// TestMigration093_HoldsKeyedPerSource pins the upgrade of a version-92
// database: every stored hold keeps its source, the active-hold key
// becomes (object, source, hold id), so a second source may then hold
// the same object under the same hold id while one source still may
// not hold it twice, and running the migration again changes nothing.
func TestMigration093_HoldsKeyedPerSource(t *testing.T) {
	ctx := context.Background()
	d := openAtVersion(t, filepath.Join(t.TempDir(), "v92.db"), 92)
	t.Cleanup(func() { d.Close(ctx) })

	for _, stmt := range []string{
		`INSERT INTO object_holds (id, object_id, source_key, hold_id, source, reason, placed_by, placed_at, released_by, released_at, release_reason)
		 VALUES ('h-op', 'o-1', '', 'case-42', 'operator', 'review', 'operator', 1000, '', NULL, '')`,
		`INSERT INTO object_holds (id, object_id, source_key, hold_id, source, reason, placed_by, placed_at, released_by, released_at, release_reason)
		 VALUES ('h-auth', 'o-1', 'bos://core.documents/d1', 'lit-1', 'bos', 'litigation', 'bos', 2000, '', NULL, '')`,
		`INSERT INTO object_holds (id, object_id, source_key, hold_id, source, reason, placed_by, placed_at, released_by, released_at, release_reason)
		 VALUES ('h-old', 'o-1', '', 'case-42', 'bos', 'earlier', 'bos', 500, 'bos', 900, 'closed')`,
	} {
		if _, err := d.db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("seed v92 holds: %v", err)
		}
	}

	check := func(stage string) {
		t.Helper()
		for id, want := range map[string]string{"h-op": "operator", "h-auth": "bos", "h-old": "bos"} {
			var src string
			if err := d.db.QueryRowContext(ctx, `SELECT source FROM object_holds WHERE id = ?`, id).Scan(&src); err != nil {
				t.Fatalf("%s: read %s: %v", stage, id, err)
			}
			if src != want {
				t.Errorf("%s: %s source = %q, want %q", stage, id, src, want)
			}
		}
		for name, want := range map[string]int{"idx_object_holds_active_key": 1, "idx_object_holds_active_pair": 0} {
			var n int
			if err := d.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, name).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n != want {
				t.Errorf("%s: index %s count = %d, want %d", stage, name, n, want)
			}
		}
	}

	if err := d.migrateThrough(ctx, latestMigrationVersion()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	check("migrated")
	if err := d.migrateThrough(ctx, latestMigrationVersion()); err != nil {
		t.Fatalf("migrate again: %v", err)
	}
	if err := migrate093HoldsKeyedPerSource(ctx, d); err != nil {
		t.Fatalf("re-run 093: %v", err)
	}
	check("re-run")

	if _, err := d.db.ExecContext(ctx, `INSERT INTO object_holds (id, object_id, source_key, hold_id, source, reason, placed_by, placed_at)
		VALUES ('h-auth-42', 'o-1', '', 'case-42', 'bos', 'litigation', 'bos', 3000)`); err != nil {
		t.Errorf("the authority cannot hold o-1 under case-42 beside the operator: %v", err)
	}
	if _, err := d.db.ExecContext(ctx, `INSERT INTO object_holds (id, object_id, source_key, hold_id, source, reason, placed_by, placed_at)
		VALUES ('h-op-dup', 'o-1', '', 'case-42', 'operator', 'again', 'operator', 4000)`); err == nil {
		t.Error("one source holds o-1 twice under case-42: the per-source key is not unique")
	}
}
