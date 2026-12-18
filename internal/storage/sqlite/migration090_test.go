package sqlite

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// pinnedScope is a restricted scope over every active note, matching
// the masked index's values of the PII categories in searchable.
func pinnedScope(searchable ...string) *storage.Scope {
	return &storage.Scope{SQL: "status = 'active' AND type = 'note'", SearchablePII: searchable}
}

// TestMigration090_RemasksStoredMaskedBodies pins the upgrade of a
// version-89 database: a stored masked body that carries an email and a
// phone number is re-masked in place, objects_fts_masked is rebuilt
// from it, so the values are no search term for a viewer masking them
// before any re-projection runs, and the re-mask moves neither the
// object's change_seq nor its version.
func TestMigration090_RemasksStoredMaskedBodies(t *testing.T) {
	ctx := context.Background()
	d := openAtVersion(t, filepath.Join(t.TempDir(), "v89.db"), 89)
	t.Cleanup(func() { d.Close(ctx) })

	const body = "quokka kickoff: write sam.rivera@acme.com, call +1 415 555 0134."
	if _, err := d.db.ExecContext(ctx, `INSERT INTO objects (id, type, raw_content, status, created_at, updated_at, projected_fts_body, projected_fts_body_masked, projection_version)
		VALUES ('m-pii', 'note', ?, 'active', '2026-09-01T12:00:00Z', '2026-09-01T12:00:00Z', ?, ?, 'v5')`, body, body, body); err != nil {
		t.Fatalf("seed v89 object: %v", err)
	}
	for _, stmt := range []string{
		`INSERT INTO objects_fts(rowid, id, projected_fts_body) SELECT rowid, id, projected_fts_body FROM objects`,
		`INSERT INTO objects_fts_masked(rowid, id, projected_fts_body_masked) SELECT rowid, id, projected_fts_body_masked FROM objects`,
	} {
		if _, err := d.db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("seed v89 index: %v", err)
		}
	}
	var seq, version int64
	if err := d.db.QueryRowContext(ctx, `SELECT change_seq, version FROM objects WHERE id = 'm-pii'`).Scan(&seq, &version); err != nil {
		t.Fatal(err)
	}

	if err := d.migrateThrough(ctx, latestMigrationVersion()); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var masked, email, phone string
	var seqAfter, versionAfter int64
	if err := d.db.QueryRowContext(ctx, `SELECT projected_fts_body_masked, projected_fts_pii_email, projected_fts_pii_phone, change_seq, version FROM objects WHERE id = 'm-pii'`).
		Scan(&masked, &email, &phone, &seqAfter, &versionAfter); err != nil {
		t.Fatal(err)
	}
	if masked != "quokka kickoff: write [email], call [phone]." || email != "sam.rivera@acme.com" || phone != "+1 415 555 0134" {
		t.Errorf("re-masked row = %q / %q / %q", masked, email, phone)
	}
	if seqAfter != seq || versionAfter != version {
		t.Errorf("change_seq, version = %d, %d after the migration, want %d, %d: the re-mask is no change of the object", seqAfter, versionAfter, seq, version)
	}

	assertRemaskedSearch(ctx, t, d)
	assertChangeOrderTriggerBack(ctx, t, d, seq)
}

// assertRemaskedSearch checks the re-masked m-pii against masked
// search: its text matches, its values match only a viewer revealing
// their category.
func assertRemaskedSearch(ctx context.Context, t *testing.T, d *Driver) {
	t.Helper()
	find := func(sc *storage.Scope, q string) []string {
		t.Helper()
		objs, err := (&ObjectStore{db: d.db, scope: sc}).FTSSearch(ctx, q, storage.ObjectFilter{Limit: 10})
		if err != nil {
			t.Fatalf("FTSSearch(%q): %v", q, err)
		}
		var ids []string
		for _, o := range objs {
			ids = append(ids, o.ID)
		}
		return ids
	}
	want := []string{"m-pii"}
	if got := find(pinnedScope(), "quokka"); !slices.Equal(got, want) {
		t.Errorf("masked search for the text = %v, want %v", got, want)
	}
	for _, q := range []string{"rivera", "0134"} {
		if got := find(pinnedScope(), q); len(got) != 0 {
			t.Errorf("masked search for %q = %v, want nothing", q, got)
		}
	}
	if got := find(pinnedScope("email"), "rivera"); !slices.Equal(got, want) {
		t.Errorf("search revealing email = %v, want %v", got, want)
	}
}

// assertChangeOrderTriggerBack checks that a write after the migration
// moves the object's change_seq off seq.
func assertChangeOrderTriggerBack(ctx context.Context, t *testing.T, d *Driver, seq int64) {
	t.Helper()
	var seqAfter int64
	if _, err := d.db.ExecContext(ctx, `UPDATE objects SET inbox_note = 'x' WHERE id = 'm-pii'`); err != nil {
		t.Fatal(err)
	}
	if err := d.db.QueryRowContext(ctx, `SELECT change_seq FROM objects WHERE id = 'm-pii'`).Scan(&seqAfter); err != nil {
		t.Fatal(err)
	}
	if seqAfter == seq {
		t.Error("a write after the migration kept change_seq: the change-order trigger was not restored")
	}
}

// TestMigration090_DropsVectorsEmbeddedFromRawText pins the upgrade of
// the vectors of a version-89 database: a masked vector was built from
// the masked text as it stood, raw values included, and an object with
// nothing withheld had no masked vector at all, its raw one standing in
// for restricted search. The upgrade drops every vector of an object
// whose masked text held a PII value, so a restricted vector query
// near that text no longer ranks the object above an otherwise
// identical one without the value, and the object is listed as missing
// for the embeddings backfill to re-embed. The other object keeps its
// vectors.
func TestMigration090_DropsVectorsEmbeddedFromRawText(t *testing.T) {
	ctx := context.Background()
	d := openAtVersion(t, filepath.Join(t.TempDir(), "v89.db"), 89)
	t.Cleanup(func() { d.Close(ctx) })

	const (
		withPII    = "quokka kickoff with sam.rivera@acme.com about the venue."
		withoutPII = "quokka kickoff with sam about the venue."
	)
	for id, body := range map[string]string{"v-pii": withPII, "v-pii-alone": withPII, "v-clean": withoutPII} {
		if _, err := d.db.ExecContext(ctx, `INSERT INTO objects (id, type, raw_content, status, created_at, updated_at, projected_fts_body, projected_fts_body_masked, projection_version)
			VALUES (?, 'note', ?, 'active', '2026-09-01T12:00:00Z', '2026-09-01T12:00:00Z', ?, ?, 'v5')`, id, body, body, body); err != nil {
			t.Fatalf("seed v89 object %s: %v", id, err)
		}
	}
	const model = "fixture-embed"
	insertModelRow(t, d, model, "test", 4)
	store := d.Embeddings().(*EmbeddingStore)
	if err := store.EnsureIndex(ctx, storage.EmbeddingModelSpec{ModelID: model, Provider: "test", Dimension: 4}); err != nil {
		t.Fatal(err)
	}
	query := []float32{1, 0, 0, 0}
	near := []float32{0.99, 0.14, 0, 0}
	for id, vs := range map[string][]storage.ObjectVector{
		// The masked vector embedded from the raw text sits on the query.
		"v-pii": {
			{ModelID: model, Vector: query, Text: withPII, Variant: storage.EmbeddingVariantRaw},
			{ModelID: model, Vector: query, Text: withPII, Variant: storage.EmbeddingVariantMasked},
		},
		// Nothing withheld: no masked vector, the raw one stands in.
		"v-pii-alone": {{ModelID: model, Vector: query, Text: withPII, Variant: storage.EmbeddingVariantRaw}},
		"v-clean":     {{ModelID: model, Vector: near, Text: withoutPII, Variant: storage.EmbeddingVariantRaw}},
	} {
		if err := store.Put(ctx, id, vs); err != nil {
			t.Fatalf("seed vectors of %s: %v", id, err)
		}
	}

	if err := d.migrateThrough(ctx, latestMigrationVersion()); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	hits, err := (&EmbeddingStore{db: d.db, scope: pinnedScope()}).Search(ctx, storage.VectorQuery{ModelID: model, Vector: query, TopK: 10})
	if err != nil {
		t.Fatalf("restricted search: %v", err)
	}
	var ranked []string
	for _, h := range hits {
		ranked = append(ranked, h.ObjectID)
	}
	if !slices.Equal(ranked, []string{"v-clean"}) {
		t.Errorf("restricted vector search = %v, want [v-clean]: a vector embedded from the raw text ranks the object holding the value", ranked)
	}
	missing, err := store.ListMissing(ctx, model, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(missing, []string{"v-pii", "v-pii-alone"}) {
		t.Errorf("ListMissing = %v, want [v-pii v-pii-alone]: the backfill re-embeds what the upgrade dropped", missing)
	}
}
