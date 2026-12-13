package service

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

// A secret straddling the embed cap is redacted whole, never cut into a
// fragment the redactor no longer recognizes; the text stays capped.
func TestRelatedText_RedactsBeforeCapping(t *testing.T) {
	const ghPAT = "ghp_abcdefghijklmnopqrstuvwxyz0123456789" // gitleaks:allow
	got := relatedText("", strings.Repeat("a", relatedEmbedRunes-10)+" "+ghPAT)
	assert.NotContains(t, got, "ghp_")
	assert.LessOrEqual(t, utf8.RuneCountInString(got), relatedEmbedRunes)
}
