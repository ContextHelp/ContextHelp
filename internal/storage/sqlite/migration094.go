package sqlite

import (
	"context"
	"fmt"
)

// objectBlobKeysStaleTrigger sets blob_keys NULL after a write of
// content or metadata that leaves it as it was: one by a binary that
// does not know the column (run again after an upgrade, say). What the
// row recorded no longer describes it, and it is read as a row without
// keys (storage.LegacyBlobKeys). Every write here that touches these
// columns writes blob_keys too, with a new mark (storage.BlobKeysColumn).
const objectBlobKeysStaleTrigger = `CREATE TRIGGER IF NOT EXISTS objects_blob_keys_stale
	AFTER UPDATE OF raw_content, text_content, metadata, graph_json ON objects
	WHEN NEW.blob_keys IS NOT NULL AND NEW.blob_keys IS OLD.blob_keys
	 AND (NEW.raw_content IS NOT OLD.raw_content OR NEW.text_content IS NOT OLD.text_content
	  OR NEW.metadata IS NOT OLD.metadata OR NEW.graph_json IS NOT OLD.graph_json)
	BEGIN
		UPDATE objects SET blob_keys = NULL WHERE id = NEW.id;
	END`

// migrate094ObjectBlobKeys adds objects.blob_keys and the trigger that
// keeps it honest. Idempotent. Stored rows are not touched: NULL reads as
// "derive from the row".
func migrate094ObjectBlobKeys(ctx context.Context, d *Driver) error {
	if err := addTableColumnIfMissing(ctx, d, "objects", "blob_keys", "TEXT"); err != nil {
		return fmt.Errorf("add objects.blob_keys: %w", err)
	}
	if _, err := d.db.ExecContext(ctx, objectBlobKeysStaleTrigger); err != nil {
		return fmt.Errorf("create blob_keys trigger: %w", err)
	}
	return nil
}
