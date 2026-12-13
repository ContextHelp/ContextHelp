package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A secret straddling the content cut is redacted whole, never cut into
// a fragment the redactor no longer recognizes; the text stays capped.
func TestDraftText_RedactsBeforeCutting(t *testing.T) {
	const ghPAT = "ghp_abcdefghijklmnopqrstuvwxyz0123456789" // gitleaks:allow
	got := draftText(SuggestRequest{Content: strings.Repeat("a", suggestContentBytes-10) + " " + ghPAT})
	assert.NotContains(t, got, "ghp_")
	assert.LessOrEqual(t, len(got), suggestContentBytes)
}
