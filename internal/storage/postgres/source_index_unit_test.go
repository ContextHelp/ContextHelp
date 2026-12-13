package postgres

import (
	"strings"
	"testing"
)

// The objects(source) index mirrors SQLite 075: a plain, replay-safe
// index in migration 56 so source = $1 lookups use it.
func TestSourceIndexMigration(t *testing.T) {
	const want = `CREATE INDEX IF NOT EXISTS idx_objects_source ON objects (source)`
	for _, m := range pgMigrations {
		for _, stmt := range m.Statements {
			if !strings.Contains(stmt, "idx_objects_source ") {
				continue
			}
			if stmt != want {
				t.Errorf("migration %d statement %q, want %q", m.Version, stmt, want)
			}
			if m.Version != 56 {
				t.Errorf("idx_objects_source in migration %d, want 56", m.Version)
			}
			return
		}
	}
	t.Fatal("no migration creates idx_objects_source")
}
