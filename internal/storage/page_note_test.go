package storage

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mapNotes is a PageNoteStore over a map, for the key-less checks.
type mapNotes struct {
	PageNoteStore
	rows map[string]PageNote
}

func (m mapNotes) Get(_ context.Context, key string) (*PageNote, error) {
	if n, ok := m.rows[key]; ok {
		return &n, nil
	}
	return nil, ErrNotFound
}

func highlightOn(page, id string, encrypted bool) KnowledgeObject {
	o := KnowledgeObject{ID: id, Source: page, SourceKey: page + SelectionKeyMark + id, Encrypted: encrypted}
	QuoteAnchor{Exact: "quote " + id}.SetOn(&o.Metadata)
	return o
}

// The pages a highlight is matched to: its source, its source key and
// the page before the selection mark, each once; a value past the page
// URL limit is none.
func TestPagesOf(t *testing.T) {
	o := highlightOn("https://example.com/a", "s1", false)
	assert.Equal(t, []string{"https://example.com/a", "https://example.com/a#sel:s1"}, PagesOf(&o))

	o.Source = "https://example.com/tab?utm=x"
	assert.Equal(t, []string{"https://example.com/tab?utm=x", "https://example.com/a#sel:s1", "https://example.com/a"}, PagesOf(&o))

	long := KnowledgeObject{Source: "https://example.com/" + strings.Repeat("x", MaxPageURLBytes)}
	assert.Empty(t, PagesOf(&long))
}

// Every encrypted capture names its pages, with an anchor or not (an
// encrypted selection keeps none); a plain highlight names none.
func TestEncryptedCapturePages(t *testing.T) {
	enc := highlightOn("https://example.com/enc", "e1", true)
	enc2 := highlightOn("https://example.com/enc", "e2", true)
	plain := highlightOn("https://example.com/plain", "p1", false)
	bare := KnowledgeObject{ID: "b1", Source: "https://example.com/bare", Encrypted: true}
	sel := KnowledgeObject{ID: "s1", SourceKey: "https://example.com/sel" + SelectionKeyMark + "s1", Encrypted: true}

	got := EncryptedCapturePages([]KnowledgeObject{enc, enc2, plain, bare, sel})
	assert.Equal(t, []string{
		"https://example.com/enc", "https://example.com/enc#sel:e1", "https://example.com/enc#sel:e2",
		"https://example.com/bare",
		"https://example.com/sel#sel:s1", "https://example.com/sel",
	}, got)
}

// A key-less writer refuses an encrypted capture whose page holds a
// plain note with text, naming neither the page nor the note; a cleared
// plain row, a sealed row or no row is no refusal.
func TestRefusePlainPageNotes(t *testing.T) {
	const page = "https://example.com/held"
	notes := mapNotes{rows: map[string]PageNote{
		page:                       {Key: page, Note: "PLAIN-NOTE-CANARY", Version: 2},
		"https://example.com/void": {Key: "https://example.com/void", Version: 3},
	}}
	ctx := context.Background()

	err := RefusePlainPageNotes(ctx, notes, []KnowledgeObject{highlightOn(page, "h1", true)})
	require.ErrorIs(t, err, ErrPlainPageNote)
	assert.NotContains(t, err.Error(), "example.com")
	assert.NotContains(t, err.Error(), "CANARY")

	bare := KnowledgeObject{ID: "b2", Source: page, Encrypted: true}
	require.ErrorIs(t, RefusePlainPageNotes(ctx, notes, []KnowledgeObject{bare}), ErrPlainPageNote,
		"an encrypted capture with no anchor is refused too")

	for name, objs := range map[string][]KnowledgeObject{
		"plain highlight":    {highlightOn(page, "h2", false)},
		"cleared plain note": {highlightOn("https://example.com/void", "h3", true)},
		"no note":            {highlightOn("https://example.com/none", "h4", true)},
	} {
		assert.NoError(t, RefusePlainPageNotes(ctx, notes, objs), name)
	}
}
