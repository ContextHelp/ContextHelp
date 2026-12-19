package sqlite

import (
	"context"
	"fmt"
)

// migrate092ObligationOrigin gives bos_obligations an origin column
// (who sent the obligation: the access authority or the owner) and
// makes (origin, id) its key, so each origin has its own id space. The
// rows stored so far came through the access protocol's mount: they
// take the authority's origin. SQLite cannot change a primary key in
// place: the table is rebuilt. Idempotent.
func migrate092ObligationOrigin(ctx context.Context, d *Driver) error {
	var n int
	if err := d.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('bos_obligations') WHERE name = 'origin'`).Scan(&n); err != nil {
		return fmt.Errorf("bos_obligations columns: %w", err)
	}
	if n > 0 {
		return nil
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, stmt := range []string{
		`CREATE TABLE bos_obligations_origin (
			origin         TEXT NOT NULL,
			id             TEXT NOT NULL,
			kind           TEXT NOT NULL,
			request_sha256 TEXT NOT NULL,
			state          TEXT NOT NULL,
			status_json    TEXT NOT NULL,
			created_at     INTEGER NOT NULL,
			updated_at     INTEGER NOT NULL,
			PRIMARY KEY (origin, id)
		)`,
		`INSERT INTO bos_obligations_origin (origin, id, kind, request_sha256, state, status_json, created_at, updated_at)
		 SELECT 'bos', id, kind, request_sha256, state, status_json, created_at, updated_at FROM bos_obligations`,
		`DROP TABLE bos_obligations`,
		`ALTER TABLE bos_obligations_origin RENAME TO bos_obligations`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("bos_obligations origin: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}
