package providers_test

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"hop.top/kit/go/storage/secret/memory"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/providers/providertest"
)

// visionReplies are a reply of each hosted vision backend that reports
// 1000 input (image included) and 500 output tokens.
var visionReplies = map[string]string{
	"openai":     `{"choices":[{"message":{"content":"a cat"}}],"usage":{"prompt_tokens":1000,"completion_tokens":500,"total_tokens":1500}}`,
	"openrouter": `{"choices":[{"message":{"content":"a cat"}}],"usage":{"prompt_tokens":1000,"completion_tokens":500,"total_tokens":1500}}`,
	"anthropic":  `{"content":[{"type":"text","text":"a cat"}],"usage":{"input_tokens":1000,"output_tokens":500}}`,
	"gemini":     `{"candidates":[{"content":{"parts":[{"text":"a cat"}]}}],"usageMetadata":{"promptTokenCount":1000,"candidatesTokenCount":400,"thoughtsTokenCount":100,"totalTokenCount":1500}}`,
}

// visionCall makes one vision call through a factory for vision config c,
// every request answered with body, and returns what the recorder holds.
func visionCall(t *testing.T, c config.ProviderBackendConfig, body string) (float64, []providers.CallUsage, []providers.CallUsage) {
	t.Helper()
	keys := memory.New()
	for _, k := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "GEMINI_API_KEY", "OPENROUTER_API_KEY"} {
		t.Setenv(k, "k")
	}
	f := providers.NewFactory(config.ProvidersConfig{Vision: c}, keys).WithHTTPClient(client(t, body))
	ctx, rec := providers.WithCallRecorder(context.Background())
	if _, err := f.Vision().Analyze(ctx, []byte("img"), "image/png"); err != nil {
		t.Fatalf("analyze: %v", err)
	}
	usd, unpriced := rec.Cost(ctx)
	return usd, unpriced, rec.Usage()
}

// A hosted vision call costs the tokens its reply reports at the catalog
// price of its model, image tokens as input; gemini's catalog provider is
// google, and its thinking tokens are output.
func TestVisionCallCostAtCatalogPrices(t *testing.T) {
	for backend, model := range map[string]string{
		"openai": "gpt-v", "anthropic": "claude-v", "gemini": "gemini-v", "openrouter": "vendor/model-v",
	} {
		t.Run(backend, func(t *testing.T) {
			scheme := backend
			if backend == "gemini" {
				scheme = "google"
			}
			providertest.UseCatalog(t, providertest.Price{Scheme: scheme, Model: model, Input: 2, Output: 8})
			usd, unpriced, usage := visionCall(t, config.ProviderBackendConfig{Backend: backend, Model: model}, visionReplies[backend])
			// 1000 input at 2 plus 500 output at 8 per million.
			if math.Abs(usd-0.006) > 1e-12 || len(unpriced) != 0 {
				t.Errorf("cost = %v, unpriced %+v; want 0.006, none", usd, unpriced)
			}
			if len(usage) != 1 || usage[0].Role != "vision" || usage[0].Scheme != backend || usage[0].Model != model {
				t.Errorf("usage = %+v", usage)
			}
		})
	}
}

// An anthropic vision reply's prompt-cache tokens are charged at the
// model's cache rates, apart from its input tokens.
func TestVisionCallAnthropicCacheTokens(t *testing.T) {
	providertest.UseCatalog(t, providertest.Price{Scheme: "anthropic", Model: "claude-v", Input: 2, Output: 8, CacheRead: 0.5, CacheWrite: 4})
	usd, unpriced, usage := visionCall(t, config.ProviderBackendConfig{Backend: "anthropic", Model: "claude-v"},
		`{"content":[{"type":"text","text":"a cat"}],"usage":{"input_tokens":1000,"output_tokens":500,"cache_read_input_tokens":2000,"cache_creation_input_tokens":1000}}`)
	// 1000 input at 2, 500 output at 8, 2000 cache read at 0.5 and 1000
	// cache write at 4 per million: 0.002 + 0.004 + 0.001 + 0.004.
	if math.Abs(usd-0.011) > 1e-12 || len(unpriced) != 0 {
		t.Errorf("cost = %v, unpriced %+v; want 0.011, none", usd, unpriced)
	}
	if len(usage) != 1 || usage[0].Usage.CacheReadTokens != 2000 || usage[0].Usage.CacheCreationTokens != 1000 || usage[0].Usage.TotalTokens != 4500 {
		t.Errorf("usage = %+v", usage)
	}
}

// A hosted vision model the catalog does not price, or a reply that
// reports no usage, is not counted: the call is listed unpriced.
func TestVisionCallUnpriced(t *testing.T) {
	t.Run("model not in catalog", func(t *testing.T) {
		providertest.UseCatalog(t, providertest.Price{Scheme: "openai", Model: "gpt-other", Input: 1, Output: 1})
		usd, unpriced, _ := visionCall(t, config.ProviderBackendConfig{Backend: "openai", Model: "gpt-v"}, visionReplies["openai"])
		if usd != 0 || len(unpriced) != 1 || unpriced[0].Name() != "vision openai/gpt-v" {
			t.Errorf("cost = %v, unpriced %+v", usd, unpriced)
		}
	})
	t.Run("no usage reported", func(t *testing.T) {
		providertest.UseCatalog(t, providertest.Price{Scheme: "openai", Model: "gpt-v", Input: 1, Output: 1})
		usd, unpriced, _ := visionCall(t, config.ProviderBackendConfig{Backend: "openai", Model: "gpt-v"},
			`{"choices":[{"message":{"content":"a cat"}}]}`)
		if usd != 0 || len(unpriced) != 1 || !unpriced[0].Unmetered {
			t.Errorf("cost = %v, unpriced %+v; want one unmetered call", usd, unpriced)
		}
	})
}

// A local Ollama vision server is free; one off this network is the
// operator's own and has no price.
func TestVisionCallOllamaLocality(t *testing.T) {
	providertest.UseCatalog(t)
	reply := `{"response":"a cat","done":true,"prompt_eval_count":900,"eval_count":90}`
	local := serve(t, reply)
	usd, unpriced, usage := visionCall(t, config.ProviderBackendConfig{Backend: "ollama", Model: "llava", Endpoint: local}, reply)
	if usd != 0 || len(unpriced) != 0 || len(usage) != 1 || !usage[0].Local || usage[0].Usage.PromptTokens != 900 {
		t.Errorf("local: cost = %v, unpriced %+v, usage %+v", usd, unpriced, usage)
	}
	_, unpriced, _ = visionCall(t, config.ProviderBackendConfig{Backend: "ollama", Model: "llava", Endpoint: "https://ollama.example.com"}, reply)
	if len(unpriced) != 1 || unpriced[0].Name() != "vision ollama/llava" {
		t.Errorf("remote: unpriced %+v", unpriced)
	}
}

// ollamaEmbedServer answers /api/show with a context length and /api/embed
// with one vector, reporting the prompt tokens.
func ollamaEmbedServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/show" {
			_ = json.NewEncoder(w).Encode(map[string]any{"model_info": map[string]any{"general.architecture": "bert", "bert.context_length": 512}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": [][]float64{{0.1, 0.2}}, "prompt_eval_count": 12})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// An embedding call is recorded: on a local server it is free, on one off
// this network it has no price.
func TestEmbeddingCallUsage(t *testing.T) {
	providertest.UseCatalog(t)
	srv := ollamaEmbedServer(t)
	for name, tc := range map[string]struct {
		endpoint string
		client   *http.Client
		priced   bool
	}{
		"local":  {srv.URL, srv.Client(), true},
		"remote": {"https://ollama.example.com", &http.Client{Transport: redirect{to: srv.URL}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			p := providers.NewOllamaEmbeddingProvider(tc.endpoint, "nomic", providers.WithOllamaEmbeddingHTTPClient(tc.client))
			ctx, rec := providers.WithCallRecorder(context.Background())
			if _, err := p.Embed(ctx, "text"); err != nil {
				t.Fatalf("embed: %v", err)
			}
			usage := rec.Usage()
			if len(usage) != 1 || usage[0].Role != "embedding" || usage[0].Usage.PromptTokens != 12 {
				t.Fatalf("usage = %+v", usage)
			}
			_, unpriced := rec.Cost(ctx)
			if got := len(unpriced) == 0; got != tc.priced {
				t.Errorf("priced = %v, want %v (unpriced %+v)", got, tc.priced, unpriced)
			}
		})
	}
}

// A summarization call is recorded under the summarization role: a hosted
// one at its catalog price, a local Ollama one free, a remote one unpriced.
func TestSummarizationCallUsage(t *testing.T) {
	providertest.UseCatalog(t, providertest.Price{Scheme: "openai", Model: "gpt-s", Input: 2, Output: 8})
	t.Setenv("OPENAI_API_KEY", "k")
	ollamaReply := `{"message":{"content":"a summary"},"prompt_eval_count":50,"eval_count":5}`
	for name, tc := range map[string]struct {
		c      config.ProviderBackendConfig
		body   string
		usd    float64
		priced bool
	}{
		"hosted priced": {config.ProviderBackendConfig{Backend: "openai", Model: "gpt-s"},
			`{"choices":[{"message":{"content":"a summary"}}],"usage":{"prompt_tokens":1000,"completion_tokens":500,"total_tokens":1500}}`, 0.006, true},
		"hosted unpriced": {config.ProviderBackendConfig{Backend: "openai", Model: "gpt-unpriced"},
			`{"choices":[{"message":{"content":"a summary"}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`, 0, false},
		"hosted no usage": {config.ProviderBackendConfig{Backend: "openai", Model: "gpt-s"},
			`{"choices":[{"message":{"content":"a summary"}}]}`, 0, false},
		"ollama local":  {config.ProviderBackendConfig{Backend: "ollama", Model: "m", Endpoint: "http://127.0.0.1:11434"}, ollamaReply, 0, true},
		"ollama remote": {config.ProviderBackendConfig{Backend: "ollama", Model: "m", Endpoint: "https://ollama.example.com"}, ollamaReply, 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := providers.NewFactory(config.ProvidersConfig{Summarization: tc.c}, memory.New()).WithHTTPClient(client(t, tc.body))
			ctx, rec := providers.WithCallRecorder(context.Background())
			if _, err := f.Summarization().Summarize(ctx, providers.SummarizeRequest{Text: "some text"}); err != nil {
				t.Fatalf("summarize: %v", err)
			}
			usage := rec.Usage()
			if len(usage) != 1 || usage[0].Role != "summarization" {
				t.Fatalf("usage = %+v", usage)
			}
			usd, unpriced := rec.Cost(ctx)
			if math.Abs(usd-tc.usd) > 1e-12 || (len(unpriced) == 0) != tc.priced {
				t.Errorf("cost = %v, unpriced %+v; want %v, priced %v", usd, unpriced, tc.usd, tc.priced)
			}
		})
	}
}
