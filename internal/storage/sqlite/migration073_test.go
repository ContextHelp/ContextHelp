package sqlite

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/indexsig"
)

// TestMigration073_ClaimIndex runs 073 on a database that predates
// claim_index but whose graphs already hold claim nodes: the table is
// filled from them, holds no text, the signature is stamped, and a replay
// stores nothing more.
func TestMigration073_ClaimIndex(t *testing.T) {
	ctx := context.Background()
	d := openAtVersion(t, filepath.Join(t.TempDir(), "v72.db"), latestMigrationVersion())
	t.Cleanup(func() { d.Close(ctx) })

	now := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	g := &storage.ObjectGraph{Stamped: true,
		Nodes: []storage.GraphNode{{
			ID: "o1/claim/0", NodeType: storage.NodeTypeClaim, Label: "p", Content: "A quote that is long enough.",
			Metadata: map[string]any{storage.ClaimMetaLang: "en", storage.ClaimMetaAsOf: "2021", storage.ClaimMetaStableKey: "k0"},
		}},
		Edges: []storage.GraphEdge{{ID: "e", FromID: "o1/claim/0", ToID: "ctxt://entity/org/acme", EdgeType: storage.EdgeTypeReferences}},
	}
	obj := &storage.KnowledgeObject{ID: "o1", Type: "note", Status: storage.ObjectStatusActive, RawContent: "x",
		ContentHash: "h1", Graph: g, CreatedAt: now, UpdatedAt: now}
	if err := d.objects.Create(ctx, obj); err != nil {
		t.Fatal(err)
	}
	// The database as 071 left it: no table, no signature.
	if _, err := d.db.ExecContext(ctx, `DROP TABLE claim_index`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.db.ExecContext(ctx, `DELETE FROM index_signatures WHERE signature_id = ?`, indexsig.ClaimIndexSignatureID); err != nil {
		t.Fatal(err)
	}

	if err := migrate073ClaimIndex(ctx, d); err != nil {
		t.Fatalf("073: %v", err)
	}
	if n := scalarInt(t, d, `SELECT COUNT(*) FROM claim_index WHERE claim_id = 'o1/claim/0' AND entity_slug = 'org/acme' AND lang = 'en' AND as_of = '2021' AND quote_hash = 'k0'`); n != 1 {
		t.Errorf("the claim of the stored graph is not indexed (%d rows)", n)
	}
	want, _ := indexsig.ComputeClaimIndex()
	if row, err := LoadIndexSignature(ctx, d.db, indexsig.ClaimIndexSignatureID); err != nil || row == nil || row.SignatureHash != want {
		t.Errorf("signature = %+v, %v, want %s", row, err, want)
	}
	if err := migrate073ClaimIndex(ctx, d); err != nil {
		t.Fatalf("re-run 073: %v", err)
	}
	if n := scalarInt(t, d, `SELECT COUNT(*) FROM claim_index`); n != 1 {
		t.Errorf("rows after a replay = %d, want 1", n)
	}
}
