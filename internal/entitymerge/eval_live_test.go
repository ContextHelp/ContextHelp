package entitymerge_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/entitylabel"
	"github.com/ideacrafterslabs/ctxt/internal/entitymerge"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// evalSide and evalPair are the shape of testdata/entity_pairs.json: the
// FR/EN fixture pairs, true and false, with the evidence each entity
// would have.
type evalSide struct {
	Slug, Title, Lang, Context string
	Co, Figures, Threads       []string
}

type evalPair struct {
	ID   string
	Same bool
	A, B evalSide
	Note string
}

func loadEvalPairs(t testing.TB) []evalPair {
	t.Helper()
	raw, err := os.ReadFile("testdata/entity_pairs.json")
	if err != nil {
		t.Fatal(err)
	}
	var ps []evalPair
	if err := json.Unmarshal(raw, &ps); err != nil {
		t.Fatal(err)
	}
	return ps
}

// evalWorld stores every fixture entity once (the older side of a true
// pair first) and returns the evidence and the gold pairs.
func evalWorld(t testing.TB, es storage.EntityStore, ps []evalPair) (fakeEvidence, map[string]bool) {
	t.Helper()
	ev := fakeEvidence{}
	gold := map[string]bool{}
	seen := map[string]bool{}
	hours := 0
	for _, p := range ps {
		for _, s := range []evalSide{p.A, p.B} {
			if seen[s.Slug] {
				continue
			}
			seen[s.Slug] = true
			hours++
			ns, _, _ := strings.Cut(s.Slug, "/")
			at := t0.Add(time.Duration(hours) * time.Hour)
			if err := es.Upsert(context.Background(), &storage.Entity{Slug: s.Slug, Title: s.Title, Namespace: ns, CreatedAt: at, UpdatedAt: at}); err != nil {
				t.Fatal(err)
			}
			ev[s.Slug] = entitymerge.Profile{
				Contexts:    []entitymerge.Context{{Norm: entitylabel.Norm(s.Title), Sentence: s.Context, Lang: s.Lang}},
				CoMentioned: s.Co, Figures: s.Figures, Threads: s.Threads, Langs: []string{s.Lang},
			}
		}
		if p.Same {
			gold[storage.PairID(p.A.Slug, p.B.Slug)] = true
		}
	}
	return ev, gold
}

// TestLiveEntityMergeEval runs the semantic merge over the FR/EN fixtures
// with the local models (embeddings and adjudication through an Ollama
// endpoint) and reports the cosines, the verdicts, the precision and the
// recall. It is skipped unless CTXT_EVAL_OLLAMA names the endpoint (for
// example http://127.0.0.1:11435); the models default to
// snowflake-arctic-embed2 and qwen3:4b-instruct-2507-q4_K_M
// (CTXT_EVAL_EMBED_MODEL, CTXT_EVAL_LLM_MODEL); CTXT_EVAL_AUTO and
// CTXT_EVAL_REVIEW set the thresholds. Run it with -v.
func TestLiveEntityMergeEval(t *testing.T) {
	endpoint := os.Getenv("CTXT_EVAL_OLLAMA")
	if endpoint == "" {
		t.Skip("CTXT_EVAL_OLLAMA is not set: the live evaluation needs a local Ollama endpoint")
	}
	embModel := cmpOr(os.Getenv("CTXT_EVAL_EMBED_MODEL"), "snowflake-arctic-embed2")
	llmModel := cmpOr(os.Getenv("CTXT_EVAL_LLM_MODEL"), "qwen3:4b-instruct-2507-q4_K_M")
	ctx := context.Background()
	ps := loadEvalPairs(t)
	es := newStore(t)
	ev, gold := evalWorld(t, es, ps)
	emb := liveEmbedder{p: providers.NewOllamaEmbeddingProvider(endpoint, embModel), id: embModel}

	// The cosine of each fixture pair, for the thresholds.
	var tc, fc []float64
	for _, p := range ps {
		va, err := emb.embedSide(ctx, p.A)
		if err != nil {
			t.Fatalf("embedding: %v", err)
		}
		vb, _ := emb.embedSide(ctx, p.B)
		c := cos(va, vb)
		t.Logf("cosine %.3f  same=%-5v  %s", c, p.Same, p.ID)
		if p.Same {
			tc = append(tc, c)
		} else {
			fc = append(fc, c)
		}
	}
	slices.Sort(tc)
	slices.Sort(fc)
	t.Logf("true pairs: min %.3f median %.3f max %.3f; false pairs: min %.3f median %.3f max %.3f",
		tc[0], tc[len(tc)/2], tc[len(tc)-1], fc[0], fc[len(fc)/2], fc[len(fc)-1])
	for _, th := range []float64{0.70, 0.75, 0.80, 0.85, 0.90, 0.92} {
		tp, fp := countAtLeast(tc, th), countAtLeast(fc, th)
		t.Logf("cosine >= %.2f: %2d of %d true pairs, %2d of %d false pairs", th, tp, len(tc), fp, len(fc))
	}

	judge := &countingJudge{inner: entitymerge.LLMAdjudicator{LLM: providers.NewOllamaLLMProvider(endpoint, llmModel)}}
	cfg := entitymerge.DefaultConfig()
	if v, err := strconv.ParseFloat(os.Getenv("CTXT_EVAL_AUTO"), 64); err == nil {
		cfg.AutoThreshold = v
	}
	if v, err := strconv.ParseFloat(os.Getenv("CTXT_EVAL_REVIEW"), 64); err == nil {
		cfg.ReviewThreshold = v
	}
	rep, err := entitymerge.Run(ctx, entitymerge.Deps{Store: es, Evidence: ev, Embedder: emb, Adjudicator: judge}, cfg, entitymerge.Options{})
	if err != nil {
		t.Fatal(err)
	}
	tp, fp := 0, 0
	for _, c := range rep.Candidates {
		gotGold := gold[storage.PairID(c.Loser, c.Winner)]
		if c.Status == storage.CandidateMerged {
			if gotGold {
				tp++
			} else {
				fp++
			}
		}
		t.Logf("%-9s verdict=%-9s cos=%.3f jw=%.2f %-8s signals=%v gold=%v  %s > %s  (%s)",
			c.Status, c.Verdict, c.Cosine, c.Similarity, c.Method, c.Signals, gotGold, c.Loser, c.Winner, c.Reason)
	}
	precision := 1.0
	if tp+fp > 0 {
		precision = float64(tp) / float64(tp+fp)
	}
	t.Logf("thresholds auto %.2f review %.2f: merged %d (true %d, false %d); precision %.3f; recall %.3f (%d of %d true pairs); %d model calls for %d pairs; notes %v",
		cfg.AutoThreshold, cfg.ReviewThreshold, rep.Merged, tp, fp, precision, float64(tp)/float64(len(gold)), tp, len(gold), len(judge.sizes), judge.n, rep.Notes)
	if fp > 0 && precision < 0.98 {
		t.Errorf("auto-merge precision %.3f is below 0.98", precision)
	}
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func countAtLeast(xs []float64, th float64) int {
	n := 0
	for _, x := range xs {
		if x >= th {
			n++
		}
	}
	return n
}

func cos(a, b []float32) float64 {
	var d, na, nb float64
	for i := range a {
		d += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	return d / (math.Sqrt(na) * math.Sqrt(nb))
}

// liveEmbedder embeds through an Ollama endpoint.
type liveEmbedder struct {
	p  providers.EmbeddingProvider
	id string
}

func (l liveEmbedder) Model(context.Context) (string, error) { return l.id, nil }
func (l liveEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	return l.p.Embed(ctx, text)
}

// embedSide embeds a fixture side as the engine describes a label.
func (l liveEmbedder) embedSide(ctx context.Context, s evalSide) ([]float32, error) {
	ns, _, _ := strings.Cut(s.Slug, "/")
	return l.p.Embed(ctx, s.Title+" ("+ns+"): "+s.Context)
}

type countingJudge struct {
	inner entitymerge.Adjudicator
	sizes []int
	n     int
}

func (c *countingJudge) Adjudicate(ctx context.Context, b []entitymerge.Brief) ([]entitymerge.Verdict, error) {
	c.sizes = append(c.sizes, len(b))
	c.n += len(b)
	v, err := c.inner.Adjudicate(ctx, b)
	if err == nil {
		fmt.Fprintf(os.Stderr, "adjudicated %d pairs: %v\n", len(b), v)
	}
	return v, err
}
