package storageutil

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTakeStagedItems(t *testing.T) {
	staged := []map[string]any{{"content": "a"}, {"content": "b"}}

	md := map[string]any{MetadataItemsToEnqueueKey: staged, "deps_enqueued": 2}
	items, rest := TakeStagedItems(md)
	require.Equal(t, staged, items)
	require.Equal(t, map[string]any{"deps_enqueued": 2}, rest)
	require.NotContains(t, md, MetadataItemsToEnqueueKey)

	// Only the list: nothing left to store.
	items, rest = TakeStagedItems(map[string]any{MetadataItemsToEnqueueKey: staged})
	require.Len(t, items, 2)
	require.Nil(t, rest)

	// A value that is not a list of items is removed, not returned.
	md = map[string]any{MetadataItemsToEnqueueKey: 1, "k": "v"}
	items, rest = TakeStagedItems(md)
	require.Empty(t, items)
	require.Equal(t, map[string]any{"k": "v"}, rest)

	items, rest = TakeStagedItems(nil)
	require.Nil(t, items)
	require.Nil(t, rest)
}
