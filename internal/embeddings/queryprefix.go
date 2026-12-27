package embeddings

import (
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// queryPrefixes are what known models ask for in front of a question, from
// their model cards. A model listed here is embedded the whole question;
// documents take no prefix, so stored vectors stay as they are.
//
// A model that also wants a prefix on documents (nomic-embed-text:
// "search_query: " and "search_document: ") is left out: one half of the
// pair without the other is not what it was trained on.
var queryPrefixes = map[string]string{
	"qwen3-embedding": "Instruct: Given a web search query, " +
		"retrieve relevant passages that answer the query\nQuery:",
}

// queryPrefix is the prefix of model's questions, the configured one, else
// the built-in one; ok is false for a model with neither. A model is matched
// by its name as written, else without registry path and tag
// (hf.co/org/name:tag).
func queryPrefix(model string, configured []config.QueryPrefix) (prefix string, ok bool) {
	name := model[strings.LastIndex(model, "/")+1:]
	name, _, _ = strings.Cut(name, ":")
	for _, want := range []string{model, name} {
		for _, c := range configured {
			if c.Model == want {
				return c.Prefix, true
			}
		}
	}
	prefix, ok = queryPrefixes[name]
	return prefix, ok
}
