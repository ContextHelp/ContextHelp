package consolidate_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
)

func TestRender_QuotesAndFixedWordsInTheOutputLanguage(t *testing.T) {
	w, a := eiffelWorld(t)
	linked, _ := consolidate.LinkQuery(w.ctx, w.drv.Entities(), "tour eiffel", 5)
	for lang, heading := range map[string]string{"en": "## Conflicts", "fr": "## Contradictions"} {
		set, err := consolidate.Build(w.ctx, w.deps(), consolidate.Input{Query: "tour eiffel", Language: lang, Linked: linked, Seed: []consolidate.SeedObject{{Object: a, Score: 1}}})
		require.NoError(t, err)
		out := consolidate.Render(set)
		assert.Contains(t, out, heading, lang)
		for _, q := range []string{enDone, frDone, frTall, enTall} {
			assert.Contains(t, out, q, "%s: every quote appears verbatim in its own language", lang)
		}
		assert.Contains(t, out, "[ref:oa]")
		assert.Contains(t, out, "[ref:ob]")
		assert.True(t, strings.HasPrefix(out, "tour eiffel\n"))
	}
}

func TestMerge_JoinsPagesAndKeepsTheLastCursor(t *testing.T) {
	a := &consolidate.KnowledgeSet{Query: "q", Statements: []consolidate.Statement{{ID: "s1"}}, Next: "p1",
		Coverage: consolidate.Coverage{Returned: 1, Truncated: true, TruncatedBy: []string{consolidate.TruncPerObject}}}
	b := &consolidate.KnowledgeSet{Query: "q", Statements: []consolidate.Statement{{ID: "s2"}}, Coverage: consolidate.Coverage{Returned: 1}}
	m := consolidate.Merge([]*consolidate.KnowledgeSet{a, b})
	require.Len(t, m.Statements, 2)
	assert.Equal(t, 2, m.Coverage.Returned)
	assert.Empty(t, m.Next)
	assert.False(t, m.Coverage.Truncated, "every page was read: the page bounds cut nothing")
	cut := consolidate.Merge([]*consolidate.KnowledgeSet{a})
	assert.Equal(t, "p1", cut.Next)
	assert.True(t, cut.Coverage.Truncated)
	assert.Nil(t, consolidate.Merge(nil))
}
