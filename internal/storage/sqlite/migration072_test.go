package sqlite

import (
	"context"
	"path/filepath"
	"testing"
)

// TestMigration072_JobsLLMTimeout migrates a schema-71 database: the
// column appears NULL on existing rows (no override), and a replay is a
// no-op that keeps a stored value.
func TestMigration072_JobsLLMTimeout(t *testing.T) {
	ctx := context.Background()
	d := openAtVersion(t, filepath.Join(t.TempDir(), "v71.db"), 71)
	t.Cleanup(func() { d.Close(ctx) })
	if hasColumn(t, d, "jobs", "user_llm_timeout") {
		t.Fatal("schema 71 already has jobs.user_llm_timeout: nothing for 072 to add")
	}
	if _, err := d.db.ExecContext(ctx,
		`INSERT INTO jobs (id, type, status, payload, pipeline, created_at, updated_at) VALUES ('old', 'ingest:text', 'pending', 'p', 'text.short', '2024-01-01T00:00:00Z', '2024-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if err := d.migrateThrough(ctx, latestMigrationVersion()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if !hasColumn(t, d, "jobs", "user_llm_timeout") {
		t.Fatal("jobs.user_llm_timeout missing after migration")
	}
	if n := scalarInt(t, d, `SELECT COUNT(*) FROM jobs WHERE id = 'old' AND user_llm_timeout IS NULL`); n != 1 {
		t.Errorf("existing row must read NULL (no override), got %d matching rows", n)
	}
	if _, err := d.db.ExecContext(ctx, `UPDATE jobs SET user_llm_timeout = 60000000000 WHERE id = 'old'`); err != nil {
		t.Fatal(err)
	}
	if err := migrate072JobsLLMTimeout(ctx, d); err != nil {
		t.Fatalf("re-run 072: %v", err)
	}
	if n := scalarInt(t, d, `SELECT user_llm_timeout FROM jobs WHERE id = 'old'`); n != 60000000000 {
		t.Errorf("replay changed the stored value: %d", n)
	}
}
