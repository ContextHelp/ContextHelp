package sqlite

import (
	"context"
	"fmt"
)

// CountBlobRefs counts the objects that refer to blob key: the server
// recorded it in their blob_keys column. A row written before the column
// (NULL) counts when metadata.blob_key or metadata.original_blob_key
// names it. A scoped store counts the visible ones, which is how a
// restricted viewer's blob reads learn whether a key is theirs to read.
func (s *ObjectStore) CountBlobRefs(ctx context.Context, key string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM objects
		WHERE (EXISTS (SELECT 1 FROM json_each(blob_keys) WHERE json_each.value = ?)
			OR (blob_keys IS NULL AND (json_extract(metadata, '$.blob_key') = ? OR json_extract(metadata, '$.original_blob_key') = ?)))`+s.andScope(),
		append([]any{key, key, key}, s.scopeArgs()...)...).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count blob refs %s: %w", key, err)
	}
	return n, nil
}
