package providers_test

import (
	"context"
	"net/http"
	"testing"

	"hop.top/kit/go/storage/secret/memory"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/providers/providertest"
)

func clearProxy(t *testing.T) {
	t.Helper()
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "no_proxy", "all_proxy"} {
		t.Setenv(k, "")
	}
}

// A call to a server on a named host is unpriced (a remote server of the
// operator's) unless providers.local_hosts declares the host local: then
// it is local and free. Every role the factory builds, and the embedding
// provider, agree.
func TestCallCostDeclaredLocalHosts(t *testing.T) {
	clearProxy(t)
	providertest.UseCatalog(t)
	const (
		ollamaChat = `{"message":{"content":"x"},"done":true,"prompt_eval_count":50,"eval_count":5}`
		ollamaGen  = `{"response":"a cat","done":true,"prompt_eval_count":900,"eval_count":90}`
		compatible = `{"choices":[{"message":{"content":"d"}}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`
	)
	roles := map[string]struct {
		cfg  func(endpoint string) config.ProvidersConfig
		body string
		call func(ctx context.Context, f *providers.Factory) error
	}{
		"llm ollama": {
			func(e string) config.ProvidersConfig {
				return config.ProvidersConfig{LLM: config.ProviderBackendConfig{Backend: "ollama", Model: "m", Endpoint: e}}
			}, ollamaChat,
			func(ctx context.Context, f *providers.Factory) error {
				_, err := f.LLM().Generate(ctx, "p")
				return err
			},
		},
		"llm openai-compatible": {
			func(e string) config.ProvidersConfig {
				return config.ProvidersConfig{LLM: config.ProviderBackendConfig{Backend: "openai-compatible", Model: "m", Endpoint: e + "/v1"}}
			}, compatible,
			func(ctx context.Context, f *providers.Factory) error {
				_, err := f.LLM().Generate(ctx, "p")
				return err
			},
		},
		"vision ollama": {
			func(e string) config.ProvidersConfig {
				return config.ProvidersConfig{Vision: config.ProviderBackendConfig{Backend: "ollama", Model: "llava", Endpoint: e}}
			}, ollamaGen,
			func(ctx context.Context, f *providers.Factory) error {
				_, err := f.Vision().Analyze(ctx, []byte("img"), "image/png")
				return err
			},
		},
		"summarization ollama": {
			func(e string) config.ProvidersConfig {
				return config.ProvidersConfig{Summarization: config.ProviderBackendConfig{Backend: "ollama", Model: "m", Endpoint: e}}
			}, ollamaChat,
			func(ctx context.Context, f *providers.Factory) error {
				_, err := f.Summarization().Summarize(ctx, providers.SummarizeRequest{Text: "t"})
				return err
			},
		},
	}
	for name, r := range roles {
		for _, tc := range []struct {
			endpoint string
			hosts    []string
			local    bool
		}{
			{"http://ollama:11434", nil, false},
			{"http://ollama:11434", []string{"OLLAMA."}, true},
			{"http://gpu.lan:11434", []string{".lan"}, true},
			{"http://lan:11434", []string{".lan"}, false},
		} {
			t.Run(name+" "+tc.endpoint, func(t *testing.T) {
				cfg := r.cfg(tc.endpoint)
				cfg.LocalHosts = tc.hosts
				f := providers.NewFactory(cfg, memory.New()).WithHTTPClient(client(t, r.body))
				ctx, rec := providers.WithCallRecorder(context.Background())
				if err := r.call(ctx, f); err != nil {
					t.Fatal(err)
				}
				usage := rec.Usage()
				if len(usage) != 1 || usage[0].Local != tc.local {
					t.Fatalf("local_hosts %v: usage %+v, want one call, local %v", tc.hosts, usage, tc.local)
				}
				if _, unpriced := rec.Cost(ctx); (len(unpriced) == 0) != tc.local {
					t.Errorf("local_hosts %v: unpriced %+v, want priced %v", tc.hosts, unpriced, tc.local)
				}
			})
		}
	}
}

func TestEmbeddingCallCostDeclaredLocalHosts(t *testing.T) {
	clearProxy(t)
	providertest.UseCatalog(t)
	srv := ollamaEmbedServer(t)
	for _, tc := range []struct {
		hosts []string
		local bool
	}{{nil, false}, {[]string{"ollama"}, true}} {
		p := providers.NewOllamaEmbeddingProvider("http://ollama:11434", "nomic",
			providers.WithOllamaEmbeddingHTTPClient(&http.Client{Transport: redirect{to: srv.URL}}),
			providers.WithOllamaEmbeddingLocalHosts(tc.hosts))
		ctx, rec := providers.WithCallRecorder(context.Background())
		if _, err := p.Embed(ctx, "text"); err != nil {
			t.Fatal(err)
		}
		if u := rec.Usage(); len(u) != 1 || u[0].Local != tc.local {
			t.Errorf("local_hosts %v: usage %+v, want local %v", tc.hosts, u, tc.local)
		}
	}
}

// A declared host a proxy would carry the call to is not local: the call
// is unpriced, as a private address through a proxy is.
func TestCallCostDeclaredLocalHostBehindProxy(t *testing.T) {
	clearProxy(t)
	t.Setenv("HTTP_PROXY", "http://proxy.example.net:3128")
	t.Setenv("http_proxy", "http://proxy.example.net:3128")
	providertest.UseCatalog(t)
	cfg := config.ProvidersConfig{LLM: config.ProviderBackendConfig{Backend: "ollama", Model: "m", Endpoint: "http://ollama:11434"}, LocalHosts: []string{"ollama"}}
	f := providers.NewFactory(cfg, memory.New()).WithHTTPClient(client(t, `{"message":{"content":"x"},"done":true,"prompt_eval_count":5,"eval_count":5}`))
	ctx, rec := providers.WithCallRecorder(context.Background())
	if _, err := f.LLM().Generate(ctx, "p"); err != nil {
		t.Fatal(err)
	}
	if u := rec.Usage(); len(u) != 1 || u[0].Local {
		t.Errorf("usage %+v, want one call, not local", u)
	}
}
