package stack

import (
	"context"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/retrieval"
)

// oneModel is a registry holding m as the default, or no default when
// m is nil.
type oneModel struct{ m *registry.Model }

func (o oneModel) Default(context.Context) (*registry.Model, error) {
	if o.m == nil {
		return nil, registry.ErrNoDefaultModel
	}
	return o.m, nil
}

func (o oneModel) Populating(context.Context, time.Time) ([]registry.Model, error) {
	if o.m == nil {
		return nil, nil
	}
	return []registry.Model{*o.m}, nil
}

func embedModel(backend, endpoint string) *registry.Model {
	return &registry.Model{
		ModelID: "m1", Provider: backend, Dimension: 8, IsDefault: true,
		ConfigJSON: `{"backend":"` + backend + `","model":"e","endpoint":"` + endpoint + `"}`,
	}
}

// The suggest embedder report is the default embedding model's provider
// judged by the factory's hosted detection; no default model is none.
func TestSuggestEmbedderReport(t *testing.T) {
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("ALL_PROXY", "")
	f := providers.NewFactory(config.ProvidersConfig{}, nil)
	r := &embeddings.Resolver{LookupEnv: func(string) (string, bool) { return "", false }}
	cases := []struct {
		name       string
		m          *registry.Model
		ok, hosted bool
	}{
		{"no default model", nil, false, false},
		{"stub", embedModel("stub", ""), false, false},
		{"local ollama", embedModel("ollama", "http://127.0.0.1:11434"), true, false},
		{"remote ollama", embedModel("ollama", "https://embed.example.com"), true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sem := retrieval.SemanticSource{Models: oneModel{c.m}, Resolver: embeddings.NewProviderResolver(r)}
			ok, hosted := suggestEmbedder(f, sem)(context.Background())
			if ok != c.ok || hosted != c.hosted {
				t.Fatalf("ok, hosted = %v, %v; want %v, %v", ok, hosted, c.ok, c.hosted)
			}
		})
	}
}
