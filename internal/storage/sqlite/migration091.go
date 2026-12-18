package sqlite

import (
	"context"
	"fmt"
)

// migrate091PageNotes creates page_notes, the owner's note on each
// page's highlights: one row per page key (the canonical URL, or a
// keyed hash of it for a sealed note). Idempotent.
func migrate091PageNotes(ctx context.Context, d *Driver) error {
	if _, err := d.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS page_notes (
		page_key   TEXT PRIMARY KEY,
		note       TEXT NOT NULL,
		sealed     INTEGER NOT NULL DEFAULT 0 CHECK (sealed IN (0, 1)),
		version    INTEGER NOT NULL CHECK (version > 0),
		updated_at INTEGER NOT NULL
	)`); err != nil {
		return fmt.Errorf("create page_notes: %w", err)
	}
	return nil
}
