package sqlite

import (
	"context"
	"fmt"

	"github.com/ideacrafterslabs/ctxt/internal/storage/blobref"
)

// legacyRedacted is true of a row an expiry redaction stamped, with its
// time and scope (storage.LegacyBlobKeys).
const legacyRedacted = `(json_type(metadata, '$.expiry_redacted_at') IS 'text' AND json_extract(metadata, '$.expiry_redacted_at') <> ''
	AND json_type(metadata, '$.expiry_redacted_scope') IS 'text' AND json_extract(metadata, '$.expiry_redacted_scope') <> '')`

// legacyNoKey is true of a row whose metadata names no blob_key as a
// string, legacyNoOriginal the same of original_blob_key: what Go reads
// as absent.
const (
	legacyNoKey      = `(json_type(metadata, '$.blob_key') IS NOT 'text' OR json_extract(metadata, '$.blob_key') = '')`
	legacyNoOriginal = `(json_type(metadata, '$.original_blob_key') IS NOT 'text' OR json_extract(metadata, '$.original_blob_key') = '')`
)

// legacyHolds is true of a row with no recorded keys that holds the key
// ?1 refers to as ?2: storage.LegacyBlobKeys in SQL, rule for rule.
const legacyHolds = `(blob_keys IS NULL AND (
	(json_extract(metadata, '$.blob_key') = ?1 AND (encrypted = 1 OR raw_content = ?2 OR text_content = ?2 OR ` + legacyRedacted + `))
	OR (` + legacyRedacted + ` AND ` + legacyNoKey + ` AND (raw_content = ?2 OR text_content = ?2))
	OR (json_extract(metadata, '$.original_blob_key') = ?1 AND EXISTS (
		SELECT 1 FROM json_each(NULLIF(graph_json, ''), '$.nodes') AS n
		WHERE json_extract(n.value, '$.node_type') = 'artifact' AND json_extract(n.value, '$.metadata.blob_key') = ?1))
	OR (` + legacyRedacted + ` AND ` + legacyNoOriginal + ` AND EXISTS (
		SELECT 1 FROM json_each(NULLIF(graph_json, ''), '$.nodes') AS n
		WHERE json_extract(n.value, '$.id') = objects.id || '/artifact/0'
			AND json_extract(n.value, '$.node_type') = 'artifact' AND json_extract(n.value, '$.metadata.blob_key') = ?1))))`

// CountBlobRefs counts the objects that refer to blob key: the server
// recorded it in their blob_keys column, or, where the column is NULL,
// the row holds it as storage.LegacyBlobKeys decides. A scoped store
// counts the visible ones, which is how a restricted viewer's blob reads
// learn whether a key is theirs to read.
func (s *ObjectStore) CountBlobRefs(ctx context.Context, key string) (int, error) {
	var n int
	// The scope's own parameters are unnamed and follow ?1 and ?2.
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM objects
		WHERE (EXISTS (SELECT 1 FROM json_each(blob_keys, '$.k') WHERE json_each.value = ?1) OR `+legacyHolds+`)`+s.andScope(),
		append([]any{key, blobref.For(key)}, s.scopeArgs()...)...).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count blob refs %s: %w", key, err)
	}
	return n, nil
}
