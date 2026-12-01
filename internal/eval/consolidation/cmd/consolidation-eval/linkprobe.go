package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/claimlink"
	cons "github.com/ideacrafterslabs/ctxt/internal/eval/consolidation"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// linkBatch is how many pairs one judging call carries, as in the daemon.
const linkBatch = 8

// noRelation is the expected type of a pair the fixtures leave unrelated.
const noRelation = "none"

// probePair is two claims to judge: a relation the fixtures expect, or a
// pair of the same topic in two documents that the fixtures say nothing
// about.
type probePair struct {
	id, typ string // typ is the expected relation: contradicts, updates, complements; "none" for a pair the fixtures leave out
	a, b    storage.Claim
	cos     float64
	mask    int // the rules that admit the pair, one bit each
	verdict *claimlink.Verdict
	decided string
}

// probeRule is an admission rule the probe compares: the claim linker's
// own, under a config.
type probeRule struct {
	name string
	cfg  claimlink.Config
}

// linkRules are the rules compared: the prefilter at -min-cosine, the
// same prefilter at the structural floor (what lowering the knob alone
// does), and the structural rule.
func linkRules(minCosine, floor float64) []probeRule {
	return []probeRule{
		{fmt.Sprintf("cosine>=%.2f", minCosine), claimlink.Config{MinCosine: minCosine, StructureMinCosine: 1}},
		{fmt.Sprintf("cosine>=%.2f", floor), claimlink.Config{MinCosine: floor, StructureMinCosine: 1}},
		{fmt.Sprintf("cosine>=%.2f or structure>=%.2f", minCosine, floor), claimlink.Config{MinCosine: minCosine, StructureMinCosine: floor}},
	}
}

// linkprobe asks the claim linker's judge about the relations the fixtures
// expect and about same-topic pairs they do not, pair by pair, with the
// model -llm-model: the two claims are the sentences of the corpus that
// hold each item's anchors, and the topic stands for the entity the two
// share. For each admission rule it reports which pairs the rule hands to
// the judge (candidate recall), what the judge makes of them (stored as a
// link, typed as expected), how many unrelated pairs it calls a conflict,
// and what the judging costs. The daemon finds a relation only when its
// two claims meet (a shared entity, the rule, the top 8 candidates) and
// the judge says so; this separates the rule from the judge.
func linkprobe(c config) error {
	fx, err := cons.Load(c.fixDir())
	if err != nil {
		return err
	}
	pairs := c.probePairs(fx)
	ctx := context.Background()
	if err := c.embedPairs(ctx, pairs); err != nil {
		return err
	}
	rules := linkRules(c.minCosine, c.structCosine)
	var toJudge []*probePair
	for i := range pairs {
		p := &pairs[i]
		for r, rule := range rules {
			if _, ok := claimlink.Admit(rule.cfg, p.a, p.b, p.cos); ok {
				p.mask |= 1 << r
			}
		}
		if p.mask != 0 || p.typ != noRelation {
			toJudge = append(toJudge, p)
		}
	}
	judgeCfg := claimlink.Config{MinCosine: c.minCosine, StructureMinCosine: c.structCosine}
	llm := providers.NewOllamaLLMProvider(c.ollama, c.llmModel)
	start := time.Now()
	for i := 0; i < len(toJudge); i += linkBatch {
		end := min(i+linkBatch, len(toJudge))
		batch := make([]claimlink.Pair, 0, end-i)
		for _, p := range toJudge[i:end] {
			cp, _ := claimlink.Admit(judgeCfg, p.a, p.b, p.cos)
			cp.Cosine = p.cos
			batch = append(batch, cp)
		}
		cctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
		reply, err := llm.Generate(cctx, claimlink.Prompt(batch))
		cancel()
		if err != nil {
			return err
		}
		vs, err := claimlink.ParseVerdicts(reply, len(batch))
		if err != nil {
			fmt.Printf("batch %d: %v\n", i/linkBatch, err)
			continue
		}
		for j, p := range toJudge[i:end] {
			if p.verdict = vs[j]; p.verdict != nil {
				rel, _, _, _ := claimlink.Decide(claimlink.Pair{A: p.a, B: p.b}, *p.verdict)
				p.decided = string(rel)
			}
		}
	}
	reportProbe(c, pairs, rules, len(toJudge), time.Since(start))
	return nil
}

// probePairs are the 40 expected relations and the same-topic pairs of
// two documents no relation covers, in a stable order.
func (c config) probePairs(fx *cons.Fixtures) []probePair {
	var out []probePair
	related := map[[2]string]bool{}
	for _, t := range fx.Topics {
		for _, r := range t.Relations {
			related[[2]string{r.A, r.B}], related[[2]string{r.B, r.A}] = true, true
			ia, ib := fx.ItemByID[r.A], fx.ItemByID[r.B]
			ca, okA := c.claimOf(fx, ia)
			cb, okB := c.claimOf(fx, ib)
			if !okA || !okB {
				fmt.Printf("%-14s no sentence for the anchors of %s or %s\n", r.ID, r.A, r.B)
				continue
			}
			out = append(out, probePair{id: r.ID, typ: r.Type, a: ca, b: cb})
		}
	}
	for _, t := range fx.Topics {
		for i, x := range t.Items {
			for _, y := range t.Items[i+1:] {
				if x.Doc == y.Doc || related[[2]string{x.ID, y.ID}] {
					continue
				}
				cx, okX := c.claimOf(fx, x)
				cy, okY := c.claimOf(fx, y)
				if okX && okY {
					out = append(out, probePair{id: x.ID + "~" + y.ID, typ: noRelation, a: cx, b: cy})
				}
			}
		}
	}
	return out
}

// embedPairs sets each pair's cosine, embedding every sentence once.
func (c config) embedPairs(ctx context.Context, pairs []probePair) error {
	vecs := map[string][]float64{}
	vec := func(cl storage.Claim) ([]float64, error) {
		if v, ok := vecs[cl.ID]; ok {
			return v, nil
		}
		v, err := c.embed(ctx, cl.Proposition)
		if err != nil {
			return nil, err
		}
		vecs[cl.ID] = v
		return v, nil
	}
	for i := range pairs {
		va, err1 := vec(pairs[i].a)
		vb, err2 := vec(pairs[i].b)
		if err := errors.Join(err1, err2); err != nil {
			return fmt.Errorf("embed: %w", err)
		}
		pairs[i].cos = cosine(va, vb)
	}
	return nil
}

func isLink(d string) bool {
	return d == string(claimlink.RelContradicts) || d == string(claimlink.RelSupersedes)
}

// reportProbe prints the expected pairs one by one, the unrelated pairs a
// rule hands to the judge, and one table per rule.
func reportProbe(c config, pairs []probePair, rules []probeRule, judged int, elapsed time.Duration) {
	sort.SliceStable(pairs, func(i, j int) bool { return pairs[i].id < pairs[j].id })
	structural := len(rules) - 1
	for _, p := range pairs {
		if p.typ == noRelation {
			continue
		}
		fmt.Printf("%-14s %-11s cos %.2f admitted=%-3s verdict=%-11s stored=%-11s\n", p.id, p.typ, p.cos, maskName(p.mask), verdictOf(p), p.decided)
	}
	fmt.Println("\nunrelated pairs judged as a conflict or an update, under the structural rule:")
	for _, p := range pairs {
		if p.typ == noRelation && p.mask&(1<<structural) != 0 && isLink(p.decided) {
			fmt.Printf("  %-34s cos %.2f %-10s\n    A: %s\n    B: %s\n", p.id, p.cos, p.decided, clipText(p.a.Proposition), clipText(p.b.Proposition))
		}
	}
	fmt.Printf("\nmodel %s: %d pairs judged in %s (%s a pair, %.1f calls of %d)\n", c.llmModel, judged, elapsed.Round(time.Second),
		(elapsed / time.Duration(max(judged, 1))).Round(10*time.Millisecond), math.Ceil(float64(judged)/linkBatch), linkBatch)
	for r, rule := range rules {
		var updTotal, updAdm, updLink, updExact, conTotal, conAdm, conLink, conExact, comTotal, comAdm int
		var negTotal, negAdm, negFalse, negJudgedAny int
		for _, p := range pairs {
			adm := p.mask&(1<<r) != 0
			switch p.typ {
			case "updates":
				updTotal++
				updAdm += b2i(adm)
				updLink += b2i(adm && isLink(p.decided))
				updExact += b2i(adm && p.decided == string(claimlink.RelSupersedes))
			case "contradicts":
				conTotal++
				conAdm += b2i(adm)
				conLink += b2i(adm && isLink(p.decided))
				conExact += b2i(adm && p.decided == string(claimlink.RelContradicts))
			case "complements":
				comTotal++
				comAdm += b2i(adm)
			default:
				negTotal++
				negAdm += b2i(adm)
				negFalse += b2i(adm && isLink(p.decided))
				negJudgedAny += b2i(adm && p.verdict != nil)
			}
		}
		allAdm := updAdm + conAdm + comAdm + negAdm
		fmt.Printf("\nrule %s\n", rule.name)
		fmt.Printf("  updates     %2d: %2d candidates, %2d stored as a link, %2d typed as expected\n", updTotal, updAdm, updLink, updExact)
		fmt.Printf("  contradicts %2d: %2d candidates, %2d stored as a link, %2d typed as expected\n", conTotal, conAdm, conLink, conExact)
		fmt.Printf("  complements %2d: %2d candidates\n", comTotal, comAdm)
		fmt.Printf("  unrelated   %3d: %3d candidates, %3d judged as a conflict or an update\n", negTotal, negAdm, negFalse)
		fmt.Printf("  judged pairs %d (%.1f calls of %d, about %s)\n", allAdm, math.Ceil(float64(allAdm)/linkBatch), linkBatch,
			(elapsed / time.Duration(max(judged, 1)) * time.Duration(allAdm)).Round(time.Second))
	}
}

func maskName(m int) string {
	var b strings.Builder
	for i := 0; i < 3; i++ {
		if m&(1<<i) != 0 {
			fmt.Fprint(&b, i)
		}
	}
	if b.Len() == 0 {
		return "-"
	}
	return b.String()
}

func verdictOf(p probePair) string {
	if p.verdict == nil {
		return "-"
	}
	return string(p.verdict.Relation)
}

func clipText(s string) string {
	if r := []rune(s); len(r) > 150 {
		return string(r[:150]) + "..."
	}
	return s
}

// claimOf is the claim an item stands for: the first sentence of its
// document that holds every anchor.
func (c config) claimOf(fx *cons.Fixtures, it cons.Item) (storage.Claim, bool) {
	b, err := os.ReadFile(c.textPath(it.Doc)) // #nosec G304 -- work dir path
	if err != nil {
		return storage.Claim{}, false
	}
	s := strings.TrimSpace(cons.Sentence(string(b), it.Anchors))
	if s == "" {
		return storage.Claim{}, false
	}
	lang := fx.DocByID[it.Doc].Lang
	return storage.Claim{ID: it.ID, ObjectID: it.Doc, Proposition: s, Quote: s, Lang: lang, AsOf: it.Date}, true
}

// embed asks Ollama for the vector of a text.
func (c config) embed(ctx context.Context, text string) ([]float64, error) {
	body, _ := json.Marshal(map[string]any{"model": c.embedModel, "input": text})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.ollama, "/")+"/api/embed", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req) // #nosec G107 -- operator-chosen Ollama
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	var out struct {
		Embeddings [][]float64 `json:"embeddings"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || len(out.Embeddings) == 0 {
		return nil, fmt.Errorf("embed: no vector (status %d)", resp.StatusCode)
	}
	return out.Embeddings[0], nil
}

func cosine(a, b []float64) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += a[i] * b[i]
		na += a[i] * a[i]
		nb += b[i] * b[i]
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
