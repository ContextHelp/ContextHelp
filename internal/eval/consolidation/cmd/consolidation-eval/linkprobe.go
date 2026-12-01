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

// linkprobe asks the claim linker's judge about the relations the fixtures
// expect, pair by pair, with the model -llm-model: the two claims are the
// sentences of the corpus that hold each item's anchors. It reports, per
// relation, the cosine the prefilter sees (-embed-model), the verdict, and
// whether the verdict is a link the document can show. The daemon finds a
// relation only when its two claims meet (a shared entity, the cosine over
// min_cosine, the top 8 candidates) and the judge says so; this separates
// the two.
func linkprobe(c config) error {
	fx, err := cons.Load(c.fixDir())
	if err != nil {
		return err
	}
	type probe struct {
		rel  cons.Relation
		a, b storage.Claim
		cos  float64
	}
	var probes []probe
	for _, t := range fx.Topics {
		for _, r := range t.Relations {
			ia, ib := fx.ItemByID[r.A], fx.ItemByID[r.B]
			ca, okA := c.claimOf(fx, ia)
			cb, okB := c.claimOf(fx, ib)
			if !okA || !okB {
				fmt.Printf("%-14s no sentence for the anchors of %s or %s\n", r.ID, r.A, r.B)
				continue
			}
			probes = append(probes, probe{rel: r, a: ca, b: cb})
		}
	}
	ctx := context.Background()
	for i := range probes {
		ea, err1 := c.embed(ctx, probes[i].a.Proposition)
		eb, err2 := c.embed(ctx, probes[i].b.Proposition)
		if err := errors.Join(err1, err2); err != nil {
			return fmt.Errorf("embed: %w", err)
		}
		probes[i].cos = cosine(ea, eb)
	}
	llm := providers.NewOllamaLLMProvider(c.ollama, c.llmModel)
	verdicts := make([]*claimlink.Verdict, len(probes))
	start := time.Now()
	for i := 0; i < len(probes); i += linkBatch {
		end := min(i+linkBatch, len(probes))
		pairs := make([]claimlink.Pair, 0, end-i)
		for _, p := range probes[i:end] {
			pairs = append(pairs, claimlink.Pair{A: p.a, B: p.b, Cosine: p.cos})
		}
		cctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
		reply, err := llm.Generate(cctx, claimlink.Prompt(pairs))
		cancel()
		if err != nil {
			return err
		}
		vs, err := claimlink.ParseVerdicts(reply, len(pairs))
		if err != nil {
			fmt.Printf("batch %d: %v\n", i/linkBatch, err)
			continue
		}
		copy(verdicts[i:end], vs)
	}
	elapsed := time.Since(start)
	var admitted, judged, shown, exact int
	byType := map[string][4]int{}
	sort.SliceStable(probes, func(i, j int) bool { return probes[i].rel.ID < probes[j].rel.ID })
	for i, p := range probes {
		v := verdicts[i]
		got, decided := "-", "-"
		if v != nil {
			got = string(v.Relation)
			rel, _, _, _ := claimlink.Decide(claimlink.Pair{A: p.a, B: p.b}, *v)
			decided = string(rel)
		}
		adm := p.cos >= c.minCosine
		link := decided == string(claimlink.RelContradicts) || decided == string(claimlink.RelSupersedes)
		want := "contradicts"
		if p.rel.Type == cons.RelUpdates {
			want = "supersedes"
		}
		ok := decided == want
		t := byType[p.rel.Type]
		t[0]++
		if adm {
			t[1]++
		}
		if link {
			t[2]++
		}
		if ok {
			t[3]++
		}
		byType[p.rel.Type] = t
		admitted += b2i(adm)
		judged += b2i(v != nil)
		shown += b2i(link)
		exact += b2i(ok)
		fmt.Printf("%-14s %-11s cos %.2f admitted=%-5v verdict=%-11s stored=%-11s\n", p.rel.ID, p.rel.Type, p.cos, adm, got, decided)
	}
	fmt.Printf("\nmodel %s: %d relations, %d at or over min_cosine %.2f, %d judged, %d stored as a conflict or an update, %d as the expected type; %s for %d pairs\n",
		c.llmModel, len(probes), admitted, c.minCosine, judged, shown, exact, elapsed.Round(time.Second), len(probes))
	for typ, t := range byType {
		fmt.Printf("  %-11s %d relations: %d admitted by the prefilter, %d stored as a link, %d as the expected type\n", typ, t[0], t[1], t[2], t[3])
	}
	return nil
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
