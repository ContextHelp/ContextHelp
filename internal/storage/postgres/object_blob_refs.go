package postgres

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
	idx := 2
	clause, sargs := s.andScope(&idx)
	// #nosec G202 -- clause is compiled SQL whose values are bound in sargs.
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM objects
		WHERE (blob_keys ? $1
			OR (blob_keys IS NULL AND (metadata->>'blob_key' = $1 OR metadata->>'original_blob_key' = $1)))`+clause,
		append([]any{key}, sargs...)...).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count blob refs %s: %w", key, err)
	}
	return n, nil
}
