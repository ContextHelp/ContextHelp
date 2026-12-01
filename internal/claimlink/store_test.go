package claimlink_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/claimlink"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/sqlite"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func newDriver(t *testing.T) storage.StorageDriver {
	t.Helper()
	d, err := sqlite.New(":memory:", storageutil.NewTestBlobStore(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Init(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close(context.Background()) })
	return d
}

type spec struct{ prop, quote, lang, asOf, entity string }

// object stores an object holding one claim per spec; key is the stable
// key of claim i: key<i>.
func object(t *testing.T, drv storage.StorageDriver, id string, hours int, specs ...spec) *storage.KnowledgeObject {
	t.Helper()
	at := t0.Add(time.Duration(hours) * time.Hour)
	g := &storage.ObjectGraph{Stamped: true}
	var raw strings.Builder
	for i, s := range specs {
		start := len([]rune(raw.String()))
		raw.WriteString(s.quote + "\n")
		nid := storage.NewNodeID(id, storage.NodeTypeClaim, i)
		g.Nodes = append(g.Nodes, storage.GraphNode{
			ID: nid, NodeType: storage.NodeTypeClaim, Label: s.prop, Content: s.quote, Order: i,
			Metadata: map[string]any{
				storage.ClaimMetaQuoteStart: start, storage.ClaimMetaQuoteEnd: start + len([]rune(s.quote)),
				storage.ClaimMetaLang: s.lang, storage.ClaimMetaKind: "fact", storage.ClaimMetaAsOf: s.asOf,
				storage.ClaimMetaStableKey: s.prop,
			},
		})
		g.Edges = append(g.Edges, storage.GraphEdge{ID: nid + "->e", FromID: nid, ToID: "ctxt://entity/" + s.entity, EdgeType: storage.EdgeTypeReferences})
	}
	o := &storage.KnowledgeObject{ID: id, Type: "note", Status: storage.ObjectStatusActive, RawContent: raw.String(),
		ContentHash: "sha256:" + id, Graph: g, CreatedAt: at, UpdatedAt: at}
	if err := drv.Objects().Create(context.Background(), o); err != nil {
		t.Fatalf("Create %s: %v", id, err)
	}
	return o
}

func entity(t *testing.T, drv storage.StorageDriver, slug string) {
	t.Helper()
	if err := drv.Entities().Upsert(context.Background(), &storage.Entity{Slug: slug, Title: slug, Namespace: "place", CreatedAt: t0, UpdatedAt: t0}); err != nil {
		t.Fatal(err)
	}
}

type fixedEmbedder struct{}

func (fixedEmbedder) Model(context.Context) (string, error)            { return "m", nil }
func (fixedEmbedder) Embed(context.Context, string) ([]float32, error) { return []float32{1, 0}, nil }

type allDuplicates struct{ prompts int }

func (l *allDuplicates) Generate(_ context.Context, p string) (string, error) {
	l.prompts++
	n := strings.Count(p, "\nPair ")
	var items []string
	for i := 1; i <= n; i++ {
		items = append(items, fmt.Sprintf(`{"pair": %d, "relation": "complements", "confidence": 0.8, "reason": "ok"}`, i))
	}
	return "[" + strings.Join(items, ",") + "]", nil
}

func TestLinkThroughTheStoresFollowsMergedEntitiesAcrossLanguages(t *testing.T) {
	ctx := context.Background()
	drv := newDriver(t)
	for _, s := range []string{"place/germany", "place/allemagne", "place/peru"} {
		entity(t, drv, s)
	}
	if err := drv.Entities().Merge(ctx, "place/allemagne", "place/germany", storage.MergeFold); err != nil {
		t.Fatal(err)
	}
	object(t, drv, "en", 0, spec{"Germany has 16 states", "Germany has 16 states.", "en", "2020", "place/germany"})
	object(t, drv, "pe", 1, spec{"Peru has a coast", "Peru has a coast.", "en", "2020", "place/peru"})
	fr := object(t, drv, "fr", 2, spec{"L'Allemagne compte 16 Lander", "L'Allemagne compte 16 Lander.", "fr", "2021", "place/allemagne"})

	src := claimlink.NewStoreSource(drv)
	llm := &allDuplicates{}
	res, err := claimlink.Link(ctx, claimlink.Deps{Source: src, Embedder: fixedEmbedder{}, LLM: llm, Model: "m"}, claimlink.Config{}, fr)
	if err != nil {
		t.Fatalf("Link: %v", err)
	}
	if res.Judged != 1 || res.Links["complements"] != 1 {
		t.Fatalf("result %+v: want the one pair about the canonical entity (the peru claim shares none)", res)
	}
	es, err := drv.Edges().ListFrom(ctx, storage.NodeTypeClaim, "en/claim/0")
	if err != nil || len(es) != 1 || es[0].ToID != "fr/claim/0" || es[0].EdgeType != "complements" {
		t.Fatalf("stored edges %+v, %v", es, err)
	}
	if es[0].Metadata[claimlink.MetaDetectedBy] != claimlink.DetectedBy || es[0].Metadata[claimlink.MetaModel] != "m" {
		t.Errorf("provenance: %v", es[0].Metadata)
	}
	// Judged once: a second run asks nothing.
	if res, err = claimlink.Link(ctx, claimlink.Deps{Source: claimlink.NewStoreSource(drv), Embedder: fixedEmbedder{}, LLM: llm, Model: "m"}, claimlink.Config{}, fr); err != nil || res.Calls != 0 || llm.prompts != 1 {
		t.Errorf("second run: %+v, %v, %d prompts", res, err, llm.prompts)
	}
}

func TestReconcileRepointsByStableKeyAndDropsTheRest(t *testing.T) {
	ctx := context.Background()
	drv := newDriver(t)
	entity(t, drv, "place/germany")
	object(t, drv, "en", 0,
		spec{"alpha", "Alpha is stated here.", "en", "2020", "place/germany"},
		spec{"beta", "Beta is stated here.", "en", "2020", "place/germany"})
	edge := func(id, from, to, k1, k2 string) *storage.Edge {
		return &storage.Edge{ID: id, FromType: "claim", FromID: from, ToType: "claim", ToID: to, EdgeType: "complements", Weight: 1, CreatedAt: t0,
			Metadata: map[string]any{claimlink.MetaKeys: []any{k1, k2}}}
	}
	for _, e := range []*storage.Edge{
		edge("keep", "en/claim/0", "z/claim/0", "alpha", "zk"),
		edge("move", "en/claim/1", "z/claim/1", "beta", "zk2"),
		edge("gone", "z/claim/2", "en/claim/9", "zk3", "removed"),
	} {
		if err := drv.Edges().Create(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	// The object is re-derived: beta is now claim 0, alpha claim 1, removed is gone.
	re := object2(t, "en", spec{"beta", "Beta is stated here.", "en", "2020", "place/germany"}, spec{"alpha", "Alpha is stated here.", "en", "2020", "place/germany"})
	res, err := claimlink.Reconcile(ctx, drv.Edges(), re)
	if err != nil {
		t.Fatal(err)
	}
	if res.Repointed != 2 || res.Deleted != 1 {
		t.Errorf("reconcile = %+v, want 2 re-pointed and 1 deleted", res)
	}
	got, _ := drv.Edges().(storage.ClaimEdgeStore).ClaimEdges(ctx, "en")
	var ends []string
	for _, e := range got {
		ends = append(ends, e.FromID+">"+e.ToID)
	}
	slices.Sort(ends)
	if want := []string{"en/claim/0>z/claim/1", "en/claim/1>z/claim/0"}; !slices.Equal(ends, want) {
		t.Errorf("edges after reconcile = %v, want %v", ends, want)
	}
}

// object2 is an in-memory object with claims, not stored.
func object2(t *testing.T, id string, specs ...spec) *storage.KnowledgeObject {
	t.Helper()
	g := &storage.ObjectGraph{Stamped: true}
	for i, s := range specs {
		nid := storage.NewNodeID(id, storage.NodeTypeClaim, i)
		g.Nodes = append(g.Nodes, storage.GraphNode{ID: nid, NodeType: storage.NodeTypeClaim, Label: s.prop, Content: s.quote,
			Metadata: map[string]any{storage.ClaimMetaStableKey: s.prop, storage.ClaimMetaLang: s.lang}})
	}
	return &storage.KnowledgeObject{ID: id, Graph: g}
}
