package sqlite

import (
	"context"
	"fmt"
)

// migrate083EntityIdentityKey adds entities.identity_key, the lateral
// identity key (<platform>/<entity type>/<id>) of an entity that
// started as a promoted lateral candidate. NULL for every other entity.
// A partial unique index makes the key resolve to at most one entity.
// Re-runnable: the column is added only when missing.
func migrate083EntityIdentityKey(ctx context.Context, d *Driver) error {
	var n int
	if err := d.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('entities') WHERE name = 'identity_key'`).Scan(&n); err != nil {
		return fmt.Errorf("inspect entities: %w", err)
	}
	if n == 0 {
		if _, err := d.db.ExecContext(ctx, `ALTER TABLE entities ADD COLUMN identity_key TEXT`); err != nil {
			return fmt.Errorf("add entities.identity_key: %w", err)
		}
	}
	if _, err := d.db.ExecContext(ctx,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_entities_identity_key ON entities(identity_key) WHERE identity_key IS NOT NULL`); err != nil {
		return fmt.Errorf("index entities.identity_key: %w", err)
	}
	return nil
}
