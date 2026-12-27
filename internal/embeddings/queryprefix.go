package embeddings

import (
	"regexp"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// queryPrefixes are what known model families ask for in front of a
// question, from their model cards. A model listed here is embedded the
// whole question; documents take no prefix, so stored vectors stay as they
// are.
//
// A model that also wants a prefix on documents (nomic-embed-text:
// "search_query: " and "search_document: ") is left out: one half of the
// pair without the other is not what it was trained on.
var queryPrefixes = []struct {
	// family matches the model's name without registry path and tag.
	family *regexp.Regexp
	prefix string
}{
	{
		// Also as published by size and as GGUF files.
		regexp.MustCompile(`(?i)^qwen3-embedding(-(0\.6b|4b|8b))?(-gguf)?$`),
		"Instruct: Given a web search query, retrieve relevant passages that answer the query\nQuery:",
	},
}

// untagged is a model name without its tag: what follows a ':' after the
// last '/'. A ':' before it is the port of a registry host.
func untagged(model string) string {
	if colon := strings.LastIndex(model, ":"); colon > strings.LastIndex(model, "/") {
		return model[:colon]
	}
	return model
}

// queryPrefix is the prefix of model's questions, the configured one, else
// the built-in one; ok is false for a model with neither. A configured
// entry matches in any case the name as written, without its tag, or
// without its registry path (hf.co/org/name:tag), the fullest first.
func queryPrefix(model string, configured []config.QueryPrefix) (prefix string, ok bool) {
	base := model[strings.LastIndex(model, "/")+1:]
	for _, want := range []string{model, untagged(model), base, untagged(base)} {
		for _, c := range configured {
			if strings.EqualFold(c.Model, want) {
				return c.Prefix, true
			}
		}
	}
	for _, known := range queryPrefixes {
		if known.family.MatchString(untagged(base)) {
			return known.prefix, true
		}
	}
	return "", false
}
