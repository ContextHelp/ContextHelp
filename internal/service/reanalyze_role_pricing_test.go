package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/storage/secret/memory"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/providers/providertest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/upgrade"
)

// callingStep is a step that, before it runs, makes one model call.
type callingStep struct {
	pipeline.PipelineStep
	call func(ctx context.Context) error
}

// Unwrap is the step it wraps, whose provider uses the checks read.
func (s callingStep) Unwrap() pipeline.PipelineStep { return s.PipelineStep }

func (s callingStep) Run(ctx context.Context, d *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	if err := s.call(ctx); err != nil {
		return nil, err
	}
	return s.PipelineStep.Run(ctx, d)
}

// roleServer answers every request with the reply of each role's backend:
// an OpenAI chat completion (1000 input, 0 output tokens) for vision and
// summarization, an Ollama embedding and model info otherwise.
func roleServer(t *testing.T) *http.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/show":
			_ = json.NewEncoder(w).Encode(map[string]any{"model_info": map[string]any{"general.architecture": "bert", "bert.context_length": 512}})
		case "/api/embed":
			_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": [][]float64{{0.1}}, "prompt_eval_count": 1000})
		default:
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"a reply"}}],"usage":{"prompt_tokens":1000,"completion_tokens":0,"total_tokens":1000}}`))
		}
	}))
	t.Cleanup(srv.Close)
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		cp := r.Clone(r.Context())
		u := *cp.URL
		u.Scheme, u.Host = "http", srv.Listener.Addr().String()
		cp.URL, cp.Host = &u, u.Host
		return http.DefaultTransport.RoundTrip(cp)
	})}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// roleCall makes one call of role to model (an Ollama server off this
// network for embedding, hosted OpenAI otherwise), through the provider
// the factory or the embedding resolver builds.
func roleCall(t *testing.T, role, model string) func(context.Context) error {
	t.Helper()
	c := roleServer(t)
	t.Setenv("OPENAI_API_KEY", "k")
	hosted := config.ProviderBackendConfig{Backend: "openai", Model: model}
	switch role {
	case "vision":
		v := providers.NewFactory(config.ProvidersConfig{Vision: hosted}, memory.New()).WithHTTPClient(c).Vision()
		return func(ctx context.Context) error { _, err := v.Analyze(ctx, []byte("img"), "image/png"); return err }
	case "summarization":
		s := providers.NewFactory(config.ProvidersConfig{Summarization: hosted}, memory.New()).WithHTTPClient(c).Summarization()
		return func(ctx context.Context) error {
			_, err := s.Summarize(ctx, providers.SummarizeRequest{Text: "text"})
			return err
		}
	default: // embedding
		e := providers.NewOllamaEmbeddingProvider("https://ollama.example.com", model, providers.WithOllamaEmbeddingHTTPClient(c))
		return func(ctx context.Context) error { _, err := e.Embed(ctx, "text"); return err }
	}
}

// pricedLLMEnv is a reanalysis env whose LLM is a hosted model the catalog
// prices, with text.long's tagger making one call of role to model first.
func pricedLLMEnv(t *testing.T, role, model string, prices ...providertest.Price) (*realEnv, string) {
	t.Helper()
	providertest.UseCatalog(t, append(prices, providertest.Price{Scheme: "openai", Model: "gpt-priced", Input: 0.001, Output: 0.001})...)
	t.Setenv("OPENAI_API_KEY", "test-key")
	e := newRealEnvWith(t, config.ProviderBackendConfig{Backend: "openai", Model: "gpt-priced"})
	id := enrichedObject(t, e)
	orig, err := e.reg.Get(pipeline.TextLong)
	require.NoError(t, err)
	var tagger pipeline.PipelineStep
	for _, st := range orig.Steps {
		if st.Name() == "tagger" {
			tagger = st
		}
	}
	require.NotNil(t, tagger)
	e.useText(t, e.textLongWith(t, "tagger", callingStep{PipelineStep: tagger, call: roleCall(t, role, model)}))
	return e, id
}

// In a budgeted run, a vision, summarization or embedding call no price
// covers stops the run at that object, left as stored, naming the role
// and model.
func TestReanalyzeBudgetedUnpricedRoleCallStopsRun(t *testing.T) {
	for role, want := range map[string]string{
		"vision":        "vision openai/gpt-unpriced",
		"summarization": "summarization openai/gpt-unpriced",
		"embedding":     "embedding ollama/gpt-unpriced",
	} {
		t.Run(role, func(t *testing.T) {
			e, id := pricedLLMEnv(t, role, "gpt-unpriced")
			before, err := e.driver.Objects().Get(ownerCtx(), id)
			require.NoError(t, err)

			w, err := workerRun(t, e, before.Pipeline, upgrade.WorkerOpts{BudgetUSD: 1e9})
			require.Error(t, err)
			assert.True(t, errors.Is(err, upgrade.ErrUnpricedModel), "err = %v", err)
			assert.Contains(t, err.Error(), want)
			sum, _ := w.LastRun()
			assert.Equal(t, 1, sum.Failed)
			after, err := e.driver.Objects().Get(ownerCtx(), id)
			require.NoError(t, err)
			assert.Equal(t, before.UpdatedAt, after.UpdatedAt, "nothing written")
		})
	}
}

// A hosted vision or summarization call the catalog prices is in the
// reanalysis's cost the budget charges: priced at $1 per input token, its
// 1000 tokens alone cost $1000.
func TestReanalyzePricedRoleCallCharged(t *testing.T) {
	for _, role := range []string{"vision", "summarization"} {
		t.Run(role, func(t *testing.T) {
			e, id := pricedLLMEnv(t, role, "gpt-role", providertest.Price{Scheme: "openai", Model: "gpt-role", Input: 1e6, Output: 1e6})
			_, cost, err := e.svc.ReanalyzeObject(ownerCtx(), id)
			require.NoError(t, err)
			assert.GreaterOrEqual(t, cost, 1000.0, "the %s call is charged", role)
		})
	}
}
