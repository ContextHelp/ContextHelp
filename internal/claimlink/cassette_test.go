package claimlink_test

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/claimlink"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/providers/providertest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// The judging call is replayed from a cassette recorded against the local
// model on seeded French and English pairs. Replay matches the request
// body, so a change to the prompt fails here until the cassette is
// recorded again:
//
//	XRR_MODE=record XRR_OLLAMA_UPSTREAM=http://127.0.0.1:11435 \
//	  go test -tags fts5 -count=1 -run Cassette ./internal/claimlink/
//
// The model must be pulled where it records: qwen3:4b-instruct-2507-q4_K_M.
const judgeModel = "qwen3:4b-instruct-2507-q4_K_M"

// seededPairs are the pairs of the recorded batch with the relation a
// person gives, after code's rules where they apply. The recording asserts
// what the model said, not what is true: a 4B model typed the "newer
// figure" pair contradicts although the dates order it, so the check
// allows one pair in three to differ and pins only the errors that would
// be costly (a complement or an unrelated pair stored as a conflict).
var seededPairs = []struct {
	id         string
	a, b       storage.Claim
	want       string
	mustNotBe  string // a verdict that would be a costly error
	orderKnown bool
}{
	{id: "translation",
		a:    storage.Claim{ID: "fr/claim/0", ObjectID: "fr", Lang: "fr", AsOf: "2020", Proposition: "La tour Eiffel a ouvert au public en 1889.", Quote: "La tour Eiffel a ouvert au public en 1889."},
		b:    storage.Claim{ID: "en/claim/0", ObjectID: "en", Lang: "en", AsOf: "2020", Proposition: "The Eiffel Tower opened to the public in 1889.", Quote: "The Eiffel Tower opened to the public in 1889."},
		want: "duplicates"},
	{id: "adds detail",
		a:    storage.Claim{ID: "fr/claim/1", ObjectID: "fr", Lang: "fr", AsOf: "2020", Proposition: "La tour Eiffel est construite en fer puddlé.", Quote: "La tour Eiffel est construite en fer puddlé."},
		b:    storage.Claim{ID: "en/claim/1", ObjectID: "en", Lang: "en", AsOf: "2020", Proposition: "The Eiffel Tower was the tallest man-made structure in the world for several decades.", Quote: "The Eiffel Tower was the tallest man-made structure in the world for several decades."},
		want: "complements", mustNotBe: "contradicts"},
	{id: "newer figure",
		a:    storage.Claim{ID: "fr/claim/2", ObjectID: "fr", Lang: "fr", AsOf: "2019", Proposition: "La tour Eiffel accueille sept millions de visiteurs par an.", Quote: "La tour Eiffel accueille sept millions de visiteurs par an."},
		b:    storage.Claim{ID: "en/claim/2", ObjectID: "en", Lang: "en", AsOf: "2023", Proposition: "The Eiffel Tower welcomes about six million visitors a year.", Quote: "The Eiffel Tower welcomes about six million visitors a year."},
		want: "supersedes", orderKnown: true},
	{id: "height",
		a:    storage.Claim{ID: "fr/claim/3", ObjectID: "fr", Lang: "fr", AsOf: "2024", Proposition: "La tour Eiffel mesure 330 mètres de haut.", Quote: "La tour Eiffel mesure 330 mètres de haut."},
		b:    storage.Claim{ID: "en/claim/3", ObjectID: "en", Lang: "en", AsOf: "2024", Proposition: "The Eiffel Tower is 324 meters tall.", Quote: "The Eiffel Tower is 324 meters tall."},
		want: "contradicts"},
	{id: "who",
		a:    storage.Claim{ID: "fr/claim/4", ObjectID: "fr", Lang: "fr", AsOf: "2020", Proposition: "La tour Eiffel a été construite pour l'Exposition universelle de 1889.", Quote: "La tour Eiffel a été construite pour l'Exposition universelle de 1889."},
		b:    storage.Claim{ID: "en/claim/4", ObjectID: "en", Lang: "en", AsOf: "2020", Proposition: "The Eiffel Tower was built as the entrance arch to the 1889 World's Fair.", Quote: "The Eiffel Tower was built as the entrance arch to the 1889 World's Fair."},
		want: "complements"},
	{id: "unrelated",
		a:    storage.Claim{ID: "fr/claim/5", ObjectID: "fr", Lang: "fr", AsOf: "2020", Proposition: "La tour Eiffel est repeinte tous les sept ans.", Quote: "La tour Eiffel est repeinte tous les sept ans."},
		b:    storage.Claim{ID: "en/claim/5", ObjectID: "en", Lang: "en", AsOf: "2020", Proposition: "Paris hosted the 2024 Summer Olympics.", Quote: "Paris hosted the 2024 Summer Olympics."},
		want: "unrelated", mustNotBe: "contradicts"},
}

type seededSource struct {
	cands map[string][]storage.Claim
	edges []*storage.Edge
}

func (s *seededSource) Candidates(_ context.Context, c storage.Claim, _ int) ([]storage.Claim, error) {
	return s.cands[c.ID], nil
}
func (s *seededSource) Judged(context.Context, string) (map[string]bool, error) {
	return map[string]bool{}, nil
}
func (s *seededSource) Save(_ context.Context, e []*storage.Edge) error {
	s.edges = append(s.edges, e...)
	return nil
}

func TestJudgingReplaysFromACassette(t *testing.T) {
	src := &seededSource{cands: map[string][]storage.Claim{}}
	g := &storage.ObjectGraph{}
	for _, p := range seededPairs {
		src.cands[p.a.ID] = append(src.cands[p.a.ID], p.b)
		g.Nodes = append(g.Nodes, storage.GraphNode{
			ID: p.a.ID, NodeType: storage.NodeTypeClaim, Label: p.a.Proposition, Content: p.a.Quote,
			Metadata: map[string]any{storage.ClaimMetaLang: p.a.Lang, storage.ClaimMetaAsOf: p.a.AsOf, storage.ClaimMetaStableKey: p.a.ID},
		})
	}
	obj := &storage.KnowledgeObject{ID: "fr", Graph: g}
	client, calls := providertest.OllamaClient(t, "testdata/cassettes/judge")
	llm := providers.NewOllamaLLMProvider("http://127.0.0.1:11435", judgeModel).WithHTTPClient(client)
	res, err := claimlink.Link(context.Background(), claimlink.Deps{Source: src, Embedder: sameVector{}, LLM: llm, Model: judgeModel}, claimlink.Config{}, obj)
	if err != nil {
		t.Fatalf("Link: %v", err)
	}
	if n := len(calls.URLs()); n != 1 || res.Calls != 1 {
		t.Errorf("%d model calls (%d reported) for %d pairs, want 1", n, res.Calls, len(seededPairs))
	}
	got := map[string]string{} // by a's claim ID -> stored type
	for _, e := range src.edges {
		for _, p := range seededPairs {
			if e.FromID == p.a.ID || e.ToID == p.a.ID {
				if _, seen := got[p.a.ID]; !seen || e.EdgeType != "contradicted-by" && e.EdgeType != "superseded-by" {
					got[p.a.ID] = e.EdgeType
				}
			}
		}
	}
	wrong := 0
	for _, p := range seededPairs {
		typ := got[p.a.ID]
		if typ == claimlink.EdgeJudged {
			typ = "unrelated"
		}
		t.Logf("%-12s want %-11s stored %s", p.id, p.want, typ)
		if typ != p.want {
			wrong++
		}
		if p.mustNotBe != "" && typ == p.mustNotBe {
			t.Errorf("%s: stored %s, an error that must not happen", p.id, typ)
		}
		if typ == "supersedes" && !p.orderKnown {
			t.Errorf("%s: supersedes without ordered dates", p.id)
		}
	}
	if wrong > len(seededPairs)/3 {
		t.Errorf("%d of %d pairs typed differently from the expected relation", wrong, len(seededPairs))
	}
}

type sameVector struct{}

func (sameVector) Model(context.Context) (string, error)            { return "m", nil }
func (sameVector) Embed(context.Context, string) ([]float32, error) { return []float32{1, 0}, nil }
