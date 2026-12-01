package embeddings_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/providers/providertest"
)

// toServer sends every request to srv, whatever host it names.
type toServer struct{ srv *httptest.Server }

func (s toServer) RoundTrip(req *http.Request) (*http.Response, error) {
	cp := req.Clone(req.Context())
	u := *cp.URL
	u.Scheme, u.Host = "http", s.srv.Listener.Addr().String()
	cp.URL, cp.Host = &u, u.Host
	return http.DefaultTransport.RoundTrip(cp)
}

// The resolver's LocalHosts (providers.local_hosts) reach the provider it
// builds: an embedding on a declared named host is recorded local.
func TestResolvedProviderHonoursLocalHosts(t *testing.T) {
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy"} {
		t.Setenv(k, "")
	}
	providertest.UseCatalog(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/show" {
			_ = json.NewEncoder(w).Encode(map[string]any{"model_info": map[string]any{"general.architecture": "bert", "bert.context_length": 512}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": [][]float64{{0.1, 0.2}}, "prompt_eval_count": 3})
	}))
	t.Cleanup(srv.Close)
	for _, tc := range []struct {
		hosts []string
		local bool
	}{{nil, false}, {[]string{"ollama"}, true}} {
		r := &embeddings.Resolver{
			Config:     config.EmbeddingProviderConfig{Backend: "ollama", Model: "nomic", Endpoint: "http://ollama:11434"},
			LookupEnv:  env(nil),
			HTTPClient: &http.Client{Transport: toServer{srv}},
			LocalHosts: tc.hosts,
		}
		p, err := resolve(t, r, embeddings.Request{}).Provider()
		if err != nil {
			t.Fatal(err)
		}
		ctx, rec := providers.WithCallRecorder(context.Background())
		if _, err := p.Embed(ctx, "text"); err != nil {
			t.Fatal(err)
		}
		if u := rec.Usage(); len(u) != 1 || u[0].Local != tc.local {
			t.Errorf("local_hosts %v: usage %+v, want local %v", tc.hosts, u, tc.local)
		}
	}
}
