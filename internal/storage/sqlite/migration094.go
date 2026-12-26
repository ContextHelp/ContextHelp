package sqlite

import (
	"context"
	"fmt"
)

// migrate094ObjectBlobKeys adds objects.blob_keys. Idempotent. Stored
// rows are not touched: NULL reads as "derive from the row".
func migrate094ObjectBlobKeys(ctx context.Context, d *Driver) error {
	var n int
	if err := d.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('objects') WHERE name = 'blob_keys'`).Scan(&n); err != nil {
		return fmt.Errorf("check blob_keys column: %w", err)
	}
	if n > 0 {
		return nil
	}
	if _, err := d.db.ExecContext(ctx, `ALTER TABLE objects ADD COLUMN blob_keys TEXT`); err != nil {
		return fmt.Errorf("add blob_keys column: %w", err)
	}
	return nil
}
