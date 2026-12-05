package postgres

// collectionsStatements create the collections store (migration 55,
// mirroring SQLite 074): collections and collection_items. Every statement
// is re-runnable.
var collectionsStatements = []string{
	`CREATE TABLE IF NOT EXISTS collections (
		id         TEXT PRIMARY KEY,
		profile_id TEXT NOT NULL DEFAULT '',
		kind       TEXT NOT NULL,
		name       TEXT NOT NULL DEFAULT '',
		medium     TEXT NOT NULL DEFAULT 'feed',
		feed_id    TEXT,
		settings   JSONB NOT NULL DEFAULT '{}',
		created_at TIMESTAMPTZ NOT NULL,
		updated_at TIMESTAMPTZ NOT NULL
	)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_collections_feed ON collections(feed_id) WHERE feed_id IS NOT NULL`,
	`CREATE INDEX IF NOT EXISTS idx_collections_profile_kind ON collections(profile_id, kind)`,
	`CREATE TABLE IF NOT EXISTS collection_items (
		collection_id TEXT NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
		object_id     TEXT NOT NULL REFERENCES objects(id) ON DELETE CASCADE,
		item_key      TEXT NOT NULL,
		home          BOOLEAN NOT NULL DEFAULT FALSE,
		position      INTEGER NOT NULL,
		added_at      TIMESTAMPTZ NOT NULL,
		PRIMARY KEY (collection_id, object_id),
		UNIQUE (collection_id, item_key)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_collection_items_object ON collection_items(object_id)`,
}
