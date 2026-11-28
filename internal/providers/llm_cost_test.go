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
