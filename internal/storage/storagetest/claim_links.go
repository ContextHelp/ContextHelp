package storagetest

import (
	"context"
	"slices"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// claimEdge is a link between two claim nodes.
func claimEdge(id, from, typ, to string) *storage.Edge {
	return &storage.Edge{
		ID: id, FromType: storage.NodeTypeClaim, FromID: from, ToType: storage.NodeTypeClaim, ToID: to,
		EdgeType: typ, Weight: 1, Metadata: map[string]any{"reason": "r-" + id}, CreatedAt: fixtureTime(),
	}
}

func claimRefIDs(refs []storage.ClaimRef) []string {
	ids := make([]string, 0, len(refs))
	for _, r := range refs {
		ids = append(ids, r.ClaimID)
	}
	slices.Sort(ids)
	return ids
}

type claimLinkEnv struct {
	drv   storage.StorageDriver
	edges storage.EdgeStore
	cs    storage.ClaimCandidateStore
	ces   storage.ClaimEdgeStore
}

// ClaimLinkConformance runs the claim-link storage contract (ADR-087
// section 3) against an initialized driver: claims are found by canonical
// entity across merged names, claim edges are listed by object, a claim
// edge is visible to a viewer only with both objects, and deleting an
// object deletes the edges of its claims.
func ClaimLinkConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	for _, slug := range []string{"place/germany", "place/allemagne", "thing/other"} {
		labelEntity(t, drv, slug, slug, "place", nil, fixtureTime(), "")
	}
	if err := drv.Entities().Merge(ctx, "place/allemagne", "place/germany", storage.MergeFold); err != nil {
		t.Fatalf("Merge: %v", err)
	}
	for _, o := range []*storage.KnowledgeObject{
		claimObject("cl-en", []string{claimQuoteA}, []string{"place/germany"}),
		claimObject("cl-fr", []string{claimQuoteA, claimQuoteB}, []string{"place/allemagne", "thing/other"}),
		claimObject("cl-other", []string{claimQuoteB}, []string{"thing/other"}),
	} {
		if err := drv.Objects().Create(ctx, o); err != nil {
			t.Fatalf("Create %s: %v", o.ID, err)
		}
	}
	cs, ok := drv.Objects().(storage.ClaimCandidateStore)
	if !ok {
		t.Fatalf("%T is no ClaimCandidateStore", drv.Objects())
	}
	ces, ok := drv.Edges().(storage.ClaimEdgeStore)
	if !ok {
		t.Fatalf("%T is no ClaimEdgeStore", drv.Edges())
	}
	e := &claimLinkEnv{drv: drv, edges: drv.Edges(), cs: cs, ces: ces}
	t.Run("claims found by canonical entity", e.byCanonicalEntity)
	t.Run("a viewer-scoped store refuses", e.scopedRefuses)
	for _, ed := range []*storage.Edge{
		claimEdge("ce-1", "cl-en/claim/0", "duplicates", "cl-fr/claim/0"),
		claimEdge("ce-2", "cl-en/claim/0", "contradicts", "cl-other/claim/0"),
		claimEdge("ce-3", "cl-other/claim/0", "contradicted-by", "cl-en/claim/0"),
	} {
		if err := e.edges.Create(ctx, ed); err != nil {
			t.Fatalf("Create %s: %v", ed.ID, err)
		}
	}
	t.Run("claim edges listed by object", e.listedByObject)
	t.Run("a claim edge is visible with both objects", e.visibleWithBothObjects)
	t.Run("deleting an object deletes the edges of its claims", e.deletedWithObject)
}

func claimEdgeIDs(es []*storage.Edge) []string {
	ids := make([]string, 0, len(es))
	for _, e := range es {
		ids = append(ids, e.ID)
	}
	slices.Sort(ids)
	return ids
}

func (e *claimLinkEnv) byCanonicalEntity(t *testing.T) {
	ctx := context.Background()
	got, err := e.cs.ClaimsByEntity(ctx, []string{"place/germany"}, "cl-en", 10)
	if err != nil {
		t.Fatal(err)
	}
	// cl-fr claim 0 names the merged-away slug; claim 1 is about thing/other.
	if want := []string{"cl-fr/claim/0"}; !slices.Equal(claimRefIDs(got), want) {
		t.Errorf("ClaimsByEntity = %v, want %v", claimRefIDs(got), want)
	}
	got, _ = e.cs.ClaimsByEntity(ctx, []string{"thing/other"}, "cl-other", 10)
	if want := []string{"cl-fr/claim/1"}; !slices.Equal(claimRefIDs(got), want) {
		t.Errorf("thing/other claims = %v, want %v", claimRefIDs(got), want)
	}
	if got, _ = e.cs.ClaimsByEntity(ctx, []string{"place/germany", "thing/other"}, "cl-en", 1); len(got) != 1 {
		t.Errorf("limit 1 returned %d claims", len(got))
	}
	if got, err = e.cs.ClaimsByEntity(ctx, nil, "cl-en", 10); err != nil || len(got) != 0 {
		t.Errorf("no entities returned %v, %v", got, err)
	}
}

func (e *claimLinkEnv) scopedRefuses(t *testing.T) {
	sc, ok := e.drv.Objects().(storage.ObjectScoper)
	if !ok {
		t.Skip("driver binds no scope")
	}
	scoped, ok := sc.Scoped(storage.Scope{SQL: "(1 = 1)"}).(storage.ClaimCandidateStore)
	if !ok {
		t.Skip("the scoped store is no ClaimCandidateStore")
	}
	if _, err := scoped.ClaimsByEntity(context.Background(), []string{"place/germany"}, "cl-en", 10); err == nil {
		t.Error("a scoped store answered a system query")
	}
}

func (e *claimLinkEnv) listedByObject(t *testing.T) {
	ctx := context.Background()
	for obj, want := range map[string][]string{
		"cl-en": {"ce-1", "ce-2", "ce-3"}, "cl-fr": {"ce-1"}, "cl-other": {"ce-2", "ce-3"}, "nobody": {},
	} {
		got, err := e.ces.ClaimEdges(ctx, obj)
		if err != nil || !slices.Equal(claimEdgeIDs(got), want) {
			t.Errorf("ClaimEdges(%s) = %v, %v; want %v", obj, claimEdgeIDs(got), err, want)
		}
	}
	got, _ := e.ces.ClaimEdges(ctx, "cl-fr")
	if len(got) != 1 || got[0].Metadata["reason"] != "r-ce-1" {
		t.Errorf("claim edge metadata did not round-trip: %+v", got)
	}
	if from, _ := e.edges.ListFrom(ctx, storage.NodeTypeClaim, "cl-en/claim/0"); len(from) != 2 {
		t.Errorf("ListFrom claim node = %d edges, want 2", len(from))
	}
}

func (e *claimLinkEnv) visibleWithBothObjects(t *testing.T) {
	ctx := context.Background()
	sc, ok := e.edges.(storage.EdgeScoper)
	if !ok {
		t.Skip("driver binds no scope")
	}
	cases := []struct {
		name string
		sql  string
		args []any
		want []string
	}{
		{"neither object", "(1 = 0)", nil, []string{}},
		{"one end", "id = ?", []any{"cl-en"}, []string{}},
		{"both ends", "id IN (?, ?)", []any{"cl-en", "cl-fr"}, []string{"ce-1"}},
	}
	for _, c := range cases {
		scopedEdges := sc.Scoped(storage.Scope{SQL: c.sql, Args: c.args})
		scoped, ok := scopedEdges.(storage.ClaimEdgeStore)
		if !ok {
			t.Skip("the scoped edge store is no ClaimEdgeStore")
		}
		got, err := scoped.ClaimEdges(ctx, "cl-en")
		if err != nil || !slices.Equal(claimEdgeIDs(got), c.want) {
			t.Errorf("%s: ClaimEdges = %v, %v; want %v", c.name, claimEdgeIDs(got), err, c.want)
		}
		from, err := scopedEdges.ListFrom(ctx, storage.NodeTypeClaim, "cl-en/claim/0")
		if err != nil || !slices.Equal(claimEdgeIDs(from), c.want) {
			t.Errorf("%s: ListFrom = %v, %v; want %v", c.name, claimEdgeIDs(from), err, c.want)
		}
	}
}

func (e *claimLinkEnv) deletedWithObject(t *testing.T) {
	ctx := context.Background()
	if err := e.edges.DeleteByObject(ctx, "cl-other"); err != nil {
		t.Fatalf("DeleteByObject: %v", err)
	}
	got, _ := e.ces.ClaimEdges(ctx, "cl-en")
	if want := []string{"ce-1"}; !slices.Equal(claimEdgeIDs(got), want) {
		t.Errorf("claim edges after delete = %v, want %v", claimEdgeIDs(got), want)
	}
	if err := e.edges.DeleteByObject(ctx, "cl-fr"); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.ces.ClaimEdges(ctx, "cl-en"); len(got) != 0 {
		t.Errorf("claim edges left after both deletes: %v", claimEdgeIDs(got))
	}
}
