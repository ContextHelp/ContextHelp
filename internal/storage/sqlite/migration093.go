package sqlite

import (
	"context"
	"fmt"
)

// holdsKeyedPerSourceDDL re-keys active holds by (object, source, hold
// id): two sources may each hold an object under the same hold id, and a
// release names its source. Stored rows are not touched; each keeps the
// source it was placed under.
var holdsKeyedPerSourceDDL = []string{
	`DROP INDEX IF EXISTS idx_object_holds_active_pair`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_object_holds_active_key ON object_holds(object_id, source, hold_id) WHERE released_at IS NULL`,
}

// migrate093HoldsKeyedPerSource swaps the active-hold key from (object,
// hold id) to (object, source, hold id). Idempotent.
func migrate093HoldsKeyedPerSource(ctx context.Context, d *Driver) error {
	for _, stmt := range holdsKeyedPerSourceDDL {
		if _, err := d.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("holds keyed per source: %w", err)
		}
	}
	return nil
}
