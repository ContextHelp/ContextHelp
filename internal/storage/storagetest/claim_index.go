package storagetest

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/indexsig"
)

const (
	claimQuoteA = "Le budget total s'élève à 12 milliards d'euros, répartis sur cinq ans."
	claimQuoteB = "La date de remise du rapport final n'est pas encore fixée."
)

// claimObject is an object whose graph holds the claims named by quotes:
// claim i is about entity slug ents[i] ("" for none), and its quote is the
// node content.
func claimObject(id string, quotes, ents []string) *storage.KnowledgeObject {
	now := fixtureTime()
	g := &storage.ObjectGraph{Stamped: true}
	var raw strings.Builder
	for i, q := range quotes {
		start := len([]rune(raw.String()))
		raw.WriteString(q + "\n")
		nid := storage.NewNodeID(id, storage.NodeTypeClaim, i)
		g.Nodes = append(g.Nodes, storage.GraphNode{
			ID: nid, NodeType: storage.NodeTypeClaim, Label: "proposition " + fmt.Sprint(i), Content: q, Order: i,
			Metadata: map[string]any{
				storage.ClaimMetaQuoteStart: start, storage.ClaimMetaQuoteEnd: start + len([]rune(q)),
				storage.ClaimMetaLang: "fr", storage.ClaimMetaKind: "fact", storage.ClaimMetaStableKey: fmt.Sprintf("key%d", i),
				storage.ClaimMetaAsOf: "2021-03", storage.ClaimMetaAsOfBasis: "explicit",
			},
		})
		if ents[i] != "" {
			g.Edges = append(g.Edges, storage.GraphEdge{
				ID: nid + "->e", FromID: nid, ToID: "ctxt://entity/" + ents[i], EdgeType: storage.EdgeTypeReferences,
			})
		}
	}
	// A non-claim node keeps its content in the node index.
	g.Nodes = append(g.Nodes, storage.GraphNode{
		ID: storage.NewNodeID(id, storage.NodeTypeSummary, 0), NodeType: storage.NodeTypeSummary,
		Label: "summary", Content: "a summary", Order: len(quotes),
	})
	return &storage.KnowledgeObject{
		ID: id, Type: "note", Status: storage.ObjectStatusActive, RawContent: raw.String(),
		ContentHash: "sha256:" + id, Graph: g, CreatedAt: now, UpdatedAt: now,
	}
}

type claimRow struct{ claim, object, entity, lang, asOf, hash string }

func claimRows(t *testing.T, db *sql.DB, objectID string, d indexsig.Dialect) []claimRow {
	t.Helper()
	q := `SELECT claim_id, object_id, entity_slug, lang, as_of, quote_hash FROM claim_index WHERE object_id = ? ORDER BY claim_id, entity_slug`
	if d == indexsig.DialectPostgres {
		q = strings.Replace(q, "?", "$1", 1)
	}
	rows, err := db.QueryContext(context.Background(), q, objectID)
	if err != nil {
		t.Fatalf("read claim_index: %v", err)
	}
	defer rows.Close()
	var out []claimRow
	for rows.Next() {
		var r claimRow
		if err := rows.Scan(&r.claim, &r.object, &r.entity, &r.lang, &r.asOf, &r.hash); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// claimEnv is what one claim_index conformance run shares.
type claimEnv struct {
	drv     storage.StorageDriver
	db      *sql.DB
	dialect indexsig.Dialect
	obj     *storage.KnowledgeObject
}

// ph numbers the placeholders of q for the driver's dialect.
func (e *claimEnv) ph(q string) string {
	if e.dialect != indexsig.DialectPostgres {
		return q
	}
	n := 0
	var b strings.Builder
	for _, r := range q {
		if r == '?' {
			n++
			fmt.Fprintf(&b, "$%d", n)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (e *claimEnv) rows(t *testing.T) []claimRow { return claimRows(t, e.db, e.obj.ID, e.dialect) }

// ClaimIndexConformance runs the claim_index contract (ADR-087 section 3)
// against an initialized driver: the table is written with the object,
// replaced on update, emptied on delete, holds no claim text, is rebuilt
// from the graphs when its signature is stale, and shows a claim only
// with its object.
func ClaimIndexConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	e := &claimEnv{drv: drv, db: rawDB(t, drv), dialect: indexsig.DialectSQLite}
	if d, ok := drv.(interface{ SQLDialect() string }); ok && d.SQLDialect() == storage.SQLDialectPostgres {
		e.dialect = indexsig.DialectPostgres
	}
	e.obj = claimObject("claimobj-1", []string{claimQuoteA, claimQuoteB}, []string{"concept/budget", ""})
	if err := drv.Objects().Create(context.Background(), e.obj); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Run("rows are written with the object", e.claimRowsWritten)
	t.Run("no claim text outside the object", e.claimNoText)
	t.Run("update replaces the rows", e.claimUpdateReplaces)
	t.Run("visible only with the object", e.claimVisibleWithObject)
	t.Run("rebuilt from the graphs when the signature is stale", e.claimRebuilt)
	t.Run("delete removes the claims", e.claimDeleted)
}

func (e *claimEnv) claimRowsWritten(t *testing.T) {
	want := []claimRow{
		{"claimobj-1/claim/0", e.obj.ID, "concept/budget", "fr", "2021-03", "key0"},
		{"claimobj-1/claim/1", e.obj.ID, "", "fr", "2021-03", "key1"},
	}
	if got := e.rows(t); !slices.Equal(got, want) {
		t.Errorf("claim_index = %+v, want %+v", got, want)
	}
}

func (e *claimEnv) claimNoText(t *testing.T) {
	ctx := context.Background()
	cols := e.columns(t)
	if want := []string{"claim_id", "object_id", "entity_slug", "lang", "as_of", "quote_hash"}; !slices.Equal(cols, want) {
		t.Errorf("claim_index columns = %v, want %v: a text column must never be added", cols, want)
	}
	for _, r := range e.rows(t) {
		for _, v := range []string{r.claim, r.entity, r.lang, r.asOf, r.hash} {
			if strings.Contains(v, "budget total") || strings.Contains(v, "rapport") {
				t.Errorf("claim_index row %+v holds claim text", r)
			}
		}
	}
	var quote string
	if err := e.db.QueryRowContext(ctx, e.ph(`SELECT content FROM object_nodes WHERE id = ?`), "claimobj-1/claim/0").Scan(&quote); err != nil || quote != "" {
		t.Errorf("object_nodes content of a claim = %q, %v: the quote stays in the graph only", quote, err)
	}
	var summary string
	if err := e.db.QueryRowContext(ctx, e.ph(`SELECT content FROM object_nodes WHERE id = ?`), "claimobj-1/summary/0").Scan(&summary); err != nil || summary != "a summary" {
		t.Errorf("object_nodes content of a summary = %q, %v", summary, err)
	}
	got, err := e.drv.Objects().Get(ctx, e.obj.ID)
	if err != nil || len(got.Claims()) != 2 || got.Claims()[0].Quote != claimQuoteA {
		t.Errorf("the graph must still carry the quote: %+v, %v", got.Claims(), err)
	}
}

// columns are the column names of claim_index.
func (e *claimEnv) columns(t *testing.T) []string {
	t.Helper()
	rows, err := e.db.QueryContext(context.Background(), `SELECT * FROM claim_index LIMIT 0`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return cols
}

func (e *claimEnv) claimUpdateReplaces(t *testing.T) {
	ctx := context.Background()
	o2 := claimObject("claimobj-1", []string{claimQuoteB}, []string{"concept/rapport"})
	o2.CreatedAt, o2.UpdatedAt = e.obj.CreatedAt, e.obj.UpdatedAt.Add(1)
	if err := e.drv.Objects().Update(ctx, o2); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got := e.rows(t); len(got) != 1 || got[0].entity != "concept/rapport" || got[0].claim != "claimobj-1/claim/0" {
		t.Errorf("claim_index after update = %+v", got)
	}
	// Back to two claims for the later cases.
	if err := e.drv.Objects().Update(ctx, e.obj); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if n := len(e.rows(t)); n != 2 {
		t.Errorf("rows = %d, want 2", n)
	}
}

func (e *claimEnv) claimVisibleWithObject(t *testing.T) {
	ctx := context.Background()
	const where = `id IN (SELECT object_id FROM claim_index WHERE entity_slug = ?)`
	sc, ok := e.drv.Objects().(storage.ObjectScoper)
	if !ok {
		t.Skip("driver binds no scope")
	}
	hidden := sc.Scoped(storage.Scope{SQL: "(1 = 0)"})
	objs, _, err := hidden.ListBySQL(ctx, where, []any{"concept/budget"}, storage.ObjectFilter{})
	if err != nil || len(objs) != 0 {
		t.Errorf("a viewer who cannot see the object finds %d, %v", len(objs), err)
	}
	visible := sc.Scoped(storage.Scope{SQL: "id = ?", Args: []any{e.obj.ID}})
	objs, _, err = visible.ListBySQL(ctx, where, []any{"concept/budget"}, storage.ObjectFilter{})
	if err != nil || len(objs) != 1 || len(objs[0].Claims()) != 2 {
		t.Errorf("a viewer who sees the object finds %d, %v", len(objs), err)
	}
}

func (e *claimEnv) claimRebuilt(t *testing.T) {
	ctx := context.Background()
	ens, ok := e.drv.(interface {
		EnsureClaimIndex(context.Context) (bool, error)
	})
	if !ok {
		t.Skip("driver has no EnsureClaimIndex")
	}
	if rebuilt, err := ens.EnsureClaimIndex(ctx); err != nil || rebuilt {
		t.Fatalf("EnsureClaimIndex with a current signature = %v, %v, want no rebuild", rebuilt, err)
	}
	if _, err := e.db.ExecContext(ctx, `DELETE FROM claim_index`); err != nil {
		t.Fatal(err)
	}
	if err := indexsig.Upsert(ctx, e.db, e.dialect, indexsig.ClaimIndexSignatureID, "stale", "stale"); err != nil {
		t.Fatal(err)
	}
	if rebuilt, err := ens.EnsureClaimIndex(ctx); err != nil || !rebuilt {
		t.Fatalf("EnsureClaimIndex with a stale signature = %v, %v, want a rebuild", rebuilt, err)
	}
	if n := len(e.rows(t)); n != 2 {
		t.Errorf("rows after rebuild = %d, want 2", n)
	}
	want, _ := indexsig.ComputeClaimIndex()
	if row, err := indexsig.Load(ctx, e.db, e.dialect, indexsig.ClaimIndexSignatureID); err != nil || row == nil || row.SignatureHash != want {
		t.Errorf("signature after rebuild = %+v, %v, want %s", row, err, want)
	}
}

func (e *claimEnv) claimDeleted(t *testing.T) {
	ctx := context.Background()
	if err := e.drv.Objects().Delete(ctx, e.obj.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if n := len(e.rows(t)); n != 0 {
		t.Errorf("claim_index rows after delete = %d, want 0", n)
	}
	var n int
	if err := e.db.QueryRowContext(ctx, e.ph(`SELECT COUNT(*) FROM object_nodes WHERE object_id = ?`), e.obj.ID).Scan(&n); err != nil || n != 0 {
		t.Errorf("object_nodes after delete = %d, %v", n, err)
	}
	if _, err := e.drv.Objects().Get(ctx, e.obj.ID); err == nil {
		t.Error("the object is still there")
	}
}
