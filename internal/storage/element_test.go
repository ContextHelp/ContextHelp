package storage

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The element refs ride on the job as one JSON text column, "" for none,
// in the order the capture sent them.
func TestElementRefs_ValueScan(t *testing.T) {
	v, err := ElementRefs(nil).Value()
	require.NoError(t, err)
	assert.Equal(t, "", v)

	refs := ElementRefs{{Selector: "#b", Heading: "Second"}, {Selector: "#a"}}
	v, err = refs.Value()
	require.NoError(t, err)
	assert.Equal(t, `[{"selector":"#b","heading":"Second"},{"selector":"#a"}]`, v)
	var back ElementRefs
	require.NoError(t, back.Scan(v))
	assert.Equal(t, refs, back)
	require.NoError(t, back.Scan([]byte(v.(string))))
	assert.Equal(t, refs, back)

	for _, src := range []any{nil, ""} {
		back = refs
		require.NoError(t, back.Scan(src))
		assert.Nil(t, back)
	}
	assert.Error(t, back.Scan("[not json"))
	assert.Error(t, back.Scan(7))
}

func TestElementRefs_SetOnElementsOf(t *testing.T) {
	var m map[string]any
	_, ok := ElementsOf(m)
	assert.False(t, ok)

	refs := ElementRefs{{Selector: "#b", Heading: "Second"}, {Selector: "#a"}}
	require.True(t, refs.SetOn(&m))
	assert.Equal(t, []any{
		map[string]any{"selector": "#b", "heading": "Second"},
		map[string]any{"selector": "#a"},
	}, m[MetadataElements])
	got, ok := ElementsOf(m)
	require.True(t, ok)
	assert.Equal(t, refs, got)
	assert.False(t, refs.SetOn(&m), "the same refs change nothing")

	// Replaced whole, in the new order.
	next := ElementRefs{{Selector: "#a"}, {Selector: "#c"}}
	require.True(t, next.SetOn(&m))
	got, _ = ElementsOf(m)
	assert.Equal(t, next, got)

	// Read back from JSON-decoded metadata (what a store returns).
	_, ok = ElementsOf(map[string]any{MetadataElements: "nope"})
	assert.False(t, ok)
	_, ok = ElementsOf(map[string]any{MetadataElements: []any{}})
	assert.False(t, ok)
}
