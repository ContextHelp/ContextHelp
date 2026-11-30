package providers_test

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/providers/providertest"
)

func serve(t *testing.T, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func client(t *testing.T, body string) *http.Client {
	t.Helper()
	url := serve(t, body)
	return &http.Client{Transport: redirect{to: url}}
}

// redirect sends every request to a test server, whatever host it names.
type redirect struct{ to string }

func (r redirect) RoundTrip(req *http.Request) (*http.Response, error) {
	cp := req.Clone(req.Context())
	u := *cp.URL
	u.Scheme, u.Host = "http", r.to[len("http://"):]
	cp.URL, cp.Host = &u, u.Host
	return http.DefaultTransport.RoundTrip(cp)
}

// A hosted call costs its tokens at the catalog price; a local one is
// free; a hosted model the catalog does not price is listed, not counted.
func TestCallRecorderCostAtCatalogPrices(t *testing.T) {
	providertest.UseCatalog(t,
		providertest.Price{Scheme: "openai", Model: "gpt-priced", Input: 2, Output: 8},
		providertest.Price{Scheme: "anthropic", Model: "claude-priced", Input: 3, Output: 15},
	)
	ctx, rec := providers.WithCallRecorder(context.Background())
	calls := []providers.LLMProvider{
		providers.NewOpenAILLMProvider("k", "gpt-priced").WithHTTPClient(client(t,
			`{"choices":[{"message":{"content":"a"}}],"usage":{"prompt_tokens":1000,"completion_tokens":500,"total_tokens":1500}}`)),
		providers.NewAnthropicLLMProvider("k", "claude-priced").WithHTTPClient(client(t,
			`{"content":[{"type":"text","text":"b"}],"usage":{"input_tokens":2000,"output_tokens":100}}`)),
		providers.NewOllamaLLMProvider(serve(t, `{"message":{"content":"c"},"done":true,"prompt_eval_count":9000,"eval_count":9000}`), "m"),
		providers.NewOpenAICompatibleLLMProvider(serve(t,
			`{"choices":[{"message":{"content":"d"}}],"usage":{"prompt_tokens":9000,"completion_tokens":9000,"total_tokens":18000}}`)+"/v1", "mlx-model"),
		providers.NewOpenAILLMProvider("k", "gpt-unpriced").WithHTTPClient(client(t,
			`{"choices":[{"message":{"content":"e"}}],"usage":{"prompt_tokens":7,"completion_tokens":7,"total_tokens":14}}`)),
	}
	for _, p := range calls {
		if _, err := p.Generate(ctx, "p"); err != nil {
			t.Fatalf("%s: %v", p.Name(), err)
		}
	}
	usd, unpriced := rec.Cost(ctx)
	// openai: 1000 prompt at 2 plus 500 completion at 8 per million is 0.006;
	// anthropic: 2000 at 3 plus 100 at 15 per million is 0.0075.
	if math.Abs(usd-0.0135) > 1e-12 {
		t.Errorf("cost = %v, want 0.0135", usd)
	}
	if len(unpriced) != 1 || unpriced[0].Model != "gpt-unpriced" || unpriced[0].Usage.TotalTokens != 14 {
		t.Errorf("unpriced = %+v", unpriced)
	}
}

// A call marked local is free whatever the catalog says; unmarked, a model
// the catalog does not price has no cost.
func TestCallUsageLocalIsFree(t *testing.T) {
	providertest.UseCatalog(t)
	u := providers.CallUsage{Scheme: "openai", Model: "m"}
	if _, ok := u.Cost(context.Background()); ok {
		t.Error("remote compatible call priced")
	}
	u.Local = true
	if c, ok := u.Cost(context.Background()); !ok || c != 0 {
		t.Errorf("local call cost = %v, %v", c, ok)
	}
}

// An openai-compatible call is recorded under openai-compatible, never
// openai: a remote gateway serving an OpenAI-named model is not billed at
// OpenAI's price, it is unpriced. Its locality agrees with gating's: a
// private endpoint the proxy settings send through a proxy is not free.
func TestOpenAICompatibleCallCost(t *testing.T) {
	providertest.UseCatalog(t, providertest.Price{Scheme: "openai", Model: "gpt-priced", Input: 2, Output: 8})
	body := `{"choices":[{"message":{"content":"d"}}],"usage":{"prompt_tokens":1000,"completion_tokens":500,"total_tokens":1500}}`
	for _, tc := range []struct {
		name, endpoint, proxy string
		local, priced         bool
	}{
		{"loopback", "http://127.0.0.1:8080/v1", "", true, true},
		{"loopback with proxy set", "http://127.0.0.1:8080/v1", "http://proxy.example:3128", true, true},
		{"private", "http://192.168.1.20:8080/v1", "", true, true},
		{"private through proxy", "http://192.168.1.20:8080/v1", "http://proxy.example:3128", false, false},
		{"remote gateway", "https://llm.example.net/v1", "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy"} {
				t.Setenv(k, "")
			}
			if tc.proxy != "" {
				t.Setenv("HTTP_PROXY", tc.proxy)
				t.Setenv("HTTPS_PROXY", tc.proxy)
			}
			ctx, rec := providers.WithCallRecorder(context.Background())
			p := providers.NewOpenAICompatibleLLMProvider(tc.endpoint, "gpt-priced").WithHTTPClient(client(t, body))
			if _, err := p.Generate(ctx, "p"); err != nil {
				t.Fatal(err)
			}
			u := rec.Usage()
			if len(u) != 1 || u[0].Scheme != "openai-compatible" || u[0].Local != tc.local {
				t.Fatalf("usage = %+v, want scheme openai-compatible, local %v", u, tc.local)
			}
			usd, unpriced := rec.Cost(ctx)
			if tc.priced && (usd != 0 || len(unpriced) != 0) {
				t.Errorf("local call: cost %v, unpriced %+v; want free", usd, unpriced)
			}
			if !tc.priced && (usd != 0 || len(unpriced) != 1) {
				t.Errorf("remote compatible call: cost %v, unpriced %+v; want unpriced, not OpenAI's price", usd, unpriced)
			}
		})
	}
}

// A remote openai-compatible call is unpriced whatever the catalog holds:
// no catalog entry speaks for an operator's own gateway.
func TestCallUsageRemoteCompatibleIsUnpriced(t *testing.T) {
	providertest.UseCatalog(t, providertest.Price{Scheme: "openai-compatible", Model: "gpt-priced", Input: 2, Output: 8})
	u := providers.CallUsage{Scheme: "openai-compatible", Model: "gpt-priced"}
	if c, ok := u.Cost(context.Background()); ok {
		t.Errorf("remote compatible call priced at %v", c)
	}
	u.Local = true
	if c, ok := u.Cost(context.Background()); !ok || c != 0 {
		t.Errorf("local compatible call cost = %v, %v; want free", c, ok)
	}
}

// An Ollama server off this machine and network is the operator's own:
// unpriced, though kit prices the ollama scheme at $0 on any host. One on
// this machine stays free.
func TestOllamaCallCost(t *testing.T) {
	providertest.UseCatalog(t)
	body := `{"message":{"content":"hi"},"done":true,"prompt_eval_count":5,"eval_count":3}`
	for _, tc := range []struct {
		endpoint string
		priced   bool
	}{
		{"http://127.0.0.1:11434", true},
		{"http://localhost:11434", true},
		{"https://ollama.example.com", false},
	} {
		t.Run(tc.endpoint, func(t *testing.T) {
			for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy"} {
				t.Setenv(k, "")
			}
			ctx, rec := providers.WithCallRecorder(context.Background())
			p := providers.NewOllamaLLMProvider(tc.endpoint, "m").WithHTTPClient(client(t, body))
			if _, err := p.Generate(ctx, "p"); err != nil {
				t.Fatal(err)
			}
			usd, unpriced := rec.Cost(ctx)
			if usd != 0 || (len(unpriced) == 0) != tc.priced {
				t.Errorf("cost %v, unpriced %+v; want priced %v", usd, unpriced, tc.priced)
			}
		})
	}
}

// A hosted llm reply that reports no usage is not $0: kit reads it as zero
// tokens, so the call is listed unpriced (unmetered). A local server's reply
// without usage stays free.
func TestLLMCallWithoutUsageIsUnmetered(t *testing.T) {
	providertest.UseCatalog(t, providertest.Price{Scheme: "openai", Model: "gpt-priced", Input: 2, Output: 8})
	ctx, rec := providers.WithCallRecorder(context.Background())
	hosted := providers.NewOpenAILLMProvider("k", "gpt-priced").WithHTTPClient(client(t, `{"choices":[{"message":{"content":"a"}}]}`))
	if _, err := hosted.Generate(ctx, "p"); err != nil {
		t.Fatal(err)
	}
	usd, unpriced := rec.Cost(ctx)
	if usd != 0 || len(unpriced) != 1 || !unpriced[0].Unmetered || unpriced[0].Name() != "llm openai/gpt-priced" {
		t.Errorf("hosted: cost %v, unpriced %+v; want one unmetered llm call", usd, unpriced)
	}

	ctx, rec = providers.WithCallRecorder(context.Background())
	local := providers.NewOpenAICompatibleLLMProvider(serve(t, `{"choices":[{"message":{"content":"b"}}]}`)+"/v1", "m")
	if _, err := local.Generate(ctx, "p"); err != nil {
		t.Fatal(err)
	}
	if usd, unpriced := rec.Cost(ctx); usd != 0 || len(unpriced) != 0 {
		t.Errorf("local: cost %v, unpriced %+v; want free", usd, unpriced)
	}
}
