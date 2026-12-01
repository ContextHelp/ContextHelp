package storage

import (
	"encoding/json"
	"slices"
	"testing"
)

func claimGraph() *ObjectGraph {
	return &ObjectGraph{
		Nodes: []GraphNode{
			{ID: "o/section/0", NodeType: NodeTypeSection, Content: "text"},
			{ID: "o/claim/0", NodeType: NodeTypeClaim, Label: "p0", Content: "éé quote",
				Metadata: map[string]any{ClaimMetaQuoteStart: 3, ClaimMetaQuoteEnd: 11, ClaimMetaLang: "fr", ClaimMetaAsOf: "2021", ClaimMetaStableKey: "k0"}},
			{ID: "o/claim/1", NodeType: NodeTypeClaim, Label: "p1", Content: "other",
				Metadata: map[string]any{ClaimMetaStableKey: "k1"}},
		},
		Edges: []GraphEdge{
			{FromID: "o/claim/0", ToID: "ctxt://entity/org/b", EdgeType: EdgeTypeReferences},
			{FromID: "o/claim/0", ToID: "ctxt://entity/org/a", EdgeType: EdgeTypeReferences},
			{FromID: "o/claim/0", ToID: "ctxt://entity/org/a", EdgeType: EdgeTypeReferences},
			{FromID: "o/claim/0", ToID: "o/section/0", EdgeType: EdgeTypeReferences},
			{FromID: "o/section/0", ToID: "o/claim/0", EdgeType: EdgeTypeContains},
		},
	}
}

func TestClaimsReadBackFromAJSONRoundTrip(t *testing.T) {
	b, _ := json.Marshal(claimGraph())
	var g ObjectGraph
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	o := &KnowledgeObject{ID: "o", Graph: &g}
	cs := o.Claims()
	if len(cs) != 2 || cs[0].ID != "o/claim/0" || cs[0].ObjectID != "o" {
		t.Fatalf("claims = %+v", cs)
	}
	// Offsets come back as JSON numbers.
	if cs[0].QuoteStart != 3 || cs[0].QuoteEnd != 11 || cs[0].Lang != "fr" || cs[0].AsOf != "2021" {
		t.Errorf("claim 0 = %+v", cs[0])
	}
	if !slices.Equal(cs[0].Entities, []string{"org/a", "org/b"}) {
		t.Errorf("entities = %v: sorted, once each, entity URIs only", cs[0].Entities)
	}
}

func TestClaimVerifyCountsCharactersNotBytes(t *testing.T) {
	src := "été: éé quote."
	c := Claim{Quote: "éé quote", QuoteStart: 5, QuoteEnd: 13}
	if !c.Verify(src) {
		t.Errorf("rune offsets 5-13 of %q must give the quote", src)
	}
	for name, bad := range map[string]Claim{
		"byte offsets":  {Quote: "éé quote", QuoteStart: 7, QuoteEnd: 17},
		"other text":    {Quote: "éé quotes", QuoteStart: 5, QuoteEnd: 13},
		"empty range":   {Quote: "", QuoteStart: 5, QuoteEnd: 5},
		"past the end":  {Quote: "x", QuoteStart: 13, QuoteEnd: 99},
		"negative":      {Quote: "x", QuoteStart: -1, QuoteEnd: 3},
		"inverted":      {Quote: "x", QuoteStart: 6, QuoteEnd: 5},
		"not a quote":   {Quote: "été", QuoteStart: 1, QuoteEnd: 4},
		"zero offsets":  {Quote: "été"},
		"quote at zero": {Quote: "été", QuoteStart: 0, QuoteEnd: 2},
	} {
		if bad.Verify(src) {
			t.Errorf("%s: verified", name)
		}
	}
}

func TestClaimIndexRowsHoldNoText(t *testing.T) {
	o := &KnowledgeObject{ID: "o", Graph: claimGraph()}
	rows := ClaimIndexRows(o)
	want := []ClaimIndexRow{
		{ClaimID: "o/claim/0", ObjectID: "o", EntitySlug: "org/a", Lang: "fr", AsOf: "2021", QuoteHash: "k0"},
		{ClaimID: "o/claim/0", ObjectID: "o", EntitySlug: "org/b", Lang: "fr", AsOf: "2021", QuoteHash: "k0"},
		{ClaimID: "o/claim/1", ObjectID: "o", EntitySlug: "", QuoteHash: "k1"},
	}
	if !slices.Equal(rows, want) {
		t.Errorf("rows = %+v, want %+v", rows, want)
	}
	if got := NodeIndexContent(o.Graph.Nodes[1]); got != "" {
		t.Errorf("node index content of a claim = %q", got)
	}
	if got := NodeIndexContent(o.Graph.Nodes[0]); got != "text" {
		t.Errorf("node index content of a section = %q", got)
	}
}
