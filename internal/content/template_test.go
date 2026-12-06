package content

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseTemplate_Slots(t *testing.T) {
	tpl, err := ParseTemplate("Hi {{first_name}},\nI saw {{company?}} and {{angle: one line on why they matter}}.\n{{?mutual.friend}}\nBye {{first_name}}\n")
	require.NoError(t, err)
	require.Len(t, tpl.Slots, 4)
	assert.Equal(t, Slot{Name: "first_name", Required: true}, tpl.Slots[0])
	assert.Equal(t, Slot{Name: "company", Required: false}, tpl.Slots[1])
	assert.Equal(t, Slot{Name: "angle", Required: true, Hint: "one line on why they matter"}, tpl.Slots[2])
	assert.Equal(t, Slot{Name: "mutual.friend", Required: false}, tpl.Slots[3], "prefix ? is optional too")
}

func TestParseTemplate_Escapes(t *testing.T) {
	tpl, err := ParseTemplate(`Write \{{this}} literally, fill {{real}}`)
	require.NoError(t, err)
	require.Len(t, tpl.Slots, 1)
	assert.Equal(t, "real", tpl.Slots[0].Name)
	out := tpl.Render(map[string]string{"real": "X"})
	assert.Equal(t, "Write {{this}} literally, fill X", out)
}

func TestParseTemplate_Errors(t *testing.T) {
	for name, text := range map[string]string{
		"uppercase":    "{{Name}}",
		"digit first":  "{{1st}}",
		"space":        "{{first name}}",
		"empty":        "{{}}",
		"unterminated": "hello {{name",
		"across lines": "hello {{na\nme}}",
		"no slots":     "plain text with no slots",
		"empty text":   "  \n",
		"bad question": "{{na?me}}",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseTemplate(text)
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrInvalid)
		})
	}
}

func TestParseTemplate_FrontMatter(t *testing.T) {
	tpl, err := ParseTemplate("---\nformat: email\ndescription: cold intro\n---\nSubject: hi {{name}}\n")
	require.NoError(t, err)
	assert.Equal(t, FormatEmail, tpl.Format)
	assert.Equal(t, "cold intro", tpl.Description)
	assert.Equal(t, "Subject: hi X\n", tpl.Render(map[string]string{"name": "X"}))

	// A slide deck's own --- separators are body, not front matter.
	tpl, err = ParseTemplate("---\n# Title {{t}}\n---\nSlide\n")
	require.NoError(t, err)
	assert.Equal(t, "", tpl.Format)
	assert.Contains(t, tpl.Render(map[string]string{"t": "Q"}), "# Title Q")

	_, err = ParseTemplate("---\nformat: pdf\n---\n{{x}}")
	require.Error(t, err)
	_, err = ParseTemplate("---\ncolour: red\n---\n{{x}}")
	require.Error(t, err)
}

func TestRender_UnfilledAndLines(t *testing.T) {
	tpl, err := ParseTemplate("Hi {{name}},\nAbout {{company?}}.\n{{?mutual}}\nEnd\n")
	require.NoError(t, err)
	got := tpl.Render(map[string]string{"name": "Ada"})
	assert.Equal(t, "Hi Ada,\nAbout [[UNFILLED: company]].\nEnd\n", got,
		"an optional unfilled slot stays marked; the {{?...}} line goes with it")
	got = tpl.Render(map[string]string{"name": "Ada", "company": "Acme", "mutual": "Bo"})
	assert.Equal(t, "Hi Ada,\nAbout Acme.\nBo\nEnd\n", got)
	got = tpl.Render(nil)
	assert.Equal(t, "Hi [[UNFILLED: name]],\nAbout [[UNFILLED: company]].\nEnd\n", got)
}

func TestNormalizeQuote(t *testing.T) {
	assert.True(t, quoteMatches("Jane Doe is the CTO of  Acme\nCorp, based in Paris.", "  the cto of acme corp, "))
	assert.False(t, quoteMatches("Jane Doe is the CTO of Acme Corp", "CEO of Acme"))
	assert.False(t, quoteMatches("anything at all", "e"), "a quote too short to support anything")
	assert.False(t, quoteMatches("anything", "   "))
	assert.False(t, quoteMatches("Acme raised 5 million", "acme raised five million"), "no fuzzy or number matching")
}
