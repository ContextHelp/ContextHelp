package sqlite

import (
	"context"
	"fmt"
)

// objectChangeSeqUpdateTriggerSkipKeys is objects_change_seq_update (see
// objectChangeSeqUpdateTriggerSkipSig) except that an UPDATE which
// changes tag_keys and not tags does not bump change_seq either: tag_keys
// is derived from tags and never goes on the wire, so re-keying under a
// new tags.joiner must not re-push every object to federation targets.
const objectChangeSeqUpdateTriggerSkipKeys = `CREATE TRIGGER objects_change_seq_update AFTER UPDATE ON objects
	WHEN NEW.change_seq = OLD.change_seq AND NEW.derivation_sig IS OLD.derivation_sig
	 AND NOT (NEW.tag_keys IS NOT OLD.tag_keys AND NEW.tags IS OLD.tags)
	BEGIN
		UPDATE object_change_counter SET seq = seq + 1 WHERE id = 1;
		UPDATE objects SET change_seq = (SELECT seq FROM object_change_counter WHERE id = 1)
		 WHERE id = NEW.id;
	END`

// migrate074TagKeys adds objects.tag_keys, the JSON array of the row's
// tag keys (taglabel.MatchKey) the query language compares tags on.
// Existing rows get "[]"; the tag-key reconcile that runs after every
// migration pass fills them, since the key is computed in Go. Idempotent.
func migrate074TagKeys(ctx context.Context, d *Driver) error {
	if err := addTableColumnIfMissing(ctx, d, "objects", "tag_keys", "TEXT NOT NULL DEFAULT '[]'"); err != nil {
		return fmt.Errorf("add objects.tag_keys: %w", err)
	}
	if _, err := d.db.ExecContext(ctx, `DROP TRIGGER IF EXISTS objects_change_seq_update`); err != nil {
		return fmt.Errorf("drop objects_change_seq_update: %w", err)
	}
	if _, err := d.db.ExecContext(ctx, objectChangeSeqUpdateTriggerSkipKeys); err != nil {
		return fmt.Errorf("recreate objects_change_seq_update: %w", err)
	}
	return nil
}
