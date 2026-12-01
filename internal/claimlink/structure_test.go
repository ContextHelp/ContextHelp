package claimlink

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// vecEmbedder gives a proposition the vector its first word names, so a
// test sets the cosine of two claims by choosing their first words.
type vecEmbedder struct{ vecs map[string][]float32 }

func (e *vecEmbedder) Model(context.Context) (string, error) { return "vec-embed", nil }
func (e *vecEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	word, _, _ := strings.Cut(text, " ")
	if v, ok := e.vecs[word]; ok {
		return v, nil
	}
	return []float32{1, 0}, nil
}

// axes: "a" is the claim of the object; "hi" is 0.8 alike, "mid" 0.6,
// "low" 0.4, "far" 0.
func axisEmbedder() *vecEmbedder {
	return &vecEmbedder{vecs: map[string][]float32{
		"a": {1, 0}, "hi": {0.8, 0.6}, "mid": {0.6, 0.8}, "low": {0.4, 0.9165151}, "far": {0, 1},
	}}
}

func linkWith(t *testing.T, cfg Config, a storage.Claim, others ...storage.Claim) (*fakeSource, *scriptedLLM, Result) {
	t.Helper()
	src := &fakeSource{candidates: map[string][]storage.Claim{a.ID: others}}
	llm := &scriptedLLM{answer: func(string) string { return "unrelated" }}
	d := deps(src, llm)
	d.Embedder = axisEmbedder()
	res, err := Link(context.Background(), d, cfg, objectOf(a))
	if err != nil {
		t.Fatalf("Link: %v", err)
	}
	return src, llm, res
}

func TestSameMeasurementWithOtherValuesIsCandidateBelowMinCosine(t *testing.T) {
	a := claim("fr", 0, "fr", "a budget de la passerelle", "Le conseil a voté un budget de 4,2 millions d'euros.", "")
	for _, c := range []struct {
		name  string
		other storage.Claim
		want  int
	}{
		{"same kind, other value, alike enough", claim("en", 0, "en", "mid budget rises", "After the review the budget rises to 5.1 million euros.", ""), 1},
		{"same kind, same value", claim("en", 1, "en", "mid budget voted", "The council voted a budget of 4.2 million euros.", ""), 0},
		{"other kind", claim("en", 2, "en", "mid length", "The bridge is 86 meters long.", ""), 0},
		{"no figure", claim("en", 3, "en", "mid bridge", "The bridge is pretty.", ""), 0},
		{"too far for a structural pair", claim("en", 4, "en", "low budget rises", "After the review the budget rises to 5.1 million euros.", ""), 0},
	} {
		_, _, res := linkWith(t, Config{MinCosine: 0.75}, a, c.other)
		if res.Candidates != c.want {
			t.Errorf("%s: candidates = %d, want %d", c.name, res.Candidates, c.want)
		}
	}
}

func TestStructureIsOffWhenItsFloorIsNotBelowMinCosine(t *testing.T) {
	a := claim("fr", 0, "fr", "a budget", "Budget de 4,2 millions d'euros.", "")
	o := claim("en", 0, "en", "mid budget", "Budget of 5.1 million euros.", "")
	if _, _, res := linkWith(t, Config{MinCosine: 0.75, StructureMinCosine: 0.75}, a, o); res.Candidates != 0 {
		t.Errorf("floor = min_cosine: candidates = %d, want 0", res.Candidates)
	}
	if _, _, res := linkWith(t, Config{MinCosine: 0.75, StructureMinCosine: 0.55}, a, o); res.Candidates != 1 {
		t.Errorf("floor 0.55: candidates = %d, want 1", res.Candidates)
	}
	// a floor over the pair's cosine keeps the pair out
	if _, _, res := linkWith(t, Config{MinCosine: 0.75, StructureMinCosine: 0.65}, a, o); res.Candidates != 0 {
		t.Errorf("floor 0.65: candidates = %d, want 0", res.Candidates)
	}
}

func TestStructuralPairsComeAfterCosinePairsInTheTopK(t *testing.T) {
	a := claim("fr", 0, "fr", "a budget", "Budget de 4,2 millions d'euros.", "")
	structural := claim("en", 0, "en", "mid budget", "Budget of 5.1 million euros.", "")
	close := claim("en", 1, "en", "hi budget text", "The budget is discussed at length.", "")
	_, llm, res := linkWith(t, Config{MinCosine: 0.75, StructureMinCosine: 0.5, TopK: 1}, a, structural, close)
	if res.Candidates != 1 {
		t.Fatalf("candidates = %d, want 1 (top_k)", res.Candidates)
	}
	// "hi" is 0.8 alike: it is over min_cosine and takes the place
	if !strings.Contains(llm.prompts[0], "hi budget text") {
		t.Errorf("the cosine pair should win the slot:\n%s", llm.prompts[0])
	}
	_, _, res = linkWith(t, Config{MinCosine: 0.75, StructureMinCosine: 0.5, TopK: 2}, a, structural, close)
	if res.Candidates != 2 {
		t.Errorf("both fit in top_k 2, candidates = %d", res.Candidates)
	}
}

func TestCountOfTheSameNounIsAStructuralMatch(t *testing.T) {
	a := claim("en", 0, "en", "a trains", "More than 14,000 trains are operated daily.", "")
	same := claim("fr", 0, "fr", "mid trains", "La SNCF fait circuler 15 000 trains commerciaux.", "")
	other := claim("fr", 1, "fr", "mid voyageurs", "Elle achemine 5 millions de voyageurs.", "")
	function := claim("fr", 2, "fr", "mid mots", "Il y en a 3 des leurs.", "")
	_, _, res := linkWith(t, Config{MinCosine: 0.75}, a, same, other, function)
	if res.Candidates != 1 {
		t.Errorf("candidates = %d, want only the trains", res.Candidates)
	}
}

func TestStructuralPairKeepsItsBasisInTheEdge(t *testing.T) {
	a := claim("fr", 0, "fr", "a budget", "Budget de 4,2 millions d'euros.", "2025-03")
	o := claim("en", 0, "en", "mid budget", "Budget of 5.1 million euros.", "2025-09")
	src := &fakeSource{candidates: map[string][]storage.Claim{a.ID: {o}}}
	llm := &scriptedLLM{answer: func(string) string { return "supersedes" }}
	d := deps(src, llm)
	d.Embedder = axisEmbedder()
	if _, err := Link(context.Background(), d, Config{MinCosine: 0.75}, objectOf(a)); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, e := range src.edges {
		if e.EdgeType == "supersedes" {
			found = true
			if got, _ := e.Metadata[MetaAdmittedBy].(string); got != "structure:money" {
				t.Errorf("admitted_by = %q, want structure:money", got)
			}
		}
	}
	if !found {
		t.Error("no supersedes edge")
	}
	// a pair over min_cosine says cosine
	o2 := claim("en", 1, "en", "hi budget", "Budget rises to 5.1 million euros.", "2025-09")
	src2 := &fakeSource{candidates: map[string][]storage.Claim{a.ID: {o2}}}
	d.Source = src2
	if _, err := Link(context.Background(), d, Config{MinCosine: 0.75}, objectOf(a)); err != nil {
		t.Fatal(err)
	}
	if got, _ := src2.edges[0].Metadata[MetaAdmittedBy].(string); got != "cosine" {
		t.Errorf("admitted_by = %q, want cosine", got)
	}
}

func TestStructuralPairIsJudgedOnce(t *testing.T) {
	a := claim("fr", 0, "fr", "a budget", "Budget de 4,2 millions d'euros.", "")
	o := claim("en", 0, "en", "mid budget", "Budget of 5.1 million euros.", "")
	src := &fakeSource{candidates: map[string][]storage.Claim{a.ID: {o}}}
	llm := &scriptedLLM{answer: func(string) string { return "unrelated" }}
	d := deps(src, llm)
	d.Embedder = axisEmbedder()
	for range 2 {
		if _, err := Link(context.Background(), d, Config{MinCosine: 0.75}, objectOf(a)); err != nil {
			t.Fatal(err)
		}
	}
	if len(llm.prompts) != 1 {
		t.Errorf("model calls = %d, want 1: the second run finds the pair judged", len(llm.prompts))
	}
}

func TestStructureHonoursCrossLanguageOnly(t *testing.T) {
	a := claim("fr", 0, "fr", "a budget", "Budget de 4,2 millions d'euros.", "")
	sameLang := claim("fr2", 0, "fr", "mid budget", "Budget de 5,1 millions d'euros.", "")
	other := claim("en", 0, "en", "mid budget", "Budget of 5.1 million euros.", "")
	_, _, res := linkWith(t, Config{MinCosine: 0.75, CrossLanguageOnly: true}, a, sameLang, other)
	if res.Candidates != 1 {
		t.Errorf("candidates = %d, want the English claim only", res.Candidates)
	}
}

func TestQuoteCosineCountsWhenThePropositionsAreFar(t *testing.T) {
	// propositions are terse and far apart; the quotes the claims rest on
	// are alike
	a := claim("fr", 0, "fr", "a livraison prevue", "hi", "")
	o := claim("en", 0, "en", "far completion moved", "hi", "")
	if _, _, res := linkWith(t, Config{MinCosine: 0.75}, a, o); res.Candidates != 0 {
		t.Errorf("without quote cosine candidates = %d, want 0", res.Candidates)
	}
	if _, _, res := linkWith(t, Config{MinCosine: 0.75, QuoteCosine: true}, a, o); res.Candidates != 1 {
		t.Errorf("with quote cosine candidates = %d, want 1", res.Candidates)
	}
}

func TestSharedMeasuresNamesWhatTwoClaimsCompare(t *testing.T) {
	cases := []struct {
		name string
		a, b string
		want []string
	}{
		{"money", "Budget 4,2 millions d'euros", "Budget 5.1 million euros", []string{"money"}},
		{"date is not compared, money is", "Livraison en mars 2026, 4 millions d'euros", "Completion in June 2026, 5 million euros", []string{"money"}},
		{"same dates", "ouvert le 12 juin 2026", "opened 12 June 2026", nil},
		{"dates alone do not admit: they differ between any two events", "La livraison est prévue en mars 2026", "Completion moves from March 2026 to June 2026", nil},
		{"count noun", "14,000 trains daily", "15 000 trains commerciaux", []string{"count:train"}},
		{"year only", "In 1889 it opened", "In 1900 it closed", nil},
		{"kinds differ", "86 meters", "5 million euros", nil},
	}
	for _, c := range cases {
		got := SharedMeasures(storage.Claim{Quote: c.a}, storage.Claim{Quote: c.b})
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: SharedMeasures = %v, want %v", c.name, got, c.want)
		}
	}
}
