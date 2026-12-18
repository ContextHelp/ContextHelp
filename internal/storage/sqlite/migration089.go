package sqlite

import (
	"context"
	"fmt"
)

// migration089Statements create instance_keys, the instance's own
// secrets each stored wrapped under the key provider (the content hash
// key of encrypted objects), and blank the content hash of every
// encrypted object: it is an unkeyed hash of the plaintext. Such an
// object gets a keyed hash again only when it is captured anew.
var migration089Statements = []string{
	`CREATE TABLE IF NOT EXISTS instance_keys (
		name       TEXT PRIMARY KEY,
		key_id     TEXT NOT NULL,
		wrapped    BLOB NOT NULL,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`,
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
