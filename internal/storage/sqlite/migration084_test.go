package sqlite

import (
	"context"
	"testing"
)

// Migration 084 collapses duplicate lateral edges, keeping the oldest of
// each group, leaves every other edge alone, and makes the pair unique.
// (The postgres twin, migration 65, is covered by the postgres
// integration suite in CI.)
func TestMigration084_CollapsesDuplicatesKeepingTheOldest(t *testing.T) {
	d := newTestDriver(t)
	ctx := context.Background()
	if _, err := d.db.ExecContext(ctx, `DROP INDEX idx_edges_lateral_unique`); err != nil {
		t.Fatal(err)
	}
	ins := func(id, typ string) {
		t.Helper()
		if _, err := d.db.ExecContext(ctx, `INSERT INTO edges (id, from_type, from_id, to_type, to_id, edge_type, weight, metadata, created_at)
			VALUES (?, 'object', 'p', 'entity', 'e', ?, 1, '{}', '2026-12-01T00:00:00Z')`, id, typ); err != nil {
			t.Fatal(err)
		}
	}
	ins("r-old", "refers_to_canonical")
	ins("r-new", "refers_to_canonical")
	ins("d-old", "discovered_by")
	ins("d-new", "discovered_by")
	ins("m-1", "mentions")
	ins("m-2", "mentions") // other types may repeat

	if err := migrate084LateralEdgesUnique(ctx, d); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	rows, err := d.db.QueryContext(ctx, `SELECT id FROM edges`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		got[id] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"r-old", "d-old", "m-1", "m-2"} {
		if !got[want] {
			t.Errorf("%s was removed", want)
		}
	}
	for _, gone := range []string{"r-new", "d-new"} {
		if got[gone] {
			t.Errorf("duplicate %s kept", gone)
		}
	}
	if _, err := d.db.ExecContext(ctx, `INSERT INTO edges (id, from_type, from_id, to_type, to_id, edge_type, weight, metadata, created_at)
		VALUES ('r-3', 'object', 'p', 'entity', 'e', 'refers_to_canonical', 1, '{}', '2026-12-02T00:00:00Z')`); err == nil {
		t.Error("the unique index is not in place")
	}
	// Re-running is a no-op.
	if err := migrate084LateralEdgesUnique(ctx, d); err != nil {
		t.Fatalf("re-run: %v", err)
	}
}
