package sqlite

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// TestMigration075_SourceIndex migrates a schema-74 database: the
// objects(source) index appears, and a replay is a no-op.
func TestMigration075_SourceIndex(t *testing.T) {
	ctx := context.Background()
	d := openAtVersion(t, filepath.Join(t.TempDir(), "v74.db"), 74)
	t.Cleanup(func() { d.Close(ctx) })
	if hasObjectIndex(t, d, "idx_objects_source") {
		t.Fatal("schema 74 already has idx_objects_source")
	}
	if err := d.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if !hasObjectIndex(t, d, "idx_objects_source") {
		t.Fatal("idx_objects_source missing after migrate")
	}
	if err := d.Migrate(ctx); err != nil {
		t.Fatalf("re-migrate: %v", err)
	}
	if _, err := d.db.ExecContext(ctx, migration075); err != nil {
		t.Fatalf("replay migration 075: %v", err)
	}
}

// TestSourceIndex_FreshDatabase checks a freshly initialised database
// carries the index and the planner uses it for an equality on source.
func TestSourceIndex_FreshDatabase(t *testing.T) {
	d := newTestDriver(t)
	if !hasObjectIndex(t, d, "idx_objects_source") {
		t.Fatal("idx_objects_source missing after init")
	}
	plan := objectQueryPlan(t, d, `SELECT id FROM objects WHERE source = ?`, "https://example.com/a")
	if !strings.Contains(plan, "idx_objects_source") {
		t.Errorf("plan %q, want idx_objects_source", plan)
	}
}
