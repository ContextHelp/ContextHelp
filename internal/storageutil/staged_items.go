package storageutil

// MetadataItemsToEnqueueKey is the draft metadata key under which the
// steps of a container pipeline stage the item jobs the worker enqueues
// once the container is stored. It is a work list for the worker, not part
// of the stored object: TakeStagedItems removes it before any write.
const MetadataItemsToEnqueueKey = "items_to_enqueue"

// TakeStagedItems removes the staged item list from md and returns it.
// Anything under the key that is not a list of items is removed and
// dropped. A map left empty by the removal is returned as nil, so a draft
// that held only the list stores no metadata.
func TakeStagedItems(md map[string]any) (items []map[string]any, rest map[string]any) {
	if md == nil {
		return nil, nil
	}
	items, _ = md[MetadataItemsToEnqueueKey].([]map[string]any)
	delete(md, MetadataItemsToEnqueueKey)
	if len(md) == 0 {
		return items, nil
	}
	return items, md
}
