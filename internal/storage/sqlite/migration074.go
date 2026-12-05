package sqlite

import (
	"context"
	"fmt"
)

// collectionsDDL creates the collections store: collections and their
// collection_items membership rows. Each statement is idempotent; a replay
// is a no-op.
var collectionsDDL = []string{
	`CREATE TABLE IF NOT EXISTS collections (
		id         TEXT PRIMARY KEY,
		profile_id TEXT NOT NULL DEFAULT '',
		kind       TEXT NOT NULL,
		name       TEXT NOT NULL DEFAULT '',
		medium     TEXT NOT NULL DEFAULT 'feed',
		feed_id    TEXT,
		settings   TEXT NOT NULL DEFAULT '{}',
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_collections_feed ON collections(feed_id) WHERE feed_id IS NOT NULL`,
	`CREATE INDEX IF NOT EXISTS idx_collections_profile_kind ON collections(profile_id, kind)`,
	`CREATE TABLE IF NOT EXISTS collection_items (
		collection_id TEXT NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
		object_id     TEXT NOT NULL REFERENCES objects(id) ON DELETE CASCADE,
		item_key      TEXT NOT NULL,
		home          INTEGER NOT NULL DEFAULT 0,
		position      INTEGER NOT NULL,
		added_at      TEXT NOT NULL,
		PRIMARY KEY (collection_id, object_id),
		UNIQUE (collection_id, item_key)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_collection_items_object ON collection_items(object_id)`,
}

// migrate074Collections creates the collections and collection_items tables.
func migrate074Collections(ctx context.Context, d *Driver) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, stmt := range collectionsDDL {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("create collections tables: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}
