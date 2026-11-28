package storageutil

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTakeStagedItems(t *testing.T) {
	staged := []map[string]any{{"content": "a"}, {"content": "b"}}

	md := map[string]any{MetadataItemsToEnqueueKey: staged, "deps_enqueued": 2}
	items, rest, err := TakeStagedItems(md)
	require.NoError(t, err)
	require.Equal(t, staged, items)
	require.Equal(t, map[string]any{"deps_enqueued": 2}, rest)
	require.NotContains(t, md, MetadataItemsToEnqueueKey)

	// Only the list: nothing left to store.
	items, rest, err = TakeStagedItems(map[string]any{MetadataItemsToEnqueueKey: staged})
	require.NoError(t, err)
	require.Len(t, items, 2)
	require.Nil(t, rest)

	// As JSON decodes it (a draft that came back from a pod).
	items, rest, err = TakeStagedItems(map[string]any{
		MetadataItemsToEnqueueKey: []any{map[string]any{"content": "a"}},
	})
	require.NoError(t, err)
	require.Equal(t, []map[string]any{{"content": "a"}}, items)
	require.Nil(t, rest)

	// Any other shape fails, and the key is still removed.
	for _, bad := range []any{1, "x", []any{"x"}, []string{"x"}} {
		md = map[string]any{MetadataItemsToEnqueueKey: bad, "k": "v"}
		items, rest, err = TakeStagedItems(md)
		require.Error(t, err)
		require.Empty(t, items)
		require.Equal(t, map[string]any{"k": "v"}, rest)
	}

	items, rest, err = TakeStagedItems(nil)
	require.NoError(t, err)
	require.Nil(t, items)
	require.Nil(t, rest)
}
