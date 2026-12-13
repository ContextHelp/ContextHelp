package storage

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestQuoteAnchor_Validate(t *testing.T) {
	ok := QuoteAnchor{Exact: "retry budget", Prefix: "the ", Suffix: " resets"}
	require.NoError(t, ok.Validate())
	require.NoError(t, QuoteAnchor{Exact: "start of page"}.Validate(), "prefix and suffix may be empty")
	require.NoError(t, QuoteAnchor{Exact: strings.Repeat("a", MaxAnchorExactBytes), Prefix: strings.Repeat("p", 64)}.Validate())
	// The context cap counts characters, not bytes: 64 two-byte runes fit.
	require.NoError(t, QuoteAnchor{Exact: "a", Prefix: strings.Repeat("é", 64), Suffix: strings.Repeat("語", 64)}.Validate())

	for name, a := range map[string]QuoteAnchor{
		"empty exact":      {Prefix: "x"},
		"long exact":       {Exact: strings.Repeat("a", MaxAnchorExactBytes+1)},
		"long prefix":      {Exact: "a", Prefix: strings.Repeat("p", 65)},
		"long suffix":      {Exact: "a", Suffix: strings.Repeat("s", 65)},
		"long rune suffix": {Exact: "a", Suffix: strings.Repeat("é", 65)},
		"nul":              {Exact: "a\x00b"},
		"invalid utf8":     {Exact: "a", Suffix: "\xff"},
		"whitespace only":  {Exact: " \n\t"},
	} {
		t.Run(name, func(t *testing.T) {
			err := a.Validate()
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrInvalidAnchor), "%v", err)
		})
	}
}

// The anchor rides on the job as one JSON text column, "" for none.
func TestQuoteAnchor_ValueScan(t *testing.T) {
	v, err := QuoteAnchor{}.Value()
	require.NoError(t, err)
	assert.Equal(t, "", v)

	a := QuoteAnchor{Exact: "x", Prefix: "p", Suffix: "s"}
	v, err = a.Value()
	require.NoError(t, err)
	var back QuoteAnchor
	require.NoError(t, back.Scan(v))
	assert.Equal(t, a, back)
	require.NoError(t, back.Scan([]byte(v.(string))))
	assert.Equal(t, a, back)

	for _, src := range []any{nil, ""} {
		back = a
		require.NoError(t, back.Scan(src))
		assert.True(t, back.IsZero())
	}
	assert.Error(t, back.Scan("{not json"))
	assert.Error(t, back.Scan(7))
}

// On the object the anchor is metadata["anchor"]; AnchorOf reads it back
// from a stored map (decoded JSON) or from one written in process.
func TestAnchorMetadata(t *testing.T) {
	a := QuoteAnchor{Exact: "x", Prefix: "p", Suffix: "s"}
	m := map[string]any{}
	a.SetOn(&m)
	got, ok := AnchorOf(m)
	require.True(t, ok)
	assert.Equal(t, a, got)

	decoded := map[string]any{MetadataAnchor: map[string]any{"exact": "x", "prefix": "p", "suffix": "s"}}
	got, ok = AnchorOf(decoded)
	require.True(t, ok)
	assert.Equal(t, a, got)

	for _, m := range []map[string]any{nil, {}, {MetadataAnchor: "x"}, {MetadataAnchor: map[string]any{"prefix": "p"}}} {
		_, ok := AnchorOf(m)
		assert.False(t, ok, "%v", m)
	}

	var nilMap map[string]any
	a.SetOn(&nilMap)
	_, ok = AnchorOf(nilMap)
	assert.True(t, ok, "SetOn makes the map")
}
