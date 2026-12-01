package compose

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
)

func frStatements(n int) []consolidate.Statement {
	var out []consolidate.Statement
	for i := 0; i < n; i++ {
		out = append(out, consolidate.Statement{ID: fmt.Sprintf("s%d", i), Text: fmt.Sprintf("Phrase %d.", i), Lang: "fr"})
	}
	return out
}

func TestTranslate_BatchesOf20AndSkipsTheOutputLanguage(t *testing.T) {
	sts := append(frStatements(45), consolidate.Statement{ID: "en1", Text: "Already English.", Lang: "en"})
	gen := &fakeGen{fn: func(p string, _ int) (string, error) {
		var rows []string
		for i := 1; i <= TranslateBatch; i++ {
			if strings.Contains(p, fmt.Sprintf("[%d] ", i)) {
				rows = append(rows, fmt.Sprintf(`{"n":%d,"text":"Sentence %d."}`, i, i))
			}
		}
		return "[" + strings.Join(rows, ",") + "]", nil
	}}
	got, rep, err := Translate(context.Background(), gen, "en", sts, Limits{})
	require.NoError(t, err)
	assert.Equal(t, 3, gen.calls(), "45 statements, batches of 20")
	assert.Equal(t, 45, rep.Translated)
	assert.Equal(t, 1, rep.Skipped)
	assert.Zero(t, rep.Failed)
	assert.Equal(t, "Sentence 1.", got["s0"])
	assert.NotContains(t, got, "en1")
}

func TestTranslate_FailedBatchIsReported(t *testing.T) {
	gen := &fakeGen{fn: func(p string, n int) (string, error) {
		if n == 1 {
			return "", errors.New("down")
		}
		return `[{"n":1,"text":"One."}]`, nil
	}}
	got, rep, err := Translate(context.Background(), gen, "en", frStatements(25), Limits{})
	require.NoError(t, err)
	assert.Equal(t, 1, rep.Translated)
	assert.Equal(t, 24, rep.Failed, "20 of the failed batch, 4 the reply left out")
	assert.Len(t, got, 1)
}

func TestTranslate_AllFailedIsAnError(t *testing.T) {
	gen := &fakeGen{fn: func(string, int) (string, error) { return "", errors.New("down") }}
	_, _, err := Translate(context.Background(), gen, "en", frStatements(3), Limits{})
	require.Error(t, err)
	_, _, err = Translate(context.Background(), nil, "en", frStatements(3), Limits{})
	assert.ErrorIs(t, err, ErrNoWriter)
}

func TestTranslate_CallCap(t *testing.T) {
	gen := &fakeGen{fn: func(string, int) (string, error) { return `[{"n":1,"text":"x"}]`, nil }}
	_, rep, err := Translate(context.Background(), gen, "en", frStatements(100), Limits{MaxCalls: 2})
	require.NoError(t, err)
	assert.Equal(t, 2, gen.calls())
	assert.Equal(t, 98, rep.Failed, "60 statements were not asked, 2 asked batches left 38 unanswered")
}
