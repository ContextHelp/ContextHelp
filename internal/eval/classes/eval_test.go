package classes

import (
	"os"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/doclang"
	"github.com/ideacrafterslabs/ctxt/internal/search/ftsq"
)

func mustLoad(t *testing.T) ([]Doc, []Query) {
	t.Helper()
	docs, qs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	return docs, qs
}

func TestFixturesValid(t *testing.T) {
	docs, qs := mustLoad(t)
	for _, err := range Validate(docs, qs) {
		t.Error(err)
	}
	for _, c := range Classes {
		n := 0
		for _, q := range qs {
			if q.Class == c {
				n++
			}
		}
		if n < 3 {
			t.Errorf("class %s has %d queries, want several", c, n)
		}
	}
}

// The long-document class rests on two limits: a fact past 6,000
// characters (the generation packing cap) but inside the embedding input,
// and a fact past the embedding cut. Check the corpus honours both against
// the text the pipeline really embeds.
func TestLongDocumentFactPositions(t *testing.T) {
	docs, _ := mustLoad(t)
	r := newRig(t, docs)
	emb := r.embedded["handbook-ops"]
	if len(emb) <= embedBytes {
		t.Fatalf("handbook-ops embedding text is %d bytes, not past the %d cut", len(emb), embedBytes)
	}
	var raw string
	for _, d := range docs {
		if d.ID == "handbook-ops" {
			raw = d.Text
		}
	}
	a := strings.Index(raw, "Halvorsen coupling gasket must be tightened")
	b := strings.Index(raw, "Tamarack-9")
	if a <= 6000 || a >= embedBytes {
		t.Errorf("fact A at %d, want past 6000 and inside %d", a, embedBytes)
	}
	if b <= embedBytes {
		t.Errorf("fact B at %d, want past the %d embedding cut", b, embedBytes)
	}
	cut := emb[:embedBytes]
	if !strings.Contains(cut, "Halvorsen coupling gasket") {
		t.Error("fact A is not inside the embedded text")
	}
	if strings.Contains(cut, "Tamarack-9") {
		t.Error("fact B is inside the embedded text; it must sit past the cut")
	}
}

// Score treats an exact fused-score tie as a tie, not as a win or a loss
// for whichever object id sorts first.
func TestScoreTiesAreNeitherCreditedNorBlamed(t *testing.T) {
	q := Query{ID: "q", Expected: []string{"right"}, MustNotOutrank: []string{"decoy"}}
	for _, order := range [][]Hit{
		{{ID: "decoy", Score: 0.5, Scored: true}, {ID: "right", Score: 0.5, Scored: true}},
		{{ID: "right", Score: 0.5, Scored: true}, {ID: "decoy", Score: 0.5, Scored: true}},
	} {
		o := Score(q, Hybrid, order)
		if o.Ties != 1 || o.FalseMatches != 0 || o.RR != 1/1.5 {
			t.Errorf("order %v: ties=%d fm=%d rr=%v, want 1 tie, 0 false, rr 2/3", order, o.Ties, o.FalseMatches, o.RR)
		}
	}
	o := Score(q, Hybrid, []Hit{{ID: "decoy", Score: 0.6, Scored: true}, {ID: "right", Score: 0.5, Scored: true}})
	if o.FalseMatches != 1 || o.Ties != 0 {
		t.Errorf("strictly better decoy: fm=%d ties=%d", o.FalseMatches, o.Ties)
	}
	// An equal score the full-text rank decides is not a tie.
	o = Score(q, Hybrid, []Hit{
		{ID: "right", Score: 0.5, FTS: 0.3, Vector: 0.2, Scored: true},
		{ID: "decoy", Score: 0.5, FTS: 0.2, Vector: 0.3, Scored: true},
	})
	if o.FalseMatches != 0 || o.Ties != 0 || o.RR != 1 {
		t.Errorf("tie broken by full text: fm=%d ties=%d rr=%v", o.FalseMatches, o.Ties, o.RR)
	}
	o = Score(q, FTS, []Hit{{ID: "decoy"}, {ID: "right"}})
	if o.FalseMatches != 1 {
		t.Errorf("unscored decoy above: fm=%d", o.FalseMatches)
	}
}

// stem folds a word to what its inflections share: lower case, no
// surrounding dots, a plural, tense or adverb ending and a final e or
// doubled consonant off. Crude, and only to catch a paraphrase that repeats
// its target.
func stem(w string) string {
	w = strings.Trim(strings.ToLower(w), ".")
	for _, suffix := range []string{"ing", "ed", "es", "ly", "s"} {
		if base, ok := strings.CutSuffix(w, suffix); ok && len(base) >= 3 {
			w = base
			break
		}
	}
	w = strings.TrimSuffix(w, "e")
	if n := len(w); n >= 4 && w[n-1] == w[n-2] {
		w = w[:n-1]
	}
	return w
}

func TestStemJoinsInflections(t *testing.T) {
	for _, group := range [][]string{
		{"settle", "settles", "settled", "settling", "Settle."},
		{"rent", "rents", "renting"},
		{"stop", "stopped", "stopping"},
		{"quiet", "quietly"},
	} {
		for _, w := range group[1:] {
			if stem(w) != stem(group[0]) {
				t.Errorf("stem(%q) = %q, stem(%q) = %q", w, stem(w), group[0], stem(group[0]))
			}
		}
	}
}

// knownOverlaps are inflections a paraphrase query shares with its target.
// Rewording one changes the text a recorded embedding was made from, so it
// waits for the next recording. None matches by full text, which does not
// stem.
var knownOverlaps = map[string]string{
	"para-payment-term":    "settle", // target: "settled"
	"para-downtime-credit": "hosted", // target: "Hosting"
}

// A paraphrase query shares no content word, in any inflection, with the
// object it asks for: otherwise the class tests keyword matching.
func TestParaphraseQueriesShareNoWords(t *testing.T) {
	docs, qs := mustLoad(t)
	text := map[string]string{}
	for _, d := range docs {
		text[d.ID] = d.Text
	}
	for _, q := range qs {
		if q.Class != Paraphrase {
			continue
		}
		in := map[string]string{}
		for _, id := range q.Expected {
			for _, w := range ftsq.Tokenize(text[id]) {
				in[stem(w)] = w
			}
		}
		for _, w := range ftsq.Tokenize(doclang.ContentQuery(q.Text)) {
			if hit, ok := in[stem(w)]; ok && knownOverlaps[q.ID] != w {
				t.Errorf("query %s shares %q with its target (%q)", q.ID, w, hit)
			}
		}
	}
}

// floor is what one class holds on one leg.
type floor struct {
	recall, mrr  float64
	falseMatches int
}

// floors is the scorecard the retriever reaches today, per class and leg. A
// change that falls below a row fails; one that improves a row raises it
// here. Values are the printed two decimals.
var floors = map[Class]map[Leg]floor{
	Paraphrase:   {FTS: {0.40, 0.25, 0}, Vector: {0.80, 0.73, 0}, Hybrid: {0.80, 0.73, 0}},
	Identifier:   {FTS: {1, 0.93, 1}, Vector: {0.86, 0.49, 8}, Hybrid: {1, 0.93, 1}},
	TableCell:    {FTS: {1, 1, 0}, Vector: {1, 0.92, 1}, Hybrid: {1, 1, 0}},
	MultiSection: {FTS: {1, 1, 0}, Vector: {1, 1, 0}, Hybrid: {1, 1, 0}},
	LongDocument: {FTS: {1, 0.88, 1}, Vector: {0.50, 0.46, 2}, Hybrid: {0.75, 0.67, 1}},
	Control:      {FTS: {1, 1, 0}, Vector: {1, 1, 0}, Hybrid: {1, 1, 0}},
}

func TestScorecardHoldsItsFloors(t *testing.T) {
	card := Summarize(scorecard(t))
	const rounding = 0.005
	for _, class := range Classes {
		for _, leg := range Legs {
			want, ok := floors[class][leg]
			if !ok {
				t.Errorf("%s on %s: no floor", class, leg)
				continue
			}
			got := card[class][leg]
			if got.Recall < want.recall-rounding || got.MRR < want.mrr-rounding || got.FalseMatches > want.falseMatches || got.Ties > 0 {
				t.Errorf("%s on %s: recall %.2f mrr %.2f false matches %d ties %d, want at least %.2f %.2f, at most %d and 0",
					class, leg, got.Recall, got.MRR, got.FalseMatches, got.Ties, want.recall, want.mrr, want.falseMatches)
			}
		}
	}
}

func scorecard(t *testing.T) []Outcome {
	t.Helper()
	docs, qs := mustLoad(t)
	outs, err := Run(ownerCtx(), newRig(t, docs), qs)
	if err != nil {
		t.Fatal(err)
	}
	return outs
}

// The real retriever answers verbatim sentences on every leg.
func TestRealRetrieverPassesControls(t *testing.T) {
	for _, bad := range ControlFailures(scorecard(t)) {
		t.Error(bad)
	}
}

// Full text indexes the whole object: a fact past the embedding cut must
// be found by the FTS leg.
func TestFTSFindsFactsPastEmbeddingCut(t *testing.T) {
	seen := false
	for _, o := range scorecard(t) {
		if o.Leg == FTS && o.Query.ID == "long-fact-b-keywords" {
			seen = true
			if o.Recall != 1 {
				t.Errorf("FTS leg missed a keyword fact past the embedding cut: %v", o.Ranked)
			}
		}
	}
	if !seen {
		t.Fatal("query long-fact-b-keywords not found in the scorecard")
	}
}

// TestScorecard prints the scorecard; run it with -v (make eval-retrieval).
func TestScorecard(t *testing.T) {
	outs := scorecard(t)
	Summarize(outs).Write(os.Stdout)
	if os.Getenv("EVAL_DETAIL") != "" {
		WriteDetail(os.Stdout, outs)
	}
}
