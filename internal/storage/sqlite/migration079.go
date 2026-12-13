package sqlite

import (
	"context"
	"fmt"
)

// objectChangeSeqUpdateTriggerVersion is objects_change_seq_update (see
// objectChangeSeqUpdateTriggerSkipKeys) that also bumps objects.version
// in the stamping UPDATE: every write that moves the object in the change
// order bumps its version by one, so a conditional write (If-Match) can
// compare against it.
const objectChangeSeqUpdateTriggerVersion = `CREATE TRIGGER objects_change_seq_update AFTER UPDATE ON objects
	WHEN NEW.change_seq = OLD.change_seq AND NEW.derivation_sig IS OLD.derivation_sig
	 AND NOT (NEW.tag_keys IS NOT OLD.tag_keys AND NEW.tags IS OLD.tags)
	BEGIN
		UPDATE object_change_counter SET seq = seq + 1 WHERE id = 1;
		UPDATE objects SET change_seq = (SELECT seq FROM object_change_counter WHERE id = 1),
		 version = version + 1
		 WHERE id = NEW.id;
	END`

// stanceCheck bounds objects.stance to the stance values (storage.Stances).
const stanceCheck = `CHECK (stance IS NULL OR stance IN ('agree', 'lean-agree', 'neutral', 'lean-disagree', 'disagree'))`

// migrate079Stance adds objects.stance (nullable, the stance values only),
// objects.version (1 for every existing row, bumped by the change-order
// trigger from now on), jobs.user_stance (the stance a capture carries to
// the worker, ” for none) and stance_history, the stance changes of an
// object, deleted with it. Nothing is an FTS input, so no re-projection
// follows. Idempotent.
func migrate079Stance(ctx context.Context, d *Driver) error {
	if err := addTableColumnIfMissing(ctx, d, "objects", "stance", "TEXT "+stanceCheck); err != nil {
		return fmt.Errorf("add objects.stance: %w", err)
	}
	if err := addTableColumnIfMissing(ctx, d, "objects", "version", "INTEGER NOT NULL DEFAULT 1"); err != nil {
		return fmt.Errorf("add objects.version: %w", err)
	}
	if err := addJobsColumnIfMissing(ctx, d, "user_stance", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return fmt.Errorf("add jobs.user_stance: %w", err)
	}
	for _, q := range []string{
		`CREATE INDEX IF NOT EXISTS idx_objects_stance ON objects(stance) WHERE stance IS NOT NULL`,
		`CREATE TABLE IF NOT EXISTS stance_history (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			object_id  TEXT NOT NULL REFERENCES objects(id) ON DELETE CASCADE,
			previous   TEXT,
			next       TEXT,
			changed_at TEXT NOT NULL,
			principal  TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_stance_history_object ON stance_history(object_id, id)`,
		`DROP TRIGGER IF EXISTS objects_change_seq_update`,
		objectChangeSeqUpdateTriggerVersion,
	} {
		if _, err := d.db.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("migration 079: %w", err)
		}
	}
	return nil
}
