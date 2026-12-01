package consolidate

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestContextOf(t *testing.T) {
	text := "Intro line.\nThe viaduct is a cable-stayed bridge completed in 2004 near Millau. It cost 400 million euros."
	sents := sentences(text)
	rs := []rune(text)
	find := func(sub string) (int, int) {
		i := strings.Index(text, sub)
		start := len([]rune(text[:i]))
		return start, start + len([]rune(sub))
	}
	// A clause is read in its sentence, at the sentence's offsets.
	s, e := find("completed in 2004")
	ctx, cs, ce := contextOf(sents, s, e)
	assert.Equal(t, "The viaduct is a cable-stayed bridge completed in 2004 near Millau.", ctx)
	assert.Equal(t, ctx, string(rs[cs:ce]), "the offsets name the sentence")

	// A quote that is the whole sentence adds no context.
	s, e = find("It cost 400 million euros.")
	ctx, _, _ = contextOf(sents, s, e)
	assert.Empty(t, ctx)

	// A quote across two sentences, or outside any, has none.
	s, e = find("Millau. It cost")
	ctx, _, _ = contextOf(sents, s, e)
	assert.Empty(t, ctx)

	// A sentence longer than a passage is not offered as context.
	long := "Start " + strings.Repeat("word ", 120) + "figure 2004 end."
	ls := sentences(long)
	i := strings.Index(long, "figure 2004")
	ctx, _, _ = contextOf(ls, len([]rune(long[:i])), len([]rune(long[:i]))+11)
	assert.Empty(t, ctx)
}
