//go:build integration

package postgres_test

import (
	"context"
	"slices"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	pgdrv "github.com/ideacrafterslabs/ctxt/internal/storage/postgres"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// piiViewer is a restricted viewer over every note, matching the masked
// index's values of the PII categories in searchable.
type piiViewer struct{ searchable []string }

func (piiViewer) IsUnrestricted() bool                   { return false }
func (piiViewer) PrincipalID() string                    { return "prn_pii" }
func (piiViewer) ObjectPredicate(string) (string, []any) { return "type = ?", []any{"note"} }
func (piiViewer) Allows(string) bool                     { return true }
func (v piiViewer) SearchablePII() []string              { return v.searchable }

// TestPgMigration071_RemasksStoredMaskedBodies migrates a schema-70
// database holding a masked body with an email and a phone number: the
// body is re-masked in place, so the values are no search term for a
// viewer masking them before any re-projection runs, the re-mask moves
// neither change_seq nor version, and a second Migrate is a no-op.
func TestPgMigration071_RemasksStoredMaskedBodies(t *testing.T) {
	ctx := context.Background()
	dsn, _ := freshDatabaseDSN(t)
	drv, err := pgdrv.New(dsn, storageutil.NewTestBlobStore(t))
	if err != nil {
		t.Fatalf("postgres.New: %v", err)
	}
	t.Cleanup(func() { drv.Close(ctx) })
	if err := drv.MigrateThroughForTest(ctx, 70); err != nil {
		t.Fatalf("migrate through 70: %v", err)
	}
	const body = "quokka kickoff: write sam.rivera@acme.com, call +1 415 555 0134."
	if _, err := drv.DB().ExecContext(ctx, `INSERT INTO objects (id, type, raw_content, status, created_at, updated_at, projected_fts_body, projected_fts_body_masked, projection_version)
		VALUES ('m-pii', 'note', $1, 'active', now(), now(), $1, $1, 'v5')`, body); err != nil {
		t.Fatalf("seed schema-70 object: %v", err)
	}
	seq := pgScalar(t, drv, `SELECT change_seq FROM objects WHERE id = 'm-pii'`)
	version := pgScalar(t, drv, `SELECT version FROM objects WHERE id = 'm-pii'`)

	for i := 0; i < 2; i++ {
		if err := drv.Migrate(ctx); err != nil {
			t.Fatalf("Migrate #%d: %v", i+1, err)
		}
	}

	var masked, email, phone string
	if err := drv.DB().QueryRowContext(ctx, `SELECT projected_fts_body_masked, projected_fts_pii_email, projected_fts_pii_phone FROM objects WHERE id = 'm-pii'`).
		Scan(&masked, &email, &phone); err != nil {
		t.Fatal(err)
	}
	if masked != "quokka kickoff: write [email], call [phone]." || email != "sam.rivera@acme.com" || phone != "+1 415 555 0134" {
		t.Errorf("re-masked row = %q / %q / %q", masked, email, phone)
	}
	if s, v := pgScalar(t, drv, `SELECT change_seq FROM objects WHERE id = 'm-pii'`), pgScalar(t, drv, `SELECT version FROM objects WHERE id = 'm-pii'`); s != seq || v != version {
		t.Errorf("change_seq, version = %d, %d after the migration, want %d, %d", s, v, seq, version)
	}

	find := func(v piiViewer, q string) []string {
		t.Helper()
		objs, err := storage.ScopedDriver(v, drv).Objects().FTSSearch(ctx, q, storage.ObjectFilter{Limit: 10})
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
	if got := find(piiViewer{}, "quokka"); !slices.Equal(got, want) {
		t.Errorf("masked search for the text = %v, want %v", got, want)
	}
	for _, q := range []string{"rivera", "0134"} {
		if got := find(piiViewer{}, q); len(got) != 0 {
			t.Errorf("masked search for %q = %v, want nothing", q, got)
		}
	}
	if got := find(piiViewer{searchable: []string{"email"}}, "sam.rivera@acme.com"); !slices.Equal(got, want) {
		t.Errorf("search revealing email = %v, want %v", got, want)
	}

	// The trigger is enabled again: a write still moves the object.
	if _, err := drv.DB().ExecContext(ctx, `UPDATE objects SET inbox_note = 'x' WHERE id = 'm-pii'`); err != nil {
		t.Fatal(err)
	}
	if s := pgScalar(t, drv, `SELECT change_seq FROM objects WHERE id = 'm-pii'`); s == seq {
		t.Error("a write after the migration kept change_seq: the change-order trigger was not enabled again")
	}
}

// TestPgMigration071_DropsVectorsEmbeddedFromRawText migrates a
// schema-70 database whose vectors were embedded before the masked
// text lost its PII values: one object's masked vector was built from
// the text with the email in it, another (nothing withheld) has only
// its raw vector, which restricted search ranks in its place. The
// upgrade drops every vector of both, so a restricted vector query near
// that text no longer ranks them above an otherwise identical object
// without the email, and the backfill lists them as missing. The other
// object keeps its vector.
func TestPgMigration071_DropsVectorsEmbeddedFromRawText(t *testing.T) {
	ctx := context.Background()
	dsn, _ := freshDatabaseDSN(t)
	drv, err := pgdrv.New(dsn, storageutil.NewTestBlobStore(t))
	if err != nil {
		t.Fatalf("postgres.New: %v", err)
	}
	t.Cleanup(func() { drv.Close(ctx) })
	if err := drv.MigrateThroughForTest(ctx, 70); err != nil {
		t.Fatalf("migrate through 70: %v", err)
	}
	const (
		withPII    = "quokka kickoff with sam.rivera@acme.com about the venue."
		withoutPII = "quokka kickoff with sam about the venue."
	)
	for id, body := range map[string]string{"v-pii": withPII, "v-pii-alone": withPII, "v-clean": withoutPII} {
		if _, err := drv.DB().ExecContext(ctx, `INSERT INTO objects (id, type, raw_content, status, created_at, updated_at, projected_fts_body, projected_fts_body_masked, projection_version)
			VALUES ($1, 'note', $2, 'active', now(), now(), $2, $2, 'v5')`, id, body); err != nil {
			t.Fatalf("seed schema-70 object %s: %v", id, err)
		}
	}
	const model = "fixture-embed"
	pgInsertModel(t, drv, model, "test", 4)
	store := drv.Embeddings()
	if err := store.EnsureIndex(ctx, storage.EmbeddingModelSpec{ModelID: model, Provider: "test", Dimension: 4}); err != nil {
		t.Fatal(err)
	}
	query := []float32{1, 0, 0, 0}
	near := []float32{0.99, 0.14, 0, 0}
	for id, vs := range map[string][]storage.ObjectVector{
		"v-pii": {
			{ModelID: model, Vector: query, Text: withPII, Variant: storage.EmbeddingVariantRaw},
			{ModelID: model, Vector: query, Text: withPII, Variant: storage.EmbeddingVariantMasked},
		},
		"v-pii-alone": {{ModelID: model, Vector: query, Text: withPII, Variant: storage.EmbeddingVariantRaw}},
		"v-clean":     {{ModelID: model, Vector: near, Text: withoutPII, Variant: storage.EmbeddingVariantRaw}},
	} {
		if err := store.Put(ctx, id, vs); err != nil {
			t.Fatalf("seed vectors of %s: %v", id, err)
		}
	}

	if err := drv.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	hits, err := storage.ScopedDriver(piiViewer{}, drv).Embeddings().Search(ctx, storage.VectorQuery{ModelID: model, Vector: query, TopK: 10})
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
