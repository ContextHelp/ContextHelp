package steps

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// contentOf is the text after the prompt's "Content:\n" marker.
func contentOf(t *testing.T, prompt string) string {
	t.Helper()
	_, after, ok := strings.Cut(prompt, "Content:\n")
	require.True(t, ok, "prompt has a content section: %q", prompt)
	return after
}

// A multi-byte rune straddling the cut is dropped whole, never split.
func TestLLMInputCutsOnRuneBoundary(t *testing.T) {
	for name, c := range map[string]struct {
		limit int
		run   func(llm *promptLLM, raw string)
	}{
		"tagger": {TaggerLLMInputBytes, func(llm *promptLLM, raw string) {
			_, err := NewTaggerWithLLM(llm).Run(context.Background(), &storage.KnowledgeObject{RawContent: raw})
			require.NoError(t, err)
		}},
		"entity extractor": {EntityLLMInputBytes, func(llm *promptLLM, raw string) {
			_, err := NewEntityExtractorWithLLM(llm).Run(context.Background(), &storage.KnowledgeObject{RawContent: raw})
			require.NoError(t, err)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			// "é" is two bytes: the limit falls inside the last one.
			raw := strings.Repeat("a", c.limit-1) + strings.Repeat("é", 10)
			llm := &promptLLM{}
			c.run(llm, raw)
			require.Len(t, llm.prompts, 1)
			got := contentOf(t, llm.prompts[0])
			assert.True(t, utf8.ValidString(got), "content sent is valid UTF-8")
			assert.Equal(t, strings.Repeat("a", c.limit-1), got, "cut back to the rune start")
			assert.LessOrEqual(t, len(got), c.limit)
		})
	}
}

func TestCutUTF8(t *testing.T) {
	assert.Equal(t, "abc", cutUTF8("abc", 10))
	assert.Equal(t, "ab", cutUTF8("abc", 2))
	assert.Equal(t, "a", cutUTF8("a日", 2), "3-byte rune cut inside")
	assert.Equal(t, "a日", cutUTF8("a日b", 4))
	assert.Equal(t, "", cutUTF8("日", 1))
}
