package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/embeddings"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/eval/xlang"
	"github.com/ideacrafterslabs/ctxt/internal/projection"
	"github.com/ideacrafterslabs/ctxt/internal/retrieval"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob/local"
	"github.com/ideacrafterslabs/ctxt/internal/storage/sqlite"
)

const (
	rrfK     = 60  // service default
	legPool  = 50  // service default candidate pool
	legW     = 0.5 // service default FTS and vector weights
	embedDim = 1024
)

// index is one corpus indexed through the real storage path.
type index struct {
	drv storage.StorageDriver
	sem retrieval.SemanticSource
}

func openIndex(ctx context.Context, c config, dir string, texts map[string]string) (*index, error) {
	blobs, err := local.New(filepath.Join(dir, "blobs"))
	if err != nil {
		return nil, err
	}
	drv, err := sqlite.New(filepath.Join(dir, "idx.db"), blobs)
	if err != nil {
		return nil, err
	}
	if err := drv.Init(ctx); err != nil {
		return nil, err
	}
	models, err := registry.ForDriver(drv)
	if err != nil {
		return nil, err
	}
	m := registry.Model{
		ModelID: "xlang-" + c.embed, Provider: "ollama", Dimension: embedDim,
		ConfigJSON: fmt.Sprintf(`{"backend":"ollama","model":%q,"endpoint":%q}`, c.embed, c.ollama),
	}
	if err := models.Register(ctx, m, true); err != nil {
		return nil, fmt.Errorf("register model: %w", err)
	}
	if err := drv.Embeddings().EnsureIndex(ctx, embeddings.SpecFor(m)); err != nil {
		return nil, err
	}
	res := embeddings.NewProviderResolver(&embeddings.Resolver{
		LookupEnv: func(string) (string, bool) { return "", false }, Registry: models,
	})
	prov, err := res.ForModel(ctx, m)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(texts))
	for id := range texts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	now := time.Now().Truncate(time.Second)
	for _, id := range ids {
		ko := &storage.KnowledgeObject{ID: id, Type: "note", RawContent: texts[id], TextContent: texts[id], CreatedAt: now, UpdatedAt: now}
		if err := drv.Objects().Create(ctx, ko); err != nil {
			return nil, fmt.Errorf("create %s: %w", id, err)
		}
		if err := waitUp(c); err != nil {
			return nil, err
		}
		// The ingest embedding input: the index projection's text.
		vec, err := prov.Embed(ctx, projection.EmbeddingText(ko))
		if err != nil {
			return nil, fmt.Errorf("embed %s: %w", id, err)
		}
		if err := drv.Embeddings().Put(ctx, id, []storage.ObjectVector{{ModelID: m.ModelID, Vector: vec}}); err != nil {
			return nil, fmt.Errorf("put vector %s: %w", id, err)
		}
	}
	return &index{drv: drv, sem: retrieval.SemanticSource{Models: models, Resolver: embeddings.NewProviderResolver(&embeddings.Resolver{
		LookupEnv: func(string) (string, bool) { return "", false }, Registry: models})}}, nil
}

func idsOf(objs []*storage.KnowledgeObject) []string {
	out := make([]string, len(objs))
	for i, o := range objs {
		out[i] = o.ID
	}
	return out
}

func (ix *index) fts(ctx context.Context, q string) ([]string, error) {
	objs, err := ix.drv.Objects().FTSSearch(ctx, q, storage.ObjectFilter{Limit: legPool})
	if err != nil {
		return nil, err
	}
	return idsOf(objs), nil
}

func (ix *index) vec(ctx context.Context, c config, q string) ([]string, error) {
	if err := waitUp(c); err != nil {
		return nil, err
	}
	// The query as typed, not as a search would embed it: the measurement
	// compares query forms itself.
	objs, rep, err := ix.sem.Similar(ctx, ix.drv, q, storage.ObjectFilter{Limit: legPool})
	if err != nil {
		return nil, err
	}
	if !rep.OK() {
		return nil, fmt.Errorf("semantic leg skipped: %s", rep.Detail)
	}
	return idsOf(objs), nil
}

// legs holds the ranked lists for one query.
type legs map[string][]string

// systems fuse legs into the compared configurations.
func systems(l legs) map[string][]string {
	hyb := func(f, v []string) []string {
		return xlang.Fuse([]xlang.Leg{{IDs: f, Weight: legW}, {IDs: v, Weight: legW}}, rrfK)
	}
	return map[string][]string{
		"a_fts":     l["a_fts"],
		"a_vec":     l["a_vec"],
		"a_hybrid":  hyb(l["a_fts"], l["a_vec"]),
		"b_fts_raw": l["b_fts_raw"],
		"b_vec_raw": l["b_vec_raw"],
		"b_hyb_raw": hyb(l["b_fts_raw"], l["b_vec_raw"]),
		"b_fts_qt":  l["b_fts_qt"],
		"b_vec_qt":  l["b_vec_qt"],
		"b_hyb_qt":  hyb(l["b_fts_qt"], l["b_vec_qt"]),
		"c_dualvec": xlang.Fuse([]xlang.Leg{{IDs: l["a_fts"], Weight: legW}, {IDs: l["a_vec"], Weight: legW}, {IDs: l["b_vec_qt"], Weight: legW}}, rrfK),
		"c_all4": xlang.Fuse([]xlang.Leg{{IDs: l["a_fts"], Weight: legW}, {IDs: l["a_vec"], Weight: legW},
			{IDs: l["b_fts_qt"], Weight: legW}, {IDs: l["b_vec_qt"], Weight: legW}}, rrfK),
	}
}

var sysOrder = []string{"a_fts", "a_vec", "a_hybrid", "b_fts_raw", "b_vec_raw", "b_hyb_raw", "b_fts_qt", "b_vec_qt", "b_hyb_qt", "c_dualvec", "c_all4"}

func run(c config) error {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	docs, err := xlang.LoadDocs(filepath.Join(c.fixturesDir(), "corpus.json"))
	if err != nil {
		return err
	}
	qs, err := xlang.LoadQueries(filepath.Join(c.fixturesDir(), "queries.json"))
	if err != nil {
		return err
	}
	orig, pivot := map[string]string{}, map[string]string{}
	lang := map[string]string{}
	for _, d := range docs {
		sd, err := loadDoc(c, d.ID)
		if err != nil {
			return err
		}
		orig[d.ID], lang[d.ID] = sd.Text, d.Lang
		pivot[d.ID] = sd.Text
		if d.Lang == xlang.LangFR {
			var t translation
			b, err := os.ReadFile(filepath.Join(c.modelDir("translations"), d.ID+".json"))
			if err != nil {
				return fmt.Errorf("translation %s missing (run translate -model %s): %w", d.ID, c.model, err)
			}
			if err := json.Unmarshal(b, &t); err != nil {
				return err
			}
			pivot[d.ID] = t.Text
		}
	}
	if errs := xlang.Validate(docs, qs, orig); len(errs) > 0 {
		for _, e := range errs {
			fmt.Fprintln(os.Stderr, "fixture:", e)
		}
		return fmt.Errorf("%d fixture errors", len(errs))
	}
	qt := map[string]string{}
	for _, q := range qs {
		qt[q.ID] = q.Text
		if q.Lang == xlang.LangFR {
			var t translation
			b, err := os.ReadFile(filepath.Join(c.modelDir("qtranslations"), q.ID+".json"))
			if err != nil {
				return fmt.Errorf("query translation %s missing: %w", q.ID, err)
			}
			if err := json.Unmarshal(b, &t); err != nil {
				return err
			}
			qt[q.ID] = t.Text
		}
	}

	tmp, err := os.MkdirTemp("", "xlang-idx-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	idxDir := func(n string) string { d := filepath.Join(tmp, n); _ = os.MkdirAll(d, 0o750); return d }
	fmt.Fprintln(os.Stderr, "indexing original...")
	ia, err := openIndex(ctx, c, idxDir("a"), orig)
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "indexing pivot...")
	ib, err := openIndex(ctx, c, idxDir("b"), pivot)
	if err != nil {
		return err
	}

	type perQuery struct {
		q   xlang.Query
		sys map[string][]string
	}
	var all []perQuery
	for _, q := range qs {
		l := legs{}
		var e error
		set := func(k string, ids []string, err error) {
			if err != nil && e == nil {
				e = fmt.Errorf("%s %s: %w", q.ID, k, err)
			}
			l[k] = ids
		}
		ids, err := ia.fts(ctx, q.Text)
		set("a_fts", ids, err)
		ids, err = ia.vec(ctx, c, q.Text)
		set("a_vec", ids, err)
		ids, err = ib.fts(ctx, q.Text)
		set("b_fts_raw", ids, err)
		ids, err = ib.vec(ctx, c, q.Text)
		set("b_vec_raw", ids, err)
		ids, err = ib.fts(ctx, qt[q.ID])
		set("b_fts_qt", ids, err)
		ids, err = ib.vec(ctx, c, qt[q.ID])
		set("b_vec_qt", ids, err)
		if e != nil {
			return e
		}
		all = append(all, perQuery{q, systems(l)})
	}

	groupOf := func(q xlang.Query) string {
		switch q.Kind {
		case xlang.KindExact:
			return "exact"
		case xlang.KindHard:
			return "hard"
		}
		return q.Lang + ">" + lang[q.Relevant[0]]
	}
	groupNames := []string{"fr>fr", "en>en", "fr>en", "en>fr", "exact", "hard"}
	type acc struct{ n, r1, r5, r10, mrr float64 }
	tab := map[string]map[string]*acc{}
	for _, s := range sysOrder {
		tab[s] = map[string]*acc{}
		for _, g := range append(groupNames, "cross", "same", "all") {
			tab[s][g] = &acc{}
		}
	}
	for _, pq := range all {
		g := groupOf(pq.q)
		gs := []string{g, "all"}
		switch g {
		case "fr>en", "en>fr":
			gs = append(gs, "cross")
		case "fr>fr", "en>en":
			gs = append(gs, "same")
		}
		for _, s := range sysOrder {
			ranked := pq.sys[s]
			for _, k := range gs {
				a := tab[s][k]
				a.n++
				a.r1 += xlang.RecallAt(ranked, pq.q.Relevant, 1)
				a.r5 += xlang.RecallAt(ranked, pq.q.Relevant, 5)
				a.r10 += xlang.RecallAt(ranked, pq.q.Relevant, 10)
				a.mrr += xlang.ReciprocalRank(ranked, pq.q.Relevant)
			}
		}
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "# xlang results (translation model %s, embedder %s, %d docs, %d queries)\n\n", c.model, c.embed, len(docs), len(qs))
	cols := append(append([]string{}, groupNames...), "cross", "same", "all")
	fmt.Fprintf(&sb, "recall@1 / recall@5 / recall@10 / MRR, percent\n\n| system |")
	for _, g := range cols {
		fmt.Fprintf(&sb, " %s (n=%d) |", g, int(tab[sysOrder[0]][g].n))
	}
	fmt.Fprintf(&sb, "\n|---|%s\n", strings.Repeat("---|", len(cols)))
	for _, s := range sysOrder {
		fmt.Fprintf(&sb, "| %s |", s)
		for _, g := range cols {
			a := tab[s][g]
			if a.n == 0 {
				fmt.Fprint(&sb, " - |")
				continue
			}
			fmt.Fprintf(&sb, " %.0f / %.0f / %.0f / %.0f |", 100*a.r1/a.n, 100*a.r5/a.n, 100*a.r10/a.n, 100*a.mrr/a.n)
		}
		fmt.Fprintln(&sb)
	}
	sb.WriteString(translationReport(c, docs, orig))
	fmt.Print(sb.String())

	// Per-query ranks for audit.
	dump := map[string]any{}
	for _, pq := range all {
		row := map[string]any{"query": pq.q, "translated": qt[pq.q.ID]}
		for _, s := range sysOrder {
			top := pq.sys[s]
			if len(top) > 10 {
				top = top[:10]
			}
			row[s] = top
		}
		dump[pq.q.ID] = row
	}
	b, _ := json.MarshalIndent(dump, "", " ")
	_ = os.WriteFile(filepath.Join(c.work, "perquery-"+slugRe.ReplaceAllString(c.model, "_")+".json"), b, 0o600)
	return os.WriteFile(filepath.Join(c.work, "report-"+slugRe.ReplaceAllString(c.model, "_")+".md"), []byte(sb.String()), 0o600)
}

func translationReport(c config, docs []xlang.Doc, orig map[string]string) string {
	var secs []float64
	var pt, et int
	var rep xlang.EntityReport
	var docsWithNumLoss int
	var n int
	var lostN, lostNames []string
	for _, d := range docs {
		if d.Lang != xlang.LangFR {
			continue
		}
		var t translation
		b, err := os.ReadFile(filepath.Join(c.modelDir("translations"), d.ID+".json"))
		if err != nil || json.Unmarshal(b, &t) != nil {
			continue
		}
		n++
		secs = append(secs, t.Seconds)
		pt += t.PromptTokens
		et += t.EvalTokens
		r := xlang.CheckEntities(orig[d.ID], t.Text)
		rep.Numbers += r.Numbers
		rep.NumbersLost += r.NumbersLost
		rep.Names += r.Names
		rep.NamesLost += r.NamesLost
		if r.NumbersLost > 0 {
			docsWithNumLoss++
		}
		for _, x := range r.LostNumbers {
			lostN = append(lostN, d.ID+":"+x)
		}
		for _, x := range r.LostNames {
			lostNames = append(lostNames, d.ID+":"+x)
		}
	}
	if n == 0 {
		return ""
	}
	sort.Float64s(secs)
	total := 0.0
	for _, s := range secs {
		total += s
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "\n## translation (%s, %d docs)\n\n", c.model, n)
	fmt.Fprintf(&sb, "- cost: median %.1f s/doc, mean %.1f, p90 %.1f, total %.0f s; tokens/doc in %d out %d\n",
		secs[n/2], total/float64(n), secs[n*9/10], total, pt/n, et/n)
	fmt.Fprintf(&sb, "- numbers/dates lost: %d of %d (%.1f%%); docs with a lost number: %d of %d\n",
		rep.NumbersLost, rep.Numbers, pct(rep.NumbersLost, rep.Numbers), docsWithNumLoss, n)
	fmt.Fprintf(&sb, "- proper names not found (upper bound, counts legitimate renderings): %d of %d (%.1f%%)\n",
		rep.NamesLost, rep.Names, pct(rep.NamesLost, rep.Names))
	fmt.Fprintf(&sb, "- lost numbers: %s\n- lost names: %s\n", strings.Join(lostN, " "), strings.Join(lostNames, " "))
	return sb.String()
}

func pct(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return 100 * float64(a) / float64(b)
}
