package entitymerge_test

import (
	"context"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/entitymerge"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/providers/providertest"
)

// The adjudication call is replayed from a cassette recorded against the
// local model on the FR/EN fixture pairs. Replay matches the request
// body, so a change to the prompt fails here until the cassette is
// recorded again:
//
//	XRR_MODE=record XRR_OLLAMA_UPSTREAM=http://127.0.0.1:11435 \
//	  go test -tags fts5 -count=1 -run Cassette ./internal/entitymerge/
//
// The model must be pulled where it records: qwen3:4b-instruct-2507-q4_K_M.
const adjudicationModel = "qwen3:4b-instruct-2507-q4_K_M"

// cassettePairs are the fixture pairs of the recorded batch, with the
// verdict a person gives: the check below pins only the pairs a model of
// that size answers correctly, since a recording asserts what the model
// said, not what is true.
var cassettePairs = []struct {
	id   string
	want entitymerge.Verdict
}{
	{"germany", entitymerge.VerdictSame},
	{"london", entitymerge.VerdictSame},
	{"montreal-univ", entitymerge.VerdictSame},
	{"muhammad-ali-boxer", entitymerge.VerdictSame},
	{"paris-france-texas", entitymerge.VerdictDifferent},
	{"mercury-planet-god", entitymerge.VerdictDifferent},
	{"muhammad-ali-pasha", entitymerge.VerdictDifferent},
	{"jordan-basketball-prof", entitymerge.VerdictDifferent},
}

func briefOf(s evalSide, ns string) entitymerge.Side {
	return entitymerge.Side{Label: s.Title, Language: s.Lang, Contexts: []string{s.Context}}
}

func TestAdjudicationReplaysFromACassette(t *testing.T) {
	byID := map[string]evalPair{}
	for _, p := range loadEvalPairs(t) {
		byID[p.ID] = p
	}
	var briefs []entitymerge.Brief
	for _, c := range cassettePairs {
		p := byID[c.id]
		ns, _, _ := strings.Cut(p.A.Slug, "/")
		briefs = append(briefs, entitymerge.Brief{Namespace: ns, A: briefOf(p.A, ns), B: briefOf(p.B, ns)})
	}
	client, calls := providertest.OllamaClient(t, "testdata/cassettes/adjudicate")
	llm := providers.NewOllamaLLMProvider("http://127.0.0.1:11435", adjudicationModel).WithHTTPClient(client)
	got, err := entitymerge.LLMAdjudicator{LLM: llm}.Adjudicate(context.Background(), briefs)
	if err != nil {
		t.Fatalf("Adjudicate: %v", err)
	}
	if len(got) != len(cassettePairs) {
		t.Fatalf("%d verdicts for %d pairs", len(got), len(cassettePairs))
	}
	if n := len(calls.URLs()); n != 1 {
		t.Errorf("%d model calls for one batch, want 1", n)
	}
	wrong := 0
	for i, c := range cassettePairs {
		t.Logf("%-24s want %-9s model said %s", c.id, c.want, got[i])
		if got[i] != c.want {
			wrong++
		}
	}
	// A false "same" is the costly error: it must never appear for a pair
	// of different things; the corroboration gate is the second line.
	for i, c := range cassettePairs {
		if c.want == entitymerge.VerdictDifferent && got[i] == entitymerge.VerdictSame {
			t.Errorf("%s: the model called two different things the same", c.id)
		}
	}
	if wrong > len(cassettePairs)/4 {
		t.Errorf("%d of %d verdicts differ from the expected ones", wrong, len(cassettePairs))
	}
}
