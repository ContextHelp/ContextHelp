package storageutil

import "fmt"

// MetadataItemsToEnqueueKey is the draft metadata key under which the
// steps of a container pipeline stage the item jobs the worker enqueues
// once the container is stored. It is a work list for the worker, not part
// of the stored object: TakeStagedItems removes it before any write.
const MetadataItemsToEnqueueKey = "items_to_enqueue"

// TakeStagedItems removes the staged item list from md and returns it. A
// draft that came back from a pod holds the list as JSON decoded it, a
// list of maps; both forms are accepted. Any other shape is an error, not
// an empty list: the items must not be dropped silently. The key is
// removed either way. A map left empty by the removal is returned as nil,
// so a draft that held only the list stores no metadata.
func TakeStagedItems(md map[string]any) (items []map[string]any, rest map[string]any, err error) {
	if md == nil {
		return nil, nil, nil
	}
	raw, ok := md[MetadataItemsToEnqueueKey]
	delete(md, MetadataItemsToEnqueueKey)
	if len(md) == 0 {
		rest = nil
	} else {
		rest = md
	}
	if !ok || raw == nil {
		return nil, rest, nil
	}
	switch v := raw.(type) {
	case []map[string]any:
		return v, rest, nil
	case []any:
		items = make([]map[string]any, 0, len(v))
		for i, e := range v {
			m, isMap := e.(map[string]any)
			if !isMap {
				return nil, rest, fmt.Errorf("staged items: entry %d is %T, not an object", i, e)
			}
			items = append(items, m)
		}
		return items, rest, nil
	default:
		return nil, rest, fmt.Errorf("staged items: %T is not a list of objects", raw)
	}
}
