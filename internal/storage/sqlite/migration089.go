package sqlite

import (
	"context"
	"fmt"
)

// migration089Statements create instance_keys, the instance's own
// secrets each stored wrapped under the key provider (the content hash
// key of encrypted objects), and blank the content hash of every
// encrypted object: it is an unkeyed hash of the plaintext. Such an
// object gets a keyed hash again only when it is captured anew. Every
// object blanked is pushed to peers again (see the statement).
var migration089Statements = []string{
	`CREATE TABLE IF NOT EXISTS instance_keys (
		name       TEXT PRIMARY KEY,
		key_id     TEXT NOT NULL,
		wrapped    BLOB NOT NULL,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`,
	// The blank moves each such object in the change order (the
	// objects_change_seq_update trigger), so it is pushed to peers again.
	// On purpose: a peer holds the same unkeyed hash and drops it only
	// when the blanked row reaches it: its push receiver (local or HTTP)
	// blanks the hash of an encrypted object it already holds
	// (storageutil.DropSealedHash). A pull subscriber overwrites the row
	// it pulled with the blanked one.
	`UPDATE objects SET content_hash = '' WHERE encrypted = 1 AND content_hash != ''`,
}

// migrate089SealedContentHash runs migration089Statements. Idempotent.
func migrate089SealedContentHash(ctx context.Context, d *Driver) error {
	for _, stmt := range migration089Statements {
		if _, err := d.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("sealed content hash: %w", err)
		}
	}
	return nil
}
