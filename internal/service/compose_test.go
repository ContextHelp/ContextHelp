package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/compose"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/providers/providertest"
	"github.com/ideacrafterslabs/ctxt/internal/retrieval"
	kitllm "hop.top/kit/go/ai/llm"
)

// fakeWriter is a language model that answers from a function and records
// every prompt it was sent.
type fakeWriter struct {
	mu      sync.Mutex
	prompts []string
	fn      func(prompt string) string
}

func (f *fakeWriter) Generate(_ context.Context, prompt string) (string, error) {
	f.mu.Lock()
	f.prompts = append(f.prompts, prompt)
	f.mu.Unlock()
	return f.fn(prompt), nil
}

func (f *fakeWriter) sent() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.prompts, "\n")
}

type fakeModels struct{ m ComposeModel }

func (f fakeModels) ComposeModel(context.Context) ComposeModel { return f.m }

func citeFirst(section string) func(string) string {
	return func(prompt string) string {
		b, _ := json.Marshal([]map[string]any{{"section": section, "statement": "The station was commissioned in 2031.", "ids": []int{1}}})
		return string(b)
	}
}

func composeWorld(t *testing.T, model ComposeModel) (*Service, *consolidateStore) {
	svc, st := newConsolidateService(t)
	svc.composeModels = fakeModels{model}
	st.entity("org/zorblax", [3]string{"en", "Zorblax Station", ""}, [3]string{"fr", "Station Zorblaxe", ""})
	st.object("en1", []string{"public"}, false, cspec{cdEn, "en", []string{"org/zorblax"}})
	st.object("fr1", []string{"public"}, false, cspec{cdFr, "fr", []string{"org/zorblax"}})
	st.filler(20)
	return svc, st
}

func localModel(w compose.Generator) ComposeModel {
	return ComposeModel{LLM: w, Name: "ollama/test", Local: true, Scheme: "ollama", Model: "test"}
}

func TestComposeAbout_WritesFromTheStoredClaims(t *testing.T) {
	w := &fakeWriter{fn: citeFirst("answer")}
	svc, _ := composeWorld(t, localModel(w))
	res, err := svc.ComposeAbout(ownerCtx(), ComposeRequest{Query: "When was the Zorblax Station commissioned?"}, retrieval.SemanticSource{})
	require.NoError(t, err)
	require.NotNil(t, res.Result)
	assert.Equal(t, compose.Answer, res.Selection.Structure, "a short factual question is an answer")
	assert.Equal(t, "en", res.Language)
	assert.Contains(t, res.Text, "The station was commissioned in 2031.")
	assert.Contains(t, res.Text, "> "+cdEn+"\n", "the quote is the stored passage, verbatim")
	assert.Contains(t, res.Text, "[ref:en1#en1/claim/0]")
	require.NotNil(t, res.Model)
	assert.True(t, res.Model.Local)
	assert.Zero(t, res.CostUSD)
	assert.True(t, res.CostKnown)
	assert.Equal(t, 1, res.Calls)
	// The French passage came through the entity too, and the writer saw it.
	assert.Contains(t, w.sent(), "mise en service")
}

func TestComposeAbout_LanguageFromConfigAndRequest(t *testing.T) {
	w := &fakeWriter{fn: citeFirst("answer")}
	svc, _ := composeWorld(t, localModel(w))
	svc.Cfg.Language = "fr"
	res, err := svc.ComposeAbout(ownerCtx(), ComposeRequest{Query: "When was the Zorblax Station commissioned?", Structure: compose.Brief}, retrieval.SemanticSource{})
	require.NoError(t, err)
	assert.Equal(t, "fr", res.Language)
	assert.Contains(t, res.Text, "## Sources")
	assert.Contains(t, w.sent(), "French")

	res, err = svc.ComposeAbout(ownerCtx(), ComposeRequest{Query: "Zorblax Station", Structure: compose.Brief, Language: "en"}, retrieval.SemanticSource{})
	require.NoError(t, err)
	assert.Equal(t, "en", res.Language, "the request beats the instance")
}

func TestComposeAbout_Invalid(t *testing.T) {
	svc, _ := composeWorld(t, localModel(&fakeWriter{fn: citeFirst("answer")}))
	for name, req := range map[string]ComposeRequest{
		"empty query":       {Query: " "},
		"unknown structure": {Query: "x", Structure: "essay"},
		"bad language":      {Query: "x", Language: "xx"},
		"negative budget":   {Query: "x", BudgetUSD: -1},
	} {
		_, err := svc.ComposeAbout(ownerCtx(), req, retrieval.SemanticSource{})
		assert.ErrorIs(t, err, ErrInvalidCompose, name)
	}
}

func TestComposeAbout_DryRunCallsNoModel(t *testing.T) {
	w := &fakeWriter{fn: citeFirst("answer")}
	svc, _ := composeWorld(t, localModel(w))
	res, err := svc.ComposeAbout(ownerCtx(), ComposeRequest{Query: "Zorblax Station", DryRun: true}, retrieval.SemanticSource{})
	require.NoError(t, err)
	assert.Empty(t, w.prompts, "no model call")
	assert.True(t, res.DryRun)
	assert.Nil(t, res.Result)
	assert.Equal(t, compose.Brief, res.Plan.Selection.Structure)
	assert.Positive(t, res.Plan.Statements)
	assert.Positive(t, res.Plan.Calls)
	assert.Positive(t, res.Plan.InputTokens)
	assert.Zero(t, res.CostUSD)
	assert.True(t, res.CostKnown)
	assert.Empty(t, res.Refusal)
}

func TestComposeAbout_NoModelIsRefusedAndDryRunSaysWhy(t *testing.T) {
	svc, _ := composeWorld(t, ComposeModel{Why: "the language model is unavailable (ollama)"})
	_, err := svc.ComposeAbout(ownerCtx(), ComposeRequest{Query: "Zorblax Station"}, retrieval.SemanticSource{})
	require.ErrorIs(t, err, ErrComposeNoWriter)
	assert.Contains(t, err.Error(), "unavailable")
	res, err := svc.ComposeAbout(ownerCtx(), ComposeRequest{Query: "Zorblax Station", DryRun: true}, retrieval.SemanticSource{})
	require.NoError(t, err)
	assert.Contains(t, res.Refusal, "unavailable")
}

// Hosted-model rules, one case each (ADR-087 section 5).
func TestChooseWriter_LocalAndHostedRules(t *testing.T) {
	gen := &fakeWriter{fn: citeFirst("answer")}
	hosted := ComposeModel{LLM: gen, Name: "openai/gpt-x", Scheme: "openai", Model: "gpt-x"}
	local := localModel(gen)
	yes, no := func() bool { return true }, func() bool { return false }
	cfg := func(f func(*config.KnowledgeComposeConfig)) config.KnowledgeComposeConfig {
		c := config.KnowledgeComposeConfig{}
		f(&c)
		return c
	}
	cases := []struct {
		name   string
		m      ComposeModel
		c      config.KnowledgeComposeConfig
		owner  bool
		priced func() bool
		want   error
		hosted bool
	}{
		{"local, owner", local, cfg(func(*config.KnowledgeComposeConfig) {}), true, no, nil, false},
		{"local, shared viewer", local, cfg(func(*config.KnowledgeComposeConfig) {}), false, no, nil, false},
		{"local with local_only", local, cfg(func(c *config.KnowledgeComposeConfig) { c.LocalOnly = true }), true, no, nil, false},
		{"hosted, owner, priced", hosted, cfg(func(*config.KnowledgeComposeConfig) {}), true, yes, nil, true},
		{"hosted, owner, unpriced", hosted, cfg(func(*config.KnowledgeComposeConfig) {}), true, no, ErrComposeUnpriced, true},
		{"hosted, shared viewer, default", hosted, cfg(func(*config.KnowledgeComposeConfig) {}), false, yes, ErrComposeHostedDenied, true},
		{"hosted, shared viewer, allowed", hosted, cfg(func(c *config.KnowledgeComposeConfig) { c.AllowHostedForShared = true }), false, yes, nil, true},
		{"hosted with local_only", hosted, cfg(func(c *config.KnowledgeComposeConfig) { c.LocalOnly = true }), true, yes, ErrComposeLocalOnly, true},
		{"no model", ComposeModel{Why: "none"}, cfg(func(*config.KnowledgeComposeConfig) {}), true, yes, ErrComposeNoWriter, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := chooseWriter(c.m, c.c, c.owner, 0, c.priced)
			if c.want == nil {
				assert.NoError(t, got.refusal)
			} else {
				assert.ErrorIs(t, got.refusal, c.want)
			}
			assert.Equal(t, c.hosted, got.hosted)
		})
	}
	assert.Equal(t, 0.25, chooseWriter(hosted, config.KnowledgeComposeConfig{}, true, 0, yes).budget, "the default budget")
	assert.Equal(t, 1.0, chooseWriter(hosted, config.KnowledgeComposeConfig{BudgetUSD: 1}, true, 0, yes).budget)
	assert.Equal(t, 0.5, chooseWriter(hosted, config.KnowledgeComposeConfig{BudgetUSD: 1}, true, 0.5, yes).budget, "--budget beats the config")
}

// A hosted writer is denied for a viewer who is not the owner, through the
// service and not only in the rule.
func TestComposeAbout_HostedDeniedForSharedViewer(t *testing.T) {
	w := &fakeWriter{fn: citeFirst("answer")}
	svc, st := composeWorld(t, ComposeModel{LLM: w, Name: "openai/gpt-x", Scheme: "openai", Model: "gpt-x"})
	_, err := svc.ComposeAbout(st.viewer(true), ComposeRequest{Query: "Zorblax Station"}, retrieval.SemanticSource{})
	require.ErrorIs(t, err, ErrComposeHostedDenied)
	assert.Empty(t, w.prompts, "nothing was sent")
}

// Passages of classed objects never reach a hosted provider: the owner sees
// them in the set, the hosted writer is not shown them.
func TestWithholdClassed_NeverSentToAHostedWriter(t *testing.T) {
	svc, st := newConsolidateService(t)
	st.entity("org/zorblax", [3]string{"en", "Zorblax Station", ""})
	st.object("vis1", []string{"public"}, false, cspec{cdEn, "en", []string{"org/zorblax"}})
	st.object("cls1", []string{"public"}, true, cspec{"Zorblax Station keeps a PERSONAL-CLASSED diary.", "en", []string{"org/zorblax"}})
	st.filler(20)
	set, err := svc.Consolidate(ownerCtx(), ConsolidateRequest{Query: "Zorblax Station"}, retrieval.SemanticSource{})
	require.NoError(t, err)
	has := func(s *consolidate.KnowledgeSet, needle string) bool {
		for _, x := range s.Statements {
			for _, e := range x.Evidence {
				if strings.Contains(e.Quote, needle) {
					return true
				}
			}
		}
		return false
	}
	require.True(t, has(set.KnowledgeSet, "PERSONAL-CLASSED"), "the owner's set holds the classed claim")
	kept, n := svc.withholdClassed(ownerCtx(), set.KnowledgeSet)
	assert.False(t, has(kept, "PERSONAL-CLASSED"))
	assert.True(t, has(kept, "commissioned"))
	assert.Equal(t, 1, n)
}

func TestWithholdClassed_DropsAThreadWhole(t *testing.T) {
	svc, st := newConsolidateService(t)
	st.entity("org/zorblax", [3]string{"en", "Zorblax Station", ""})
	st.object("vis1", []string{"public"}, false, cspec{cdEn, "en", []string{"org/zorblax"}})
	st.object("cls1", []string{"public"}, true, cspec{"Zorblax Station was commissioned in 2040 per the PERSONAL-CLASSED ledger.", "en", []string{"org/zorblax"}})
	st.link("contradicts", "vis1/claim/0", "cls1/claim/0")
	st.filler(20)
	set, err := svc.Consolidate(ownerCtx(), ConsolidateRequest{Query: "Zorblax Station"}, retrieval.SemanticSource{})
	require.NoError(t, err)
	require.Len(t, set.Threads, 1)
	kept, n := svc.withholdClassed(ownerCtx(), set.KnowledgeSet)
	assert.Empty(t, kept.Threads, "a thread is never left with one side")
	assert.Equal(t, 2, n, "both sides are left out")
	for _, s := range kept.Statements {
		assert.Empty(t, s.Thread)
	}
}

func TestBudgetGenerator_RefusesWhenTheCostIsUnknown(t *testing.T) {
	inner := &fakeWriter{fn: citeFirst("answer")}
	ctx, rec := providers.WithCallRecorder(context.Background())
	g := &budgetGenerator{inner: inner, rec: rec, budget: 0.25}
	_, err := g.Generate(ctx, "first")
	require.NoError(t, err)
	providers.ReportUsage(ctx, providers.CallUsage{Scheme: "openai", Model: "gpt-x", Unmetered: true})
	_, err = g.Generate(ctx, "second")
	require.ErrorIs(t, err, ErrComposeBudget)
	assert.Len(t, inner.prompts, 1, "the second call was never made")
}

func TestConsolidate_TranslateWritesTextMainWithTheWriter(t *testing.T) {
	w := &fakeWriter{fn: func(p string) string {
		var rows []map[string]any
		for i := 1; i <= 20; i++ {
			if strings.Contains(p, fmt.Sprintf("[%d] ", i)) {
				rows = append(rows, map[string]any{"n": i, "text": fmt.Sprintf("Translated %d.", i)})
			}
		}
		b, _ := json.Marshal(rows)
		return string(b)
	}}
	svc, _ := composeWorld(t, localModel(w))
	res, err := svc.Consolidate(ownerCtx(), ConsolidateRequest{Query: "Zorblax Station", Translate: true}, retrieval.SemanticSource{})
	require.NoError(t, err)
	require.NotNil(t, res.Translation)
	assert.Equal(t, consolidate.TranslationOK, res.Translation.Status)
	var fr, translated int
	for _, s := range res.Statements {
		if s.Lang == "fr" {
			fr++
			assert.NotEmpty(t, s.TextMain, "a French statement gets its text in English")
		}
		if s.TextMain != "" {
			translated++
		}
	}
	assert.Positive(t, fr)
	assert.Equal(t, fr, translated, "statements already in English are not translated")
}

func TestConsolidate_TranslateWithoutAWriterSaysSo(t *testing.T) {
	svc, _ := composeWorld(t, ComposeModel{Why: "no language model is configured"})
	res, err := svc.Consolidate(ownerCtx(), ConsolidateRequest{Query: "Zorblax Station", Translate: true}, retrieval.SemanticSource{})
	require.NoError(t, err)
	require.NotNil(t, res.Translation)
	assert.Equal(t, consolidate.TranslationUnavailable, res.Translation.Status)
	assert.Contains(t, res.Translation.Notice, "no language model")
	for _, s := range res.Statements {
		assert.Empty(t, s.TextMain)
	}
}

func TestConsolidate_TranslateFailureIsPartialNotSilent(t *testing.T) {
	w := &fakeWriter{fn: func(string) string { return "not json" }}
	svc, _ := composeWorld(t, localModel(w))
	res, err := svc.Consolidate(ownerCtx(), ConsolidateRequest{Query: "Zorblax Station", Translate: true}, retrieval.SemanticSource{})
	require.NoError(t, err)
	require.NotNil(t, res.Translation)
	assert.Equal(t, consolidate.TranslationUnavailable, res.Translation.Status)
	assert.NotEmpty(t, res.Translation.Notice)
}

// A hosted model the catalog prices: the call stops when the recorded spend
// reaches the budget, and the estimate over the budget is refused before any
// call.
func TestBudgetGenerator_StopsAtTheBudget(t *testing.T) {
	providertest.UseCatalog(t, providertest.Price{Scheme: "openai", Model: "gpt-x", Input: 10, Output: 30})
	inner := &fakeWriter{fn: citeFirst("answer")}
	ctx, rec := providers.WithCallRecorder(context.Background())
	g := &budgetGenerator{inner: inner, rec: rec, budget: 0.05}
	_, err := g.Generate(ctx, "first")
	require.NoError(t, err)
	// 2,000 input tokens at $10 per million and 1,000 output at $30: $0.05.
	providers.ReportUsage(ctx, providers.CallUsage{Scheme: "openai", Model: "gpt-x", Usage: kitllm.Usage{PromptTokens: 2000, CompletionTokens: 1000}})
	_, err = g.Generate(ctx, "second")
	require.ErrorIs(t, err, ErrComposeBudget)
	assert.Len(t, inner.prompts, 1, "the second call was never made")
}

func TestComposeAbout_HostedEstimateOverTheBudgetIsRefusedBeforeACall(t *testing.T) {
	providertest.UseCatalog(t, providertest.Price{Scheme: "openai", Model: "gpt-x", Input: 100000, Output: 100000})
	w := &fakeWriter{fn: citeFirst("answer")}
	svc, _ := composeWorld(t, ComposeModel{LLM: w, Name: "openai/gpt-x", Scheme: "openai", Model: "gpt-x"})

	_, err := svc.ComposeAbout(ownerCtx(), ComposeRequest{Query: "Zorblax Station"}, retrieval.SemanticSource{})
	require.ErrorIs(t, err, ErrComposeBudget)
	assert.Empty(t, w.prompts, "no call was made")

	dry, err := svc.ComposeAbout(ownerCtx(), ComposeRequest{Query: "Zorblax Station", DryRun: true}, retrieval.SemanticSource{})
	require.NoError(t, err)
	assert.Contains(t, dry.Refusal, "over budget")
	assert.True(t, dry.CostKnown)
	assert.Greater(t, dry.CostUSD, 0.25)
	assert.False(t, dry.Model.Local)

	// A bigger budget lets it through; an unpriced hosted model never does.
	ok, err := svc.ComposeAbout(ownerCtx(), ComposeRequest{Query: "Zorblax Station", Structure: compose.Answer, BudgetUSD: 1e9}, retrieval.SemanticSource{})
	require.NoError(t, err)
	assert.NotNil(t, ok.Result)
	svc2, _ := composeWorld(t, ComposeModel{LLM: w, Name: "openai/other", Scheme: "openai", Model: "other"})
	_, err = svc2.ComposeAbout(ownerCtx(), ComposeRequest{Query: "Zorblax Station"}, retrieval.SemanticSource{})
	require.ErrorIs(t, err, ErrComposeUnpriced)
}
