package claimlink

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/graph"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// fakeSource keeps claims and edges in memory.
type fakeSource struct {
	mu         sync.Mutex
	candidates map[string][]storage.Claim // by claim ID
	edges      []*storage.Edge
}

func (s *fakeSource) Candidates(_ context.Context, c storage.Claim, limit int) ([]storage.Claim, error) {
	out := s.candidates[c.ID]
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *fakeSource) Judged(_ context.Context, id string) (map[string]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := map[string]bool{}
	for _, e := range s.edges {
		switch id {
		case e.FromID:
			m[e.ToID] = true
		case e.ToID:
			m[e.FromID] = true
		}
	}
	return m, nil
}

func (s *fakeSource) Save(_ context.Context, edges []*storage.Edge) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.edges = append(s.edges, edges...)
	return nil
}

// links are the stored edges of a link type, forward ones only.
func (s *fakeSource) links(typ string) []*storage.Edge {
	var out []*storage.Edge
	for _, e := range s.edges {
		if e.EdgeType == typ {
			out = append(out, e)
		}
	}
	return out
}

// textEmbedder gives a proposition a vector from its first word, so
// claims that open with the same word are alike and others are not.
type textEmbedder struct{ calls int }

func (e *textEmbedder) Model(context.Context) (string, error) { return "fake-embed", nil }
func (e *textEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	e.calls++
	word, _, _ := strings.Cut(text, " ")
	if word == "far" {
		return []float32{0, 1}, nil
	}
	return []float32{1, 0.1}, nil
}

// scriptedLLM answers each numbered pair from a function of its text.
type scriptedLLM struct {
	prompts []string
	answer  func(pair string) string
	err     error
	block   bool
}

func (l *scriptedLLM) Generate(ctx context.Context, prompt string) (string, error) {
	l.prompts = append(l.prompts, prompt)
	if l.block {
		<-ctx.Done()
		return "", ctx.Err()
	}
	if l.err != nil {
		return "", l.err
	}
	var items []string
	for i, block := range strings.Split(prompt, "\nPair ")[1:] {
		items = append(items, fmt.Sprintf(`{"pair": %d, "relation": %q, "confidence": 0.9, "reason": "r"}`, i+1, l.answer(block)))
	}
	return "[" + strings.Join(items, ",") + "]", nil
}

func claim(obj string, n int, lang, prop, quote, asOf string) storage.Claim {
	return storage.Claim{
		ID: fmt.Sprintf("%s/claim/%d", obj, n), ObjectID: obj, Proposition: prop, Quote: quote,
		Lang: lang, AsOf: asOf, StableKey: fmt.Sprintf("k-%s-%d", obj, n),
	}
}

func objectOf(cs ...storage.Claim) *storage.KnowledgeObject {
	g := &storage.ObjectGraph{}
	for i, c := range cs {
		g.Nodes = append(g.Nodes, storage.GraphNode{
			ID: c.ID, NodeType: storage.NodeTypeClaim, Label: c.Proposition, Content: c.Quote, Order: i,
			Metadata: map[string]any{
				storage.ClaimMetaLang: c.Lang, storage.ClaimMetaAsOf: c.AsOf, storage.ClaimMetaAsOfBasis: c.AsOfBasis, storage.ClaimMetaStableKey: c.StableKey,
			},
		})
	}
	return &storage.KnowledgeObject{ID: cs[0].ObjectID, Graph: g}
}

func deps(src Source, llm Generator) Deps {
	return Deps{Source: src, Embedder: &textEmbedder{}, LLM: llm, Model: "fake-llm",
		Now: func() time.Time { return time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC) }}
}

// seeded is the object under link and the claims it meets: a French
// original against English claims that duplicate, complement, update and
// contradict it.
func seeded() (*storage.KnowledgeObject, *fakeSource) {
	fr := []storage.Claim{
		claim("fr", 0, "fr", "Tour Eiffel ouverte en 1889", "La tour Eiffel a ouvert en 1889.", "1889"),
		claim("fr", 1, "fr", "Tour Eiffel mesure 330 meters", "La tour Eiffel mesure 330 meters.", "2024"),
		claim("fr", 2, "fr", "Tour Eiffel accueille des visiteurs", "Elle accueille sept millions de visiteurs.", "2019"),
		claim("fr", 3, "fr", "Tour Eiffel peinte en brun", "La tour est peinte en brun.", "2024-03"),
	}
	en := []storage.Claim{
		claim("en", 0, "en", "Tower opened in 1889", "The tower opened in 1889.", "1889"),
		claim("en", 1, "en", "Tower is 324 meters tall", "The tower is 324 meters tall.", "2024"),
		claim("en", 2, "en", "Tower now welcomes nine million visitors", "It now welcomes nine million visitors.", "2023"),
		claim("en", 3, "en", "Tower was designed by Gustave Eiffel's firm", "The firm designed it.", "1887"),
	}
	src := &fakeSource{candidates: map[string][]storage.Claim{
		fr[0].ID: {en[0]}, fr[1].ID: {en[1]}, fr[2].ID: {en[2]}, fr[3].ID: {en[3]},
	}}
	return objectOf(fr...), src
}

func relationOf(pair string) string {
	switch {
	case strings.Contains(pair, "opened in 1889"):
		return "duplicates"
	case strings.Contains(pair, "324 meters"):
		return "duplicates" // code must turn it into a contradiction: 330 vs 324
	case strings.Contains(pair, "nine million"):
		return "supersedes"
	case strings.Contains(pair, "designed"):
		return "complements"
	}
	return "unrelated"
}

func oneEdge(t *testing.T, src *fakeSource, typ string) *storage.Edge {
	t.Helper()
	es := src.links(typ)
	if len(es) != 1 {
		t.Fatalf("%s edges = %d, want 1", typ, len(es))
	}
	return es[0]
}

func checkProvenance(t *testing.T, e *storage.Edge) {
	t.Helper()
	if got := e.Metadata[MetaLangs]; !slices.Equal(got.([]string), []string{"en", "fr"}) {
		t.Errorf("langs = %v", got)
	}
	if e.Metadata[MetaDetectedBy] != DetectedBy || e.Metadata[MetaModel] != "fake-llm" ||
		e.Metadata[MetaConfidence] != 0.9 || e.Metadata[MetaDetectedAt] != "2026-12-01T09:00:00Z" || e.Metadata[MetaReason] != "r" {
		t.Errorf("provenance incomplete: %v", e.Metadata)
	}
}

func TestLinkTypesSeededFrenchEnglishPairs(t *testing.T) {
	obj, src := seeded()
	llm := &scriptedLLM{answer: relationOf}
	res, err := Link(context.Background(), deps(src, llm), Config{}, obj)
	if err != nil {
		t.Fatalf("Link: %v", err)
	}
	if res.Calls != 1 || res.Judged != 4 {
		t.Errorf("calls=%d judged=%d, want 1 call for 4 pairs", res.Calls, res.Judged)
	}
	dup := oneEdge(t, src, "duplicates")
	if dup.FromID != "en/claim/0" || dup.ToID != "fr/claim/0" {
		t.Errorf("duplicates edge %s -> %s: a symmetric link runs from the smaller ID", dup.FromID, dup.ToID)
	}
	checkProvenance(t, dup)
	// 330 vs 324: the model's duplicate is a contradiction.
	con := oneEdge(t, src, "contradicts")
	if con.Metadata[MetaNumberMismatch] != true || con.Metadata[MetaVerdict] != "duplicates" {
		t.Errorf("a duplicate with differing numbers must be flagged and stored as contradicts: %v", con.Metadata)
	}
	if inv := oneEdge(t, src, "contradicted-by"); inv.FromID != con.ToID || inv.ToID != con.FromID {
		t.Errorf("the inverse must run the other way: %s -> %s", inv.FromID, inv.ToID)
	}
	// 2019 against 2023: ordered, so en/2 (newer) supersedes fr/2.
	sup := oneEdge(t, src, "supersedes")
	if sup.FromID != "en/claim/2" || sup.ToID != "fr/claim/2" {
		t.Errorf("supersedes %s -> %s, want newer to older", sup.FromID, sup.ToID)
	}
	if inv := oneEdge(t, src, "superseded-by"); inv.FromID != "fr/claim/2" {
		t.Errorf("superseded-by from %s", inv.FromID)
	}
	oneEdge(t, src, "complements")
	for _, typ := range []string{"duplicates", "contradicts", "supersedes", "complements"} {
		if res.Links[typ] != 1 {
			t.Errorf("links by type = %v", res.Links)
			break
		}
	}
	for _, e := range src.edges {
		if e.FromType != storage.NodeTypeClaim || e.ToType != storage.NodeTypeClaim {
			t.Errorf("edge %s is not between claims", e.ID)
		}
		if e.EdgeType != EdgeJudged && !graph.ValidLinkType(graph.LinkType(e.EdgeType)) {
			t.Errorf("edge type %q is outside the link vocabulary", e.EdgeType)
		}
	}
}

// Mutation target: drop the order rule and this fails.
func TestSupersedesNeverWithoutOrderedDates(t *testing.T) {
	for _, c := range []struct {
		name, a, b string
	}{
		{"no date on one side", "", "2023"},
		{"no date on either", "", ""},
		{"same date", "2023-05", "2023-05"},
		{"overlapping spans", "2023", "2023-06"},
		{"unreadable date", "last spring", "2023"},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := claim("a", 0, "fr", "Le prix change", "Le prix change.", c.a)
			b := claim("b", 0, "en", "The price changes", "The price changes.", c.b)
			src := &fakeSource{candidates: map[string][]storage.Claim{a.ID: {b}}}
			llm := &scriptedLLM{answer: func(string) string { return "supersedes" }}
			if _, err := Link(context.Background(), deps(src, llm), Config{}, objectOf(a)); err != nil {
				t.Fatal(err)
			}
			if n := len(src.links("supersedes")) + len(src.links("superseded-by")); n != 0 {
				t.Fatalf("%d supersedes edges stored without ordered dates", n)
			}
			con := src.links("contradicts")
			if len(con) != 1 || con[0].Metadata[MetaOrderUnknown] != true {
				t.Fatalf("want one contradicts with order_unknown, got %v", src.edges)
			}
		})
	}
}

// A date that is the capture time orders nothing: the system saw the two
// statements on those days, they did not hold on them.
func TestCaptureDatesOrderNothing(t *testing.T) {
	a := claim("a", 0, "fr", "Le prix change", "Le prix change.", "2026-12-01")
	b := claim("b", 0, "en", "The price changes", "The price changes.", "2023")
	a.AsOfBasis, b.AsOfBasis = storage.ClaimBasisCapture, storage.ClaimBasisExplicit
	src := &fakeSource{candidates: map[string][]storage.Claim{a.ID: {b}}}
	llm := &scriptedLLM{answer: func(string) string { return "supersedes" }}
	if _, err := Link(context.Background(), deps(src, llm), Config{}, objectOf(a)); err != nil {
		t.Fatal(err)
	}
	if n := len(src.links("supersedes")); n != 0 {
		t.Fatalf("%d supersedes edges stored from a capture date", n)
	}
	if con := src.links("contradicts"); len(con) != 1 || con[0].Metadata[MetaOrderUnknown] != true {
		t.Fatalf("want contradicts with order_unknown, got %v", src.edges)
	}
	if got := Prompt([]Pair{{A: a, B: b}}); strings.Contains(got, "2026-12-01") {
		t.Errorf("a capture date must not be shown to the model:\n%s", got)
	}
}

func TestOrder(t *testing.T) {
	for _, c := range []struct {
		a, b string
		dir  int
		ok   bool
	}{
		{"2019", "2023", 1, true},
		{"2023-12-31", "2019", -1, true},
		{"2023-05", "2023-06", 1, true},
		{"2023-05", "2023-05-15", 0, false},
		{"2023", "2023", 0, false},
		{"", "2023", 0, false},
		{"2023-13", "2024", 0, false},
	} {
		if dir, ok := Order(c.a, c.b); dir != c.dir || ok != c.ok {
			t.Errorf("Order(%q, %q) = %d, %v; want %d, %v", c.a, c.b, dir, ok, c.dir, c.ok)
		}
	}
}

func TestEachPairIsJudgedOnce(t *testing.T) {
	obj, src := seeded()
	llm := &scriptedLLM{answer: relationOf}
	d := deps(src, llm)
	if _, err := Link(context.Background(), d, Config{}, obj); err != nil {
		t.Fatal(err)
	}
	before := len(src.edges)
	res, err := Link(context.Background(), d, Config{}, obj)
	if err != nil {
		t.Fatal(err)
	}
	if res.Calls != 0 || len(llm.prompts) != 1 || len(src.edges) != before {
		t.Errorf("second run: %d calls, %d prompts, %d new edges; every pair was judged already", res.Calls, len(llm.prompts), len(src.edges)-before)
	}
	if res.Skipped != 4 {
		t.Errorf("skipped = %d, want 4", res.Skipped)
	}
}

func TestUnrelatedPairsAreRecordedNotLinked(t *testing.T) {
	obj, src := seeded()
	llm := &scriptedLLM{answer: func(string) string { return "unrelated" }}
	res, err := Link(context.Background(), deps(src, llm), Config{}, obj)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Links) != 0 || res.Unrelated != 4 {
		t.Fatalf("links=%v unrelated=%d", res.Links, res.Unrelated)
	}
	for _, e := range src.edges {
		if e.EdgeType != EdgeJudged {
			t.Errorf("an unrelated pair stored a %s edge", e.EdgeType)
		}
	}
	if _, err := Link(context.Background(), deps(src, llm), Config{}, obj); err != nil || len(llm.prompts) != 1 {
		t.Errorf("an unrelated pair was judged again: %d prompts, %v", len(llm.prompts), err)
	}
}

// many builds an object of n claims, each with perClaim candidates.
func many(n, perClaim int) (*storage.KnowledgeObject, *fakeSource) {
	var cs []storage.Claim
	src := &fakeSource{candidates: map[string][]storage.Claim{}}
	for i := 0; i < n; i++ {
		c := claim("big", i, "en", fmt.Sprintf("near claim %d", i), fmt.Sprintf("Quote %d.", i), "2024")
		cs = append(cs, c)
		for j := 0; j < perClaim; j++ {
			src.candidates[c.ID] = append(src.candidates[c.ID], claim(fmt.Sprintf("o%d", j), i, "fr", fmt.Sprintf("near other %d %d", i, j), "x", "2020"))
		}
	}
	return objectOf(cs...), src
}

func TestBoundsPairsAndCalls(t *testing.T) {
	obj, src := many(20, 8) // 160 candidate pairs
	llm := &scriptedLLM{answer: func(string) string { return "complements" }}
	res, err := Link(context.Background(), deps(src, llm), Config{}, obj)
	if err != nil {
		t.Fatal(err)
	}
	if res.Calls > 12 {
		t.Errorf("%d model calls, bound is 12", res.Calls)
	}
	if res.Judged > 120 {
		t.Errorf("%d pairs judged, bound is 120", res.Judged)
	}
	if !res.Truncated || res.PairsLeft != 160-res.Judged {
		t.Errorf("truncated=%v pairsLeft=%d judged=%d, want the cut recorded", res.Truncated, res.PairsLeft, res.Judged)
	}
	// 12 calls of 8 is the tighter bound here.
	if res.Calls != 12 || res.Judged != 96 {
		t.Errorf("calls=%d judged=%d, want 12 and 96", res.Calls, res.Judged)
	}
	// A resumed run judges what was left, and judges nothing twice.
	res2, err := Link(context.Background(), deps(src, llm), Config{}, obj)
	if err != nil {
		t.Fatal(err)
	}
	if res2.Skipped != 96 || res2.Judged != 64 || res2.Truncated {
		t.Errorf("resume: skipped=%d judged=%d truncated=%v, want 96, 64, false", res2.Skipped, res2.Judged, res2.Truncated)
	}
}

func TestBoundsAreConfigurable(t *testing.T) {
	obj, src := many(5, 8)
	llm := &scriptedLLM{answer: func(string) string { return "complements" }}
	res, err := Link(context.Background(), deps(src, llm), Config{MaxPairs: 10, Batch: 4}, obj)
	if err != nil {
		t.Fatal(err)
	}
	if res.Judged != 10 || res.Calls != 3 || !res.Truncated {
		t.Errorf("judged=%d calls=%d truncated=%v, want 10 pairs in 3 calls", res.Judged, res.Calls, res.Truncated)
	}
}

func TestTopK(t *testing.T) {
	a := claim("a", 0, "fr", "near claim", "q", "2024")
	src := &fakeSource{candidates: map[string][]storage.Claim{}}
	for j := 0; j < 12; j++ {
		src.candidates[a.ID] = append(src.candidates[a.ID], claim(fmt.Sprintf("n%d", j), 0, "en", "near same", "q", "2024"))
	}
	llm := &scriptedLLM{answer: func(string) string { return "complements" }}
	res, err := Link(context.Background(), deps(src, llm), Config{}, objectOf(a))
	if err != nil {
		t.Fatal(err)
	}
	if res.Judged != 8 {
		t.Errorf("judged %d, want the top 8 of 12 near candidates", res.Judged)
	}
}

func TestPrefilterCosine(t *testing.T) {
	a := claim("a", 0, "fr", "near claim", "q", "2024")
	src := &fakeSource{candidates: map[string][]storage.Claim{a.ID: {
		claim("n0", 0, "en", "near same", "q", "2024"),
		claim("far", 0, "en", "far away", "q", "2024"),
	}}}
	llm := &scriptedLLM{answer: func(string) string { return "complements" }}
	res, err := Link(context.Background(), deps(src, llm), Config{}, objectOf(a))
	if err != nil {
		t.Fatal(err)
	}
	if res.Judged != 1 {
		t.Errorf("judged %d, want 1: the far claim is below the prefilter cosine", res.Judged)
	}
	for _, e := range src.edges {
		if strings.HasPrefix(e.FromID, "far/") || strings.HasPrefix(e.ToID, "far/") {
			t.Error("a candidate below the prefilter cosine was judged")
		}
	}
}

func TestCrossLanguageOnly(t *testing.T) {
	obj, src := seeded()
	src.candidates["fr/claim/0"] = append(src.candidates["fr/claim/0"], claim("fr2", 0, "fr", "Tour Eiffel ouverte en 1889 aussi", "q", "1889"))
	llm := &scriptedLLM{answer: func(string) string { return "complements" }}
	res, err := Link(context.Background(), deps(src, llm), Config{CrossLanguageOnly: true}, obj)
	if err != nil {
		t.Fatal(err)
	}
	if res.Judged != 4 {
		t.Errorf("judged %d, want the 4 cross-language pairs only", res.Judged)
	}
	res, err = Link(context.Background(), deps(&fakeSource{candidates: src.candidates}, llm), Config{}, obj)
	if err != nil || res.Judged != 5 {
		t.Errorf("without the option: judged %d, %v; want 5", res.Judged, err)
	}
}

func TestACallThatNeverReturnsIsCutByTheClock(t *testing.T) {
	obj, src := seeded()
	llm := &scriptedLLM{block: true}
	start := time.Now()
	_, err := Link(context.Background(), deps(src, llm), Config{CallTimeout: 30 * time.Millisecond}, obj)
	if err == nil {
		t.Fatal("a model that never answers must fail the run")
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("run took %v: the call was not bounded", time.Since(start))
	}
	if len(src.edges) != 0 {
		t.Error("nothing was judged, nothing may be stored")
	}
	// Cancelling the context stops a run at once.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Link(ctx, deps(src, &scriptedLLM{answer: relationOf}), Config{}, obj); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled context returned %v", err)
	}
}

func TestAFailedRunKeepsWhatItJudgedAndResumes(t *testing.T) {
	obj, src := many(3, 8) // 24 pairs: 3 calls of 8
	calls := 0
	llm := &flakyLLM{inner: &scriptedLLM{answer: func(string) string { return "complements" }}, fail: func() bool { calls++; return calls == 2 || calls == 3 }}
	_, err := Link(context.Background(), deps(src, llm), Config{}, obj)
	if err == nil {
		t.Fatal("two failed calls in a row must stop the run with an error")
	}
	if len(src.links("complements")) != 8 {
		t.Errorf("the first batch was judged: %d links kept, want 8", len(src.links("complements")))
	}
	res, err := Link(context.Background(), deps(src, llm), Config{}, obj)
	if err != nil || res.Skipped != 8 || res.Judged != 16 {
		t.Errorf("resume: %+v, %v; want 8 skipped and 16 judged", res, err)
	}
}

type flakyLLM struct {
	inner *scriptedLLM
	fail  func() bool
}

func (f *flakyLLM) Generate(ctx context.Context, p string) (string, error) {
	if f.fail() {
		return "", errors.New("model down")
	}
	return f.inner.Generate(ctx, p)
}

func TestNoModelsIsAnError(t *testing.T) {
	obj, src := seeded()
	if _, err := Link(context.Background(), Deps{Source: src}, Config{}, obj); !errors.Is(err, ErrNoModel) {
		t.Errorf("Link without models = %v, want ErrNoModel", err)
	}
	if res, err := Link(context.Background(), Deps{}, Config{}, &storage.KnowledgeObject{ID: "x"}); err != nil || res.Claims != 0 {
		t.Errorf("an object without claims is a no-op: %+v, %v", res, err)
	}
}

func TestPromptNamesNumbersThatDiffer(t *testing.T) {
	p := Pair{
		A: claim("fr", 1, "fr", "Tour Eiffel mesure 330 meters", "La tour Eiffel mesure 330 meters.", "2024"),
		B: claim("en", 1, "en", "Tower is 324 meters tall", "The tower is 324 meters tall.", "2023-05"),
	}
	got := Prompt([]Pair{p})
	for _, want := range []string{"A [fr, as of 2024]:", "B [en, as of 2023-05]:", "note: the figures differ (A has 330, B has 324)"} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt lacks %q:\n%s", want, got)
		}
	}
}

func TestParseVerdicts(t *testing.T) {
	got, err := ParseVerdicts("<think>x</think>```json\n[{\"pair\":1,\"relation\":\"Duplicates\",\"confidence\":\"0.8\",\"reason\":\"same\"},{\"pair\":3,\"relation\":\"bogus\"},{\"pair\":2,\"relation\":\"complements\"}]\n```", 3)
	if err != nil {
		t.Fatal(err)
	}
	if got[0] == nil || got[0].Relation != RelDuplicates || got[0].Confidence != 0.8 || got[0].Reason != "same" {
		t.Errorf("pair 1 = %+v", got[0])
	}
	if got[1] == nil || got[1].Confidence != defaultConfidence {
		t.Errorf("pair 2 = %+v", got[1])
	}
	if got[2] != nil {
		t.Errorf("a word outside the vocabulary is not a verdict: %+v", got[2])
	}
	if _, err := ParseVerdicts("no json here", 1); err == nil {
		t.Error("a reply with no array must be an error")
	}
}
