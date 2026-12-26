package classes

import (
	"os"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/search"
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
		{{"decoy", 0.5, true}, {"right", 0.5, true}},
		{{"right", 0.5, true}, {"decoy", 0.5, true}},
	} {
		o := Score(q, Hybrid, order)
		if o.Ties != 1 || o.FalseMatches != 0 || o.RR != 1/1.5 {
			t.Errorf("order %v: ties=%d fm=%d rr=%v, want 1 tie, 0 false, rr 2/3", order, o.Ties, o.FalseMatches, o.RR)
		}
	}
	o := Score(q, Hybrid, []Hit{{"decoy", 0.6, true}, {"right", 0.5, true}})
	if o.FalseMatches != 1 || o.Ties != 0 {
		t.Errorf("strictly better decoy: fm=%d ties=%d", o.FalseMatches, o.Ties)
	}
	o = Score(q, FTS, []Hit{{ID: "decoy"}, {ID: "right"}})
	if o.FalseMatches != 1 {
		t.Errorf("unscored decoy above: fm=%d", o.FalseMatches)
	}
}

// A paraphrase query shares no content word with the object it asks for:
// otherwise the class tests keyword matching.
func TestParaphraseQueriesShareNoWords(t *testing.T) {
	docs, qs := mustLoad(t)
	text := map[string]string{}
	for _, d := range docs {
		text[d.ID] = strings.ToLower(d.Text)
	}
	for _, q := range qs {
		if q.Class != Paraphrase {
			continue
		}
		in := map[string]bool{}
		for _, id := range q.Expected {
			for _, w := range ftsq.Tokenize(text[id]) {
				in[w] = true
			}
		}
		for _, w := range strings.Fields(search.DecomposeQuery(strings.ToLower(q.Text), 2)) {
			if in[w] {
				t.Errorf("query %s shares %q with its target", q.ID, w)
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
