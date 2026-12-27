package embeddings

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// An entry names a model with or without its tag, in any case, whatever
// registry path the model's name carries; the port of a registry host is
// no tag.
func TestQueryPrefixConfiguredNames(t *testing.T) {
	cases := []struct {
		entry, model string
		want         bool
	}{
		{"dengcao/my-model", "dengcao/my-model:Q8", true},
		{"dengcao/my-model", "dengcao/my-model", true},
		{"hf.co/org/name", "hf.co/org/name:Q4", true},
		{"my-model", "dengcao/my-model:Q8", true},
		{"Dengcao/My-Model", "dengcao/my-model:q8", true},
		{"dengcao/my-model:Q8", "dengcao/my-model:q8", true},
		{"localhost:5000/org/name", "localhost:5000/org/name:v2", true},
		{"localhost:5000/name", "localhost:5000/name", true},
		{"localhost", "localhost:5000/name", false},
		{"dengcao/my-model:Q4", "dengcao/my-model:Q8", false},
		{"other/my-model", "dengcao/my-model:Q8", false},
	}
	for _, c := range cases {
		_, ok := queryPrefix(c.model, []config.QueryPrefix{{Model: c.entry, Prefix: "p: "}})
		if ok != c.want {
			t.Errorf("entry %q, model %q: matched %v, want %v", c.entry, c.model, ok, c.want)
		}
	}
}

// The entry written with the fuller name wins over a shorter one.
func TestQueryPrefixFullestNameWins(t *testing.T) {
	entries := []config.QueryPrefix{{Model: "name", Prefix: "short: "}, {Model: "org/name", Prefix: "org: "}, {Model: "org/name:q4", Prefix: "tag: "}}
	for model, want := range map[string]string{"org/name:q4": "tag: ", "org/name:q8": "org: ", "else/name:q4": "short: "} {
		if got, _ := queryPrefix(model, entries); got != want {
			t.Errorf("%s: prefix %q, want %q", model, got, want)
		}
	}
}

// Qwen3-Embedding is the same family under its registry and GGUF names.
func TestQueryPrefixBuiltInNames(t *testing.T) {
	for _, model := range []string{
		"qwen3-embedding", "qwen3-embedding:8b", "Qwen/Qwen3-Embedding-8B",
		"dengcao/Qwen3-Embedding-0.6B:Q8_0", "hf.co/Qwen/Qwen3-Embedding-4B-GGUF:Q4_K_M",
		"hf.co/Qwen/Qwen3-Embedding-0.6B-GGUF",
	} {
		if _, ok := queryPrefix(model, nil); !ok {
			t.Errorf("%s: no built-in prefix", model)
		}
	}
	for _, model := range []string{
		"qwen3", "qwen3-reranker", "qwen3-embedding-vl", "Qwen/Qwen3-VL-Embedding-8B",
		"snowflake-arctic-embed2", "nomic-embed-text",
	} {
		if _, ok := queryPrefix(model, nil); ok {
			t.Errorf("%s: takes a built-in prefix", model)
		}
	}
}
