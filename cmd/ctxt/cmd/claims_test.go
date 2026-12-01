package cmd

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/claimlink"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

const (
	cmdClaimQuote1 = "L'Allemagne a annoncé en mars 2021 un plan de rénovation des écoles publiques."
	cmdClaimQuote2 = "The committee will publish its final report in June."
)

// seedClaimObjects stores two objects with claims: a French one about an
// entity and an English one about none.
func seedClaimObjects(t *testing.T, db *testDB) {
	t.Helper()
	now := time.Now().Truncate(time.Second)
	mk := func(id, raw, quote, lang, kind, ent string) *storage.KnowledgeObject {
		start := 5
		raw = "Note " + raw
		g := &storage.ObjectGraph{Stamped: true, Nodes: []storage.GraphNode{{
			ID: id + "/claim/0", NodeType: storage.NodeTypeClaim, Label: "a statement", Content: quote,
			Metadata: map[string]any{
				storage.ClaimMetaQuoteStart: start, storage.ClaimMetaQuoteEnd: start + len([]rune(quote)),
				storage.ClaimMetaLang: lang, storage.ClaimMetaKind: kind, storage.ClaimMetaStableKey: "k" + id,
			},
		}}}
		if ent != "" {
			g.Edges = append(g.Edges, storage.GraphEdge{ID: "e" + id, FromID: id + "/claim/0", ToID: "ctxt://entity/" + ent, EdgeType: storage.EdgeTypeReferences})
		}
		return &storage.KnowledgeObject{ID: id, Type: "note", Status: storage.ObjectStatusActive, RawContent: raw,
			ContentHash: "h" + id, Graph: g, CreatedAt: now, UpdatedAt: now}
	}
	for _, o := range []*storage.KnowledgeObject{
		mk("objfr", cmdClaimQuote1, cmdClaimQuote1, "fr", "event", "concept/allemagne"),
		mk("objen", cmdClaimQuote2, cmdClaimQuote2, "en", "commitment", ""),
	} {
		if err := db.Driver.Objects().Create(context.Background(), o); err != nil {
			t.Fatalf("seed %s: %v", o.ID, err)
		}
	}
}

func TestClaimListAndShowCommands(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedClaimObjects(t, db)
	db.useRole(t, dpkmstest.RoleAdmin)

	list := func(args ...string) []storage.ClaimView {
		t.Helper()
		out, err := db.exec(append([]string{"claim", "list", "--format", "json"}, args...)...)
		if err != nil {
			t.Fatalf("claim list %v: %v", args, err)
		}
		var cs []storage.ClaimView
		if err := json.Unmarshal([]byte(out), &cs); err != nil {
			t.Fatalf("decode %q: %v", out, err)
		}
		return cs
	}
	if cs := list(); len(cs) != 2 {
		t.Fatalf("claims = %d, want 2", len(cs))
	}
	if cs := list("--lang", "fr"); len(cs) != 1 || cs[0].ID != "objfr/claim/0" || cs[0].Quote != cmdClaimQuote1 {
		t.Errorf("--lang fr = %+v", cs)
	}
	if cs := list("--entity", "@concept.allemagne"); len(cs) != 1 || cs[0].ObjectID != "objfr" {
		t.Errorf("--entity = %+v", cs)
	}
	if cs := list("--kind", "commitment"); len(cs) != 1 || cs[0].ObjectID != "objen" {
		t.Errorf("--kind = %+v", cs)
	}
	if cs := list("--object", "objen"); len(cs) != 1 {
		t.Errorf("--object = %+v", cs)
	}
	if cs := list("--entity", "concept/nobody"); len(cs) != 0 {
		t.Errorf("an entity no claim is about lists %+v", cs)
	}

	out, err := db.exec("claim", "list")
	if err != nil || !strings.Contains(out, "objfr/claim/0") || !strings.Contains(out, "Allemagne") {
		t.Errorf("claim list table: %v\n%s", err, out)
	}
	if _, err := db.exec("claim", "list", "--kind", "gossip"); err == nil || ExitCodeFor(err) != output.ExitUsage {
		t.Errorf("claim list --kind gossip: %v (exit %d), want usage", err, ExitCodeFor(err))
	}
	if _, err := db.exec("claim", "list", "--object", "nothing"); err == nil || ExitCodeFor(err) != output.ExitNotFound {
		t.Errorf("claim list --object nothing: %v (exit %d), want not found", err, ExitCodeFor(err))
	}

	out, err = db.exec("claim", "show", "objfr/claim/0", "--format", "json")
	if err != nil {
		t.Fatalf("claim show: %v", err)
	}
	var c storage.ClaimView
	if err := json.Unmarshal([]byte(out), &c); err != nil {
		t.Fatal(err)
	}
	if c.Quote != cmdClaimQuote1 || c.QuoteStart != 5 || c.SourceVerified == nil || !*c.SourceVerified {
		t.Errorf("claim = %+v, want the quote verified at its offsets", c)
	}
	if out, err = db.exec("claim", "show", "objfr/claim/0"); err != nil || !strings.Contains(out, "Verified     true") {
		t.Errorf("claim show text: %v\n%s", err, out)
	}
	if _, err := db.exec("claim", "show", "objfr/claim/9"); err == nil || ExitCodeFor(err) != output.ExitNotFound {
		t.Errorf("claim show of a missing claim: %v (exit %d), want not found", err, ExitCodeFor(err))
	}
	if _, err := db.exec("claim", "show", "objfr/section/0"); err == nil || ExitCodeFor(err) != output.ExitUsage {
		t.Errorf("claim show of a section: %v (exit %d), want usage", err, ExitCodeFor(err))
	}
}

// Deleting the object deletes its claims, through the service and the CLI.
func TestClaimsGoWithTheirObject(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedClaimObjects(t, db)
	db.useRole(t, dpkmstest.RoleAdmin)
	if err := db.Driver.Objects().Delete(context.Background(), "objfr"); err != nil {
		t.Fatal(err)
	}
	out, err := db.exec("claim", "list", "--format", "json")
	if err != nil {
		t.Fatal(err)
	}
	var cs []storage.ClaimView
	_ = json.Unmarshal([]byte(out), &cs)
	if len(cs) != 1 || cs[0].ObjectID != "objen" {
		t.Errorf("claims after the delete = %+v", cs)
	}
	if _, err := db.exec("claim", "show", "objfr/claim/0"); err == nil || ExitCodeFor(err) != output.ExitNotFound {
		t.Errorf("claim of a deleted object: %v", err)
	}
}

func TestClaimLinksCommand(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedClaimObjects(t, db)
	db.useRole(t, dpkmstest.RoleAdmin)
	ctx := context.Background()
	for _, e := range []*storage.Edge{
		{ID: "cl1", FromType: "claim", FromID: "objen/claim/0", ToType: "claim", ToID: "objfr/claim/0", EdgeType: "contradicts", Weight: 0.9, CreatedAt: time.Now(),
			Metadata: map[string]any{"reason": "the dates differ", "detected_by": "claim_linker@1", "model": "m", "order_unknown": true}},
		{ID: "cl2", FromType: "claim", FromID: "objfr/claim/0", ToType: "claim", ToID: "objen/claim/0", EdgeType: "contradicted-by", Weight: 0.9, CreatedAt: time.Now()},
	} {
		if err := db.Driver.Edges().Create(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	out, err := db.exec("claim", "links", "objfr", "--format", "json")
	if err != nil {
		t.Fatalf("claim links: %v", err)
	}
	var links []claimlink.LinkView
	if err := json.Unmarshal([]byte(out), &links); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	if len(links) != 1 || links[0].Type != "contradicts" || !links[0].OrderUnknown || links[0].From.ClaimID != "objen/claim/0" || links[0].To.Lang != "fr" {
		t.Fatalf("links = %+v", links)
	}
	if out, err = db.exec("claim", "links", "objen/claim/0", "--type", "contradicts"); err != nil ||
		!strings.Contains(out, "contradicts order_unknown") || !strings.Contains(out, "why: the dates differ") {
		t.Errorf("claim links text: %v\n%s", err, out)
	}
	if out, err = db.exec("claim", "links", "objen", "--type", "complements", "--format", "json"); err != nil || strings.TrimSpace(out) != "[]" {
		t.Errorf("no complements: %v %q", err, out)
	}
	if _, err := db.exec("claim", "links", "objfr", "--type", "friends"); err == nil || ExitCodeFor(err) != output.ExitUsage {
		t.Errorf("unknown type: %v (exit %d), want usage", err, ExitCodeFor(err))
	}
	if _, err := db.exec("claim", "links", "objfr/section/0"); err == nil || ExitCodeFor(err) != output.ExitUsage {
		t.Errorf("not a claim ID: %v (exit %d), want usage", err, ExitCodeFor(err))
	}
	if _, err := db.exec("claim", "links", "nothing"); err == nil || ExitCodeFor(err) != output.ExitNotFound {
		t.Errorf("unknown object: %v (exit %d), want not found", err, ExitCodeFor(err))
	}
}
