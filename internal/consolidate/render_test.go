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
