package postgres

import (
	"context"
	"fmt"

	"github.com/ideacrafterslabs/ctxt/internal/storage/blobref"
)

// legacyRedacted is true of a row an expiry redaction stamped, with its
// time and scope (storage.LegacyBlobKeys).
const legacyRedacted = `(COALESCE(jsonb_typeof(metadata->'expiry_redacted_at') = 'string' AND metadata->>'expiry_redacted_at' <> '', FALSE)
	AND COALESCE(jsonb_typeof(metadata->'expiry_redacted_scope') = 'string' AND metadata->>'expiry_redacted_scope' <> '', FALSE))`

// legacyHolds is true of a row with no recorded keys that holds the key
// $1 refers to as $2: storage.LegacyBlobKeys in SQL, rule for rule.
const legacyHolds = `(blob_keys IS NULL AND (
	(metadata->>'blob_key' = $1 AND (encrypted OR raw_content = $2 OR text_content = $2 OR ` + legacyRedacted + `))
	OR (` + legacyRedacted + ` AND COALESCE(metadata->>'blob_key', '') = '' AND (raw_content = $2 OR text_content = $2))
	OR (metadata->>'original_blob_key' = $1 AND EXISTS (
		SELECT 1 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(graph_json->'nodes') = 'array' THEN graph_json->'nodes' ELSE '[]'::jsonb END) AS n
		WHERE n->>'node_type' = 'artifact' AND n->'metadata'->>'blob_key' = $1))))`

// CountBlobRefs counts the objects that refer to blob key: the server
// recorded it in their blob_keys column, or, where the column is NULL,
// the row holds it as storage.LegacyBlobKeys decides. A scoped store
// counts the visible ones, which is how a restricted viewer's blob reads
// learn whether a key is theirs to read.
func (s *ObjectStore) CountBlobRefs(ctx context.Context, key string) (int, error) {
	var n int
	idx := 3
	clause, sargs := s.andScope(&idx)
	// #nosec G202 -- clause is compiled SQL whose values are bound in sargs.
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM objects
		WHERE (COALESCE((blob_keys->'k') ? $1, FALSE) OR `+legacyHolds+`)`+clause,
		append([]any{key, blobref.For(key)}, sargs...)...).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count blob refs %s: %w", key, err)
	}
	return n, nil
}
