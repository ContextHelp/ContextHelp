package sqlite

import (
	"context"
	"path/filepath"
	"testing"
)

// TestMigration074_TagKeysBackfill migrates a schema-73 database holding
// tagged rows: the column appears and Migrate's reconcile fills every
// row's keys (taglabel.MatchKey under the default joiners), without
// bumping change_seq, so federation re-pushes nothing; a second Migrate
// changes nothing.
func TestMigration074_TagKeysBackfill(t *testing.T) {
	ctx := context.Background()
	d := openAtVersion(t, filepath.Join(t.TempDir(), "v73.db"), 73)
	t.Cleanup(func() { d.Close(ctx) })
	if hasColumn(t, d, "objects", "tag_keys") {
		t.Fatal("schema 73 already has objects.tag_keys")
	}
	for _, row := range []struct{ id, tags string }{
		{"old-a", `[{"label":"Client-Data"},{"label":"client data"},{"label":"Écriture"}]`},
		{"old-b", `[]`},
		{"old-c", `not json`},
	} {
		if _, err := d.db.ExecContext(ctx,
			`INSERT INTO objects (id, type, created_at, updated_at, tags) VALUES (?, 'note', '2024-01-01T00:00:00Z', '2024-01-01T00:00:00Z', ?)`, row.id, row.tags); err != nil {
			t.Fatal(err)
		}
	}
	seq := func() int { return scalarInt(t, d, `SELECT COALESCE(SUM(change_seq), 0) FROM objects`) }
	before := seq()
	if err := d.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	keys := func(id string) string {
		t.Helper()
		var got string
		if err := d.db.QueryRowContext(ctx, `SELECT tag_keys FROM objects WHERE id = ?`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	for id, want := range map[string]string{"old-a": `["client data","écriture"]`, "old-b": `[]`, "old-c": `[]`} {
		if got := keys(id); got != want {
			t.Errorf("%s: tag_keys = %s, want %s", id, got, want)
		}
	}
	if after := seq(); after != before {
		t.Errorf("re-keying moved change_seq: %d -> %d", before, after)
	}
	if err := d.Migrate(ctx); err != nil {
		t.Fatalf("re-migrate: %v", err)
	}
	if got := keys("old-a"); got != `["client data","écriture"]` {
		t.Errorf("replay: %s", got)
	}
}
