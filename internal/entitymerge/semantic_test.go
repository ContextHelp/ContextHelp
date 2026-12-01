package entitymerge_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/entitylabel"
	"github.com/ideacrafterslabs/ctxt/internal/entitymerge"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// fakeEmbedder embeds a description by the label it starts with: a
// label listed in cosines sits at the given cosine from its concept's
// base vector, any other label is orthogonal to everything.
type fakeEmbedder struct {
	mu      sync.Mutex
	model   string
	calls   int
	cosines map[string]cosineOf
	dims    map[string]int
	fail    error
	noModel error
}

type cosineOf struct {
	concept string
	cos     float64
}

func newEmbedder(c map[string]cosineOf) *fakeEmbedder {
	return &fakeEmbedder{model: "fake@1", cosines: c, dims: map[string]int{}}
}

func (f *fakeEmbedder) Model(context.Context) (string, error) { return f.model, f.noModel }

func (f *fakeEmbedder) dim(k string) int {
	if d, ok := f.dims[k]; ok {
		return d
	}
	f.dims[k] = len(f.dims)
	return f.dims[k]
}

func (f *fakeEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.fail != nil {
		return nil, f.fail
	}
	head, _, _ := strings.Cut(text, " (")
	label := entitylabel.Norm(head)
	v := make([]float32, 256)
	if c, ok := f.cosines[label]; ok {
		v[f.dim("c:"+c.concept)] = float32(c.cos)
		if c.cos < 1 {
			v[f.dim("p:"+label)] = float32(math.Sqrt(1 - c.cos*c.cos))
		}
		return v, nil
	}
	v[f.dim("p:"+label)] = 1
	return v, nil
}

// fakeJudge answers by the pair of labels, "unsure" for any it does not
// know, and records every batch it was asked.
type fakeJudge struct {
	mu      sync.Mutex
	answers map[string]entitymerge.Verdict
	batches []int
	fail    error
}

func pairKey(a, b string) string {
	x, y := entitylabel.Norm(a), entitylabel.Norm(b)
	if y < x {
		x, y = y, x
	}
	return x + "|" + y
}

func (j *fakeJudge) Adjudicate(_ context.Context, briefs []entitymerge.Brief) ([]entitymerge.Verdict, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.batches = append(j.batches, len(briefs))
	if j.fail != nil {
		return nil, j.fail
	}
	out := make([]entitymerge.Verdict, len(briefs))
	for i, b := range briefs {
		out[i] = entitymerge.VerdictUnsure
		if v, ok := j.answers[pairKey(b.A.Label, b.B.Label)]; ok {
			out[i] = v
		}
	}
	return out, nil
}

func (j *fakeJudge) asked() int {
	n := 0
	for _, b := range j.batches {
		n += b
	}
	return n
}

type fakeEvidence map[string]entitymerge.Profile

func (f fakeEvidence) Profile(_ context.Context, e *storage.Entity, _ []storage.EntityLabel) (entitymerge.Profile, error) {
	return f[e.Slug], nil
}

// world is the FR/EN fixture set: true pairs, false friends, homonyms
// and transliteration variants, with the evidence each would have.
type world struct {
	es       storage.EntityStore
	evidence fakeEvidence
	emb      *fakeEmbedder
	judge    *fakeJudge
	// gold is the set of pairs (loser>winner) that are the same thing.
	gold []string
}

func berlin() []string { return []string{"place/berlin"} }

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{es: newStore(t), evidence: fakeEvidence{}}
	ent := func(slug, title string, hours int, langs []string, p entitymerge.Profile) {
		put(t, w.es, slug, title, nil, hours)
		p.Langs = langs
		w.evidence[slug] = p
	}
	en, fr := []string{"en"}, []string{"fr"}
	// True pairs.
	ent("place/germany", "Germany", 0, en, entitymerge.Profile{CoMentioned: berlin()})
	ent("place/allemagne", "Allemagne", 5, fr, entitymerge.Profile{CoMentioned: berlin()})
	ent("place/london", "London", 0, en, entitymerge.Profile{Figures: []string{"1666"}})
	ent("place/londres", "Londres", 5, fr, entitymerge.Profile{Figures: []string{"1666"}})
	ent("org/polytechnic-school-of-montreal", "Polytechnic School of Montreal", 0, en, entitymerge.Profile{Threads: []string{"thread:u1"}})
	ent("org/ecole-polytechnique-de-montreal", "École polytechnique de Montréal", 5, fr, entitymerge.Profile{Threads: []string{"thread:u1"}})
	ent("person/muhammad-ali", "Muhammad Ali", 0, en, entitymerge.Profile{CoMentioned: []string{"place/louisville"}, Figures: []string{"1942"}})
	ent("person/mohamed-ali", "Mohamed Ali", 5, fr, entitymerge.Profile{CoMentioned: []string{"place/louisville"}, Figures: []string{"1942"}})
	w.gold = []string{
		"place/allemagne>place/germany", "place/londres>place/london",
		"org/ecole-polytechnique-de-montreal>org/polytechnic-school-of-montreal", "person/mohamed-ali>person/muhammad-ali",
	}
	// False friends and homonyms: none may merge.
	ent("place/paris", "Paris", 0, fr, entitymerge.Profile{})
	ent("place/paris-texas", "Paris, Texas", 5, en, entitymerge.Profile{})
	ent("place/mercure", "Mercure", 0, fr, entitymerge.Profile{})
	ent("place/mercury", "Mercury", 5, en, entitymerge.Profile{})
	ent("place/georgie", "Géorgie", 0, fr, entitymerge.Profile{})
	ent("place/georgia", "Georgia", 5, en, entitymerge.Profile{})
	// Two people one signal apart: a cross-language person pair needs two.
	ent("person/ahmed-khan", "Ahmed Khan", 0, en, entitymerge.Profile{CoMentioned: []string{"org/acme"}})
	ent("person/ahmad-khan", "Ahmad Khan", 5, fr, entitymerge.Profile{CoMentioned: []string{"org/acme"}})
	// A company and a fruit named alike, identical vectors.
	ent("org/orange", "Orange", 0, fr, entitymerge.Profile{CoMentioned: berlin()})
	ent("concept/orange", "Orange", 5, fr, entitymerge.Profile{CoMentioned: berlin()})

	w.emb = newEmbedder(map[string]cosineOf{
		"germany": {"de", 1}, "allemagne": {"de", 0.93},
		"london": {"uk", 1}, "londres": {"uk", 0.91},
		"polytechnic school of montreal": {"um", 1}, "ecole polytechnique de montreal": {"um", 0.95},
		"muhammad ali": {"ali", 1}, "mohamed ali": {"ali", 0.92},
		"paris": {"paris", 1}, "paris texas": {"paris", 0.84},
		"mercure": {"hg", 1}, "mercury": {"hg", 0.93},
		"georgie": {"ge", 1}, "georgia": {"ge", 0.92},
		"ahmed khan": {"khan", 1}, "ahmad khan": {"khan", 0.97},
		"orange": {"orange", 1},
	})
	w.judge = &fakeJudge{answers: map[string]entitymerge.Verdict{
		pairKey("Germany", "Allemagne"): entitymerge.VerdictSame,
		pairKey("London", "Londres"):    entitymerge.VerdictSame,
		pairKey("Polytechnic School of Montreal", "École polytechnique de Montréal"): entitymerge.VerdictSame,
		pairKey("Muhammad Ali", "Mohamed Ali"):                                       entitymerge.VerdictSame,
		pairKey("Ahmed Khan", "Ahmad Khan"):                                          entitymerge.VerdictSame,
		// A model error: sure of a false friend. The corroboration gate holds.
		pairKey("Mercure", "Mercury"):    entitymerge.VerdictSame,
		pairKey("Géorgie", "Georgia"):    entitymerge.VerdictDifferent,
		pairKey("Paris", "Paris, Texas"): entitymerge.VerdictDifferent,
	}}
	return w
}

func (w *world) deps() entitymerge.Deps {
	return entitymerge.Deps{Store: w.es, Evidence: w.evidence, Embedder: w.emb, Adjudicator: w.judge}
}

func mergedPairs(rep entitymerge.Report) []string {
	var out []string
	for _, c := range rep.Candidates {
		if c.Status == storage.CandidateMerged {
			out = append(out, c.Loser+">"+c.Winner)
		}
	}
	slices.Sort(out)
	return out
}

func find(rep entitymerge.Report, loser string) *storage.MergeCandidate {
	for i, c := range rep.Candidates {
		if c.Loser == loser {
			return &rep.Candidates[i]
		}
	}
	return nil
}

func TestRunMergesCorroboratedConfirmedPairs(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	rep, err := entitymerge.Run(ctx, w.deps(), entitymerge.DefaultConfig(), entitymerge.Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := slices.Clone(w.gold)
	slices.Sort(want)
	if got := mergedPairs(rep); !slices.Equal(got, want) {
		t.Errorf("merged = %v, want %v", got, want)
	}
	for _, g := range w.gold {
		loser, winner, _ := strings.Cut(g, ">")
		e, _ := w.es.Get(ctx, loser)
		if e.MergedInto != winner || e.MergeMethod != string(storage.MergeSemantic) {
			t.Errorf("%s = merged into %q by %q, want %s by semantic", loser, e.MergedInto, e.MergeMethod, winner)
		}
	}
	// Reversible like every merge.
	if err := w.es.Unmerge(ctx, "place/londres"); err != nil {
		t.Errorf("unmerge: %v", err)
	}
}

func TestRunAutoMergePrecisionOnFixtures(t *testing.T) {
	w := newWorld(t)
	rep, err := entitymerge.Run(context.Background(), w.deps(), entitymerge.DefaultConfig(), entitymerge.Options{})
	if err != nil {
		t.Fatal(err)
	}
	got := mergedPairs(rep)
	tp := 0
	for _, g := range got {
		if slices.Contains(w.gold, g) {
			tp++
		}
	}
	if len(got) == 0 {
		t.Fatal("nothing merged")
	}
	precision, recall := float64(tp)/float64(len(got)), float64(tp)/float64(len(w.gold))
	t.Logf("auto-merge precision %.3f recall %.3f over %d true pairs", precision, recall, len(w.gold))
	if precision < 0.98 {
		t.Errorf("precision %.3f, want at least 0.98: merged %v", precision, got)
	}
}

func TestRunHoldsAModelErrorWithoutCorroboration(t *testing.T) {
	w := newWorld(t)
	rep, _ := entitymerge.Run(context.Background(), w.deps(), entitymerge.DefaultConfig(), entitymerge.Options{})
	c := find(rep, "place/mercury")
	if c == nil {
		c = find(rep, "place/mercure")
	}
	if c == nil || c.Status != storage.CandidatePending || c.Verdict != "same" || len(c.Signals) != 0 {
		t.Errorf("Mercure/Mercury = %+v, want pending: a verdict is not evidence by itself", c)
	}
	if !strings.Contains(c.Reason, "corroboration") {
		t.Errorf("reason = %q, want it to name the missing corroboration", c.Reason)
	}
}

func TestRunCrossLanguagePeopleNeedTwoSignals(t *testing.T) {
	w := newWorld(t)
	rep, _ := entitymerge.Run(context.Background(), w.deps(), entitymerge.DefaultConfig(), entitymerge.Options{})
	c := find(rep, "person/ahmad-khan")
	if c == nil || c.Status != storage.CandidatePending || len(c.Signals) != 1 || !c.CrossLanguage {
		t.Fatalf("Ahmed/Ahmad = %+v, want pending with one signal, cross-language", c)
	}
	if !strings.Contains(c.Reason, "2") {
		t.Errorf("reason = %q, want it to say two signals are needed", c.Reason)
	}
	// The same pair in one language needs one signal.
	w.evidence["person/ahmad-khan"] = entitymerge.Profile{CoMentioned: []string{"org/acme"}, Langs: []string{"en"}}
	rep, _ = entitymerge.Run(context.Background(), w.deps(), entitymerge.DefaultConfig(), entitymerge.Options{})
	if c := find(rep, "person/ahmad-khan"); c != nil && c.Status != storage.CandidateMerged {
		// The first run stored it pending; a pending pair is re-evaluated.
		t.Errorf("same-language pair = %+v, want merged on one signal", c)
	}
}

func TestRunNeverCrossesANamespace(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	rep, _ := entitymerge.Run(ctx, w.deps(), entitymerge.DefaultConfig(), entitymerge.Options{})
	for _, c := range rep.Candidates {
		if (c.Loser == "concept/orange" || c.Winner == "concept/orange") && (c.Loser == "org/orange" || c.Winner == "org/orange") {
			t.Errorf("a company and a fruit were paired: %+v", c)
		}
		if c.Namespace != strings.SplitN(c.Loser, "/", 2)[0] || c.Namespace != strings.SplitN(c.Winner, "/", 2)[0] {
			t.Errorf("candidate crosses a namespace: %+v", c)
		}
	}
	if e, _ := w.es.Get(ctx, "concept/orange"); e.MergedInto != "" {
		t.Errorf("concept/orange merged into %q", e.MergedInto)
	}
}

func TestRunParisFranceAndTexasNeverAutoMerge(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	// Even a model that wrongly says same, with a signal planted on both.
	w.judge.answers[pairKey("Paris", "Paris, Texas")] = entitymerge.VerdictSame
	rep, _ := entitymerge.Run(ctx, w.deps(), entitymerge.DefaultConfig(), entitymerge.Options{})
	c := find(rep, "place/paris-texas")
	if c == nil || c.Status != storage.CandidatePending || !strings.Contains(c.Reason, "below the auto threshold") {
		t.Errorf("Paris/Paris, Texas = %+v, want held below the auto threshold (cosine 0.84), never asked", c)
	}
	if e, _ := w.es.Get(ctx, "place/paris-texas"); e.MergedInto != "" {
		t.Errorf("merged: %+v", e)
	}
}

func TestRunDifferentVerdictClosesThePairForGood(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	rep, _ := entitymerge.Run(ctx, w.deps(), entitymerge.DefaultConfig(), entitymerge.Options{})
	c := find(rep, "place/georgia")
	if c == nil || c.Status != storage.CandidateDistinct || c.Verdict != "different" {
		t.Fatalf("Georgia = %+v, want distinct", c)
	}
	e, _ := w.es.Get(ctx, "place/georgia")
	if !slices.Contains(storage.DistinctFrom(e), "place/georgie") {
		t.Errorf("distinct_from = %v, want the pair recorded", storage.DistinctFrom(e))
	}
	asked := w.judge.asked()
	rep, _ = entitymerge.Run(ctx, w.deps(), entitymerge.DefaultConfig(), entitymerge.Options{})
	if find(rep, "place/georgia") != nil {
		t.Error("a pair judged different was proposed again")
	}
	if w.judge.asked() >= asked+len(w.gold)+3 {
		t.Errorf("second run asked %d more pairs", w.judge.asked()-asked)
	}
}

func TestRunWithoutAModelLeavesPairsPendingAndVisible(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	d := w.deps()
	d.Adjudicator = nil
	rep, err := entitymerge.Run(ctx, d, entitymerge.DefaultConfig(), entitymerge.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Merged != 0 || rep.Pending == 0 {
		t.Fatalf("merged %d pending %d, want nothing merged and pairs pending", rep.Merged, rep.Pending)
	}
	if len(rep.Notes) == 0 {
		t.Error("the report does not say why")
	}
	queue, _ := w.es.ListMergeCandidates(ctx, storage.MergeCandidateFilter{Status: storage.CandidatePending})
	if len(queue) != rep.Pending {
		t.Errorf("queue holds %d pending pairs, report says %d", len(queue), rep.Pending)
	}
	for _, c := range queue {
		if c.Reason == "" {
			t.Errorf("pair %s/%s has no reason", c.Loser, c.Winner)
		}
	}
	// No embedder either: only name matches remain, still no merge.
	d.Embedder = nil
	rep, err = entitymerge.Run(ctx, d, entitymerge.DefaultConfig(), entitymerge.Options{})
	if err != nil || rep.Merged != 0 {
		t.Errorf("no models: merged %d, %v", rep.Merged, err)
	}
	// A model that fails leaves the pairs pending too.
	w2 := newWorld(t)
	w2.judge.fail = errors.New("connection refused")
	rep, err = entitymerge.Run(ctx, w2.deps(), entitymerge.DefaultConfig(), entitymerge.Options{})
	if err != nil || rep.Merged != 0 || len(rep.Notes) == 0 {
		t.Errorf("failing model: merged %d notes %v err %v", rep.Merged, rep.Notes, err)
	}
	w4 := newWorld(t)
	w4.emb.noModel = errors.New("no default embedding model")
	rep, err = entitymerge.Run(ctx, w4.deps(), entitymerge.DefaultConfig(), entitymerge.Options{})
	if got := mergedPairs(rep); err != nil || !slices.Equal(got, []string{"person/mohamed-ali>person/muhammad-ali"}) || len(rep.Notes) == 0 {
		t.Errorf("no embedding model: merged %v notes %v err %v", got, rep.Notes, err)
	}
	w3 := newWorld(t)
	w3.emb.fail = errors.New("no route")
	rep, err = entitymerge.Run(ctx, w3.deps(), entitymerge.DefaultConfig(), entitymerge.Options{})
	if got := mergedPairs(rep); err != nil || !slices.Equal(got, []string{"person/mohamed-ali>person/muhammad-ali"}) || len(rep.Notes) == 0 {
		t.Errorf("failing embedder: merged %v notes %v err %v; only the name match may merge, and the report says why", got, rep.Notes, err)
	}
}

func TestRunDryRunChangesNothingAndCallsNoModel(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	rep, err := entitymerge.Run(ctx, w.deps(), entitymerge.DefaultConfig(), entitymerge.Options{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if w.emb.calls != 0 || len(w.judge.batches) != 0 {
		t.Errorf("dry run called a model: %d embeddings, %d batches", w.emb.calls, len(w.judge.batches))
	}
	if rep.Merged != 0 || rep.Embeddings == 0 || !rep.DryRun {
		t.Errorf("report = %+v, want the embeddings to do counted", rep.Plan)
	}
	if q, _ := w.es.ListMergeCandidates(ctx, storage.MergeCandidateFilter{}); len(q) != 0 {
		t.Errorf("dry run stored %d candidates", len(q))
	}
	// After a real run the vectors are cached: the next plan needs none.
	if _, err := entitymerge.Run(ctx, w.deps(), entitymerge.DefaultConfig(), entitymerge.Options{}); err != nil {
		t.Fatal(err)
	}
	calls := w.emb.calls
	rep, _ = entitymerge.Run(ctx, w.deps(), entitymerge.DefaultConfig(), entitymerge.Options{DryRun: true})
	if rep.Embeddings != 0 || w.emb.calls != calls {
		t.Errorf("second plan: %d to embed, %d new calls; the cache should answer", rep.Embeddings, w.emb.calls-calls)
	}
	if rep.ModelCalls == 0 {
		t.Log("nothing pending needs the model after the real run")
	}
}

func TestRunBatchesAtMostEightPairsPerCall(t *testing.T) {
	ctx := context.Background()
	es := newStore(t)
	ev := fakeEvidence{}
	cos := map[string]cosineOf{}
	for i := range 19 {
		a, b := strings.Repeat(string(rune('a'+i)), 5), strings.Repeat(string(rune(0x4e00+i)), 5)
		put(t, es, "k/a"+a, a, nil, 0)
		put(t, es, "k/b"+fmt.Sprint(i), b, nil, 1)
		cos[entitylabel.Norm(a)] = cosineOf{fmt.Sprint(i), 1}
		cos[entitylabel.Norm(b)] = cosineOf{fmt.Sprint(i), 0.95}
	}
	j := &fakeJudge{}
	_, err := entitymerge.Run(ctx, entitymerge.Deps{Store: es, Evidence: ev, Embedder: newEmbedder(cos), Adjudicator: j}, entitymerge.DefaultConfig(), entitymerge.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if j.asked() != 19 || len(j.batches) != 3 || slices.Max(j.batches) > 8 {
		t.Errorf("batches = %v, want 19 pairs in calls of at most 8", j.batches)
	}
}

func TestRunThresholdsAreConfigurable(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	cfg := entitymerge.Config{AutoThreshold: 0.96, ReviewThreshold: 0.80}
	rep, _ := entitymerge.Run(ctx, w.deps(), cfg, entitymerge.Options{})
	// Only cosines at 0.96 or above, and lexical matches, reach the model.
	if c := find(rep, "place/allemagne"); c == nil || c.Status != storage.CandidatePending || !strings.Contains(c.Reason, "below the auto threshold") {
		t.Errorf("Allemagne at 0.93 with auto 0.96 = %+v, want held", c)
	}
	if err := (entitymerge.Config{AutoThreshold: 0.8, ReviewThreshold: 0.9}).Validate(); err == nil {
		t.Error("a review threshold above the auto one validated")
	}
	if err := (entitymerge.Config{AutoThreshold: 1.5}).Validate(); err == nil {
		t.Error("a threshold above 1 validated")
	}
	if err := entitymerge.DefaultConfig().Validate(); err != nil {
		t.Errorf("defaults: %v", err)
	}
}

func TestRunTransliterationVariantsAreFoundByNameAlone(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	// No vectors at all: Muhammad/Mohamed share a consonant skeleton.
	d := w.deps()
	d.Embedder = nil
	rep, err := entitymerge.Run(ctx, d, entitymerge.DefaultConfig(), entitymerge.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if c := find(rep, "person/mohamed-ali"); c == nil || c.Method != "skeleton" || c.Status != storage.CandidateMerged {
		t.Errorf("Mohamed/Muhammad = %+v, want found by skeleton and merged (two signals, verdict same)", c)
	}
}

func TestRunHeldBackHomonymReachesTheModelAndIsRuledOut(t *testing.T) {
	ctx := context.Background()
	es := newStore(t)
	put(t, es, "place/paris", "Paris", nil, 0)
	put(t, es, "place/paris-tn", "Paris, Tennessee", []string{"Paris"}, 1)
	j := &fakeJudge{answers: map[string]entitymerge.Verdict{pairKey("Paris", "Paris, Tennessee"): entitymerge.VerdictDifferent}}
	rep, err := entitymerge.Run(ctx, entitymerge.Deps{Store: es, Adjudicator: j}, entitymerge.DefaultConfig(), entitymerge.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if c := find(rep, "place/paris-tn"); c == nil || c.Method != "key" || c.Status != storage.CandidateDistinct {
		t.Errorf("Paris/Paris, Tennessee = %+v, want a key candidate ruled out", c)
	}
}

func TestQueueListsPendingPairsStillOpen(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	d := w.deps()
	d.Adjudicator = nil
	rep, _ := entitymerge.Run(ctx, d, entitymerge.DefaultConfig(), entitymerge.Options{})
	q, err := entitymerge.Queue(ctx, w.es, "", storage.CandidatePending)
	if err != nil || len(q) != rep.Pending || len(q) == 0 {
		t.Fatalf("Queue = %d pairs, %v; want the %d pending", len(q), err, rep.Pending)
	}
	// An operator merges one pair by hand: its row closes as merged.
	if err := w.es.Merge(ctx, "place/londres", "place/london", storage.MergeManual); err != nil {
		t.Fatal(err)
	}
	// Another pair loses an entity to a merge elsewhere: no longer a question.
	if err := w.es.Merge(ctx, "place/mercury", "place/georgia", storage.MergeManual); err != nil {
		t.Fatal(err)
	}
	q2, _ := entitymerge.Queue(ctx, w.es, "", storage.CandidatePending)
	for _, c := range q2 {
		if c.Loser == "place/londres" || c.Loser == "place/mercury" || c.Winner == "place/mercury" {
			t.Errorf("a settled pair is still queued: %+v", c)
		}
	}
	merged, _ := entitymerge.Queue(ctx, w.es, "", storage.CandidateMerged)
	if !slices.ContainsFunc(merged, func(c storage.MergeCandidate) bool { return c.Loser == "place/londres" }) {
		t.Errorf("the hand-merged pair is not closed as merged: %v", merged)
	}
	if only, _ := entitymerge.Queue(ctx, w.es, "person", ""); len(only) == 0 || slices.ContainsFunc(only, func(c storage.MergeCandidate) bool { return c.Namespace != "person" }) {
		t.Errorf("namespace filter: %v", only)
	}
}
