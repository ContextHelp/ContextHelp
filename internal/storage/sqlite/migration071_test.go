package sqlite

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
)

// TestMigration071_EntityLabels migrates a schema-70 database that holds
// entities: each is labelled from its title, aliases and slug in the
// language und, no slug, title, alias or edge changes, no entity is
// merged, and a replay stores nothing more.
func TestMigration071_EntityLabels(t *testing.T) {
	ctx := context.Background()
	d := openAtVersion(t, filepath.Join(t.TempDir(), "v70.db"), 70)
	t.Cleanup(func() { d.Close(ctx) })
	if n := scalarInt(t, d, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'entity_labels'`); n != 0 {
		t.Fatalf("schema 70 already has entity_labels: nothing for 071 to add")
	}
	for _, q := range []string{
		`INSERT INTO entities (slug, title, namespace, aliases, created_at, updated_at)
		 VALUES ('place/germany', 'Germany', 'place', '["Allemagne","Deutschland"]', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
		`INSERT INTO entities (slug, title, namespace, aliases, created_at, updated_at)
		 VALUES ('org/orange', 'Orange', 'org', NULL, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
		`INSERT INTO edges (id, from_type, from_id, to_type, to_id, edge_type, created_at)
		 VALUES ('e1', 'object', 'o1', 'entity', 'ctxt://entity/place/germany', 'mentions', '2026-01-01T00:00:00Z')`,
	} {
		if _, err := d.db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.migrateThrough(ctx, latestMigrationVersion()); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	got, err := d.entities.Labels(ctx, "place/germany")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, l := range got {
		if l.Lang != "und" || l.SourceObjectID != "" {
			t.Errorf("backfilled label %+v: want und and no source object", l)
		}
		names = append(names, l.Label)
	}
	slices.Sort(names)
	if want := []string{"Allemagne", "Deutschland", "Germany"}; !slices.Equal(names, want) {
		t.Errorf("labels = %v, want %v (the slug title folds to the title)", names, want)
	}
	if e, err := d.entities.Resolve(ctx, "allemagne"); err != nil || e.Slug != "place/germany" {
		t.Errorf("Resolve(allemagne) = %v, %v; want the folded label to answer", e, err)
	}
	e, err := d.entities.Get(ctx, "place/germany")
	if err != nil || e.Title != "Germany" || !slices.Equal(e.Aliases, []string{"Allemagne", "Deutschland"}) || e.MergedInto != "" {
		t.Errorf("entity changed: %+v, %v", e, err)
	}
	if n := scalarInt(t, d, `SELECT COUNT(*) FROM edges WHERE to_id = 'ctxt://entity/place/germany'`); n != 1 {
		t.Errorf("edge count = %d, want 1: the migration touches no edge", n)
	}
	if n := scalarInt(t, d, `SELECT COUNT(*) FROM entities WHERE merged_into <> ''`); n != 0 {
		t.Errorf("%d entities merged by the migration, want none", n)
	}

	before := scalarInt(t, d, `SELECT COUNT(*) FROM entity_labels`)
	if err := migrate071EntityLabels(ctx, d); err != nil {
		t.Fatalf("re-run 071: %v", err)
	}
	if after := scalarInt(t, d, `SELECT COUNT(*) FROM entity_labels`); after != before {
		t.Errorf("the replay changed the label count: %d -> %d", before, after)
	}
}
