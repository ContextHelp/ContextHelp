package postgres

import (
	"context"
	"fmt"

	"github.com/ideacrafterslabs/ctxt/internal/storage/blobref"
)

// CountBlobRefs counts the objects that refer to blob key: the server
// recorded it in their blob_keys column. A row written before the column
// (NULL) counts when metadata.blob_key or metadata.original_blob_key
// names it, or when it is a redacted row left with the ref alone
// (storage.LegacyBlobKeys). A scoped store counts the visible ones, which is how a
// restricted viewer's blob reads learn whether a key is theirs to read.
func (s *ObjectStore) CountBlobRefs(ctx context.Context, key string) (int, error) {
	var n int
	idx := 3
	clause, sargs := s.andScope(&idx)
	// #nosec G202 -- clause is compiled SQL whose values are bound in sargs.
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM objects
		WHERE (blob_keys ? $1
			OR (blob_keys IS NULL AND (metadata->>'blob_key' = $1 OR metadata->>'original_blob_key' = $1
				OR (metadata->>'expiry_redacted_at' IS NOT NULL AND metadata->>'blob_key' IS NULL
					AND (raw_content = $2 OR text_content = $2)))))`+clause,
		append([]any{key, blobref.For(key)}, sargs...)...).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count blob refs %s: %w", key, err)
	}
	return n, nil
}
