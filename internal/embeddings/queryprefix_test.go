package embeddings_test

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
)

// providers.embedding.query_prefixes names the prefix of a model, known or
// not; an empty one sends the whole question with nothing before it.
func TestForModel_QueryPrefixFromConfig(t *testing.T) {
	r := embeddings.NewProviderResolver(&embeddings.Resolver{
		LookupEnv: env(nil),
		Config: config.EmbeddingProviderConfig{QueryPrefixes: []config.QueryPrefix{
			{Model: "house-model", Prefix: "ask: "},
			{Model: "qwen3-embedding:plain", Prefix: ""},
		}},
	})
	cases := []struct {
		model, want string
		whole       bool
	}{
		{"house-model", "ask: ", true},
		{"house-model:v2", "ask: ", true},
		{"qwen3-embedding:plain", "", true},
		{"qwen3-embedding:8b", "Instruct: Given a web search query, retrieve relevant passages that answer the query\nQuery:", true},
		{"hf.co/someone/qwen3-embedding:Q4", "Instruct: Given a web search query, retrieve relevant passages that answer the query\nQuery:", true},
		{"other-model", "", false},
	}
	for _, c := range cases {
		p, err := r.ForModel(context.Background(), registry.Model{
			ModelID: "m@1", Dimension: 3, ConfigJSON: `{"backend":"ollama","model":"` + c.model + `"}`,
		})
		if err != nil {
			t.Fatalf("%s: %v", c.model, err)
		}
		if got, whole := providers.QueryPrefix(p); got != c.want || whole != c.whole {
			t.Errorf("%s: prefix %q whole %v, want %q %v", c.model, got, whole, c.want, c.whole)
		}
	}
}
