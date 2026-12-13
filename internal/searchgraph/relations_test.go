package searchgraph

import "testing"

// A stored link and its inverse collapse to one canonical edge: the
// forward name, from the forward source. A list's contains edge and the
// item's contained-in edge are one list -> item edge, as a page's
// has-part and a capture's part-of are one capture -> page edge.
func TestCollapseLink_PairsDedupe(t *testing.T) {
	for _, c := range []struct {
		fwdFrom, fwdTo, fwd, inv string
		wantSrc, wantType        string
	}{
		{"list", "item", "contains", "contained-in", "list", "contains"},
		{"part", "page", "part-of", "has-part", "part", "part-of"},
		{"a", "b", "extends", "extended-by", "a", "extends"},
	} {
		f, ok := collapseLink(c.fwdFrom, c.fwdTo, c.fwd)
		if !ok {
			t.Fatalf("%s: not a link", c.fwd)
		}
		i, ok := collapseLink(c.fwdTo, c.fwdFrom, c.inv)
		if !ok {
			t.Fatalf("%s: not a link", c.inv)
		}
		if f != i {
			t.Errorf("%s/%s collapse apart: %+v vs %+v", c.fwd, c.inv, f, i)
		}
		if f.Source != ObjectNodePrefix+c.wantSrc || f.Relation != c.wantType {
			t.Errorf("%s: got %s %s, want %s %s", c.fwd, f.Source, f.Relation, ObjectNodePrefix+c.wantSrc, c.wantType)
		}
	}
}
