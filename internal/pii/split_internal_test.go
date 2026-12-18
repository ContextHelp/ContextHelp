package pii

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSplitAlternatives(t *testing.T) {
	assert.Equal(t, []string{`a`, `b(c|d)`, `[|]e`, `\|f`}, splitAlternatives(`a|b(c|d)|[|]e|\|f`))
	assert.Equal(t, []string{`[]|]x`, `y`}, splitAlternatives(`[]|]x|y`))
	assert.Equal(t, []string{`(?:\+?1)?\d{3}`}, splitAlternatives(`(?:\+?1)?\d{3}`))
}
