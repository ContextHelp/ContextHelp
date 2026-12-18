package config

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Profile tags follow the typed-tag rule: one tag per value, a leading
// "#" dropped, a plain tag's joiner stored as a space, repeats dropped
// by the tag comparison (first spelling kept), refused characters and
// too many tags refused whole.
func TestProfileTags(t *testing.T) {
	got, err := ProfileTags([]string{"#papers", "Machine-Learning", "machine_learning", "papers", "lang:go-lang"})
	require.NoError(t, err)
	assert.Equal(t, []string{"papers", "Machine Learning", "lang:go-lang"}, got)

	got, err = ProfileTags(nil)
	require.NoError(t, err)
	assert.Empty(t, got)

	for name, vals := range map[string][]string{
		"blank":            {" "},
		"two tags":         {"a b"},
		"comma":            {"a,b"},
		"control":          {"a\x07b"},
		"bidi control":     {"a\u202eb"},
		"zero-width":       {"a\u200bb"},
		"over the tag cap": {strings.Repeat("x", 257)},
		"too many":         make101(),
	} {
		_, err := ProfileTags(vals)
		assert.Error(t, err, name)
	}
}

func make101() []string {
	out := make([]string, 101)
	for i := range out {
		out[i] = "t" + strings.Repeat("x", i)
	}
	return out
}

// A description is trimmed; one holding a control character (a line
// break included) or invalid UTF-8 is refused.
func TestProfileDescription(t *testing.T) {
	got, err := ProfileDescription("  Research notes  ")
	require.NoError(t, err)
	assert.Equal(t, "Research notes", got)

	for _, d := range []string{"a\nb", "a\rb", "a\x00b", "a\x1bb", "a\u0085b", "a\u202eb", "\xff"} {
		_, err := ProfileDescription(d)
		assert.Error(t, err, "%q", d)
	}
}
