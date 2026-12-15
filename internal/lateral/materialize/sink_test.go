package materialize

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/lateral"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/identity"
)

type keyGraph map[string]string

func (g keyGraph) FindByURL(context.Context, string) (string, error) { return "", identity.ErrNotFound }
func (g keyGraph) FindByIdentityKey(_ context.Context, k string) (string, error) {
	if id, ok := g[k]; ok {
		return id, nil
	}
	return "", identity.ErrNotFound
}

type memStore struct {
	records []map[string]any
	edges   []Edge
}

func (s *memStore) WriteRecord(_ context.Context, rec map[string]any) (string, error) {
	s.records = append(s.records, rec)
	return "cand-1", nil
}
func (s *memStore) WriteEdge(_ context.Context, e Edge) error {
	s.edges = append(s.edges, e)
	return nil
}

var author = lateral.Candidate{
	URL: "https://x.com/jack", CandidateType: "x_profile", Strategy: "XStrategy",
	IdentityKey: "x/profile/jack", Preview: map[string]any{"username": "jack"},
}

// The author is already in knowledge: only a refers_to_canonical edge,
// no candidate record. A new author becomes a probationary candidate.
func TestSink_KnownAuthorEdgeOnlyNewAuthorCandidate(t *testing.T) {
	ctx := context.Background()
	parent := lateral.CapturedEvent{ObjectID: "parent-1"}

	known := &memStore{}
	if err := NewSink(identity.NewResolver(keyGraph{"x/profile/jack": "obj-9"}), New(known)).Accept(ctx, parent, author); err != nil {
		t.Fatal(err)
	}
	if len(known.records) != 0 || len(known.edges) != 1 ||
		known.edges[0] != (Edge{From: "parent-1", To: "obj-9", Type: "refers_to_canonical"}) {
		t.Fatalf("known author wrote records=%v edges=%v", known.records, known.edges)
	}

	fresh := &memStore{}
	if err := NewSink(identity.NewResolver(keyGraph{}), New(fresh)).Accept(ctx, parent, author); err != nil {
		t.Fatal(err)
	}
	if len(fresh.records) != 1 || len(fresh.edges) != 1 || fresh.edges[0].Type != "discovered_by" {
		t.Fatalf("new author wrote records=%v edges=%v", fresh.records, fresh.edges)
	}
	meta := fresh.records[0]["metadata"].(map[string]any)
	if meta["candidate_type"] != "x_profile" || meta["strategy"] != "XStrategy" {
		t.Fatalf("record metadata %+v", meta)
	}
}

func TestSink_FilterDropsRejectedCandidates(t *testing.T) {
	st := &memStore{}
	s := NewSink(identity.NewResolver(keyGraph{}), New(st)).WithFilter(func(c lateral.Candidate) bool { return c.CandidateType == "x_profile" })
	if err := s.Accept(context.Background(), lateral.CapturedEvent{ObjectID: "p"}, lateral.Candidate{URL: "https://x.com/jack/media", CandidateType: "x_media", IdentityKey: "x/profile/jack/media"}); err != nil {
		t.Fatal(err)
	}
	if len(st.records) != 0 || len(st.edges) != 0 {
		t.Fatalf("filtered candidate written: %v %v", st.records, st.edges)
	}
	if err := s.Accept(context.Background(), lateral.CapturedEvent{ObjectID: "p"}, author); err != nil {
		t.Fatal(err)
	}
	if len(st.records) != 1 {
		t.Fatalf("kept candidate not written: %v", st.records)
	}
}
