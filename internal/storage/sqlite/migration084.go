package sqlite

import (
	"context"
	"fmt"
)

// migrate084LateralEdgesUnique makes the lateral edges unique: a
// parent's refers_to_canonical edge to an entity and a candidate's
// discovered_by edge to a parent are written once per pair, and two writers
// racing must not leave two. Duplicates of these two edge types, if any,
// are collapsed first, keeping the oldest row of each group (the lowest
// rowid: edges are append-only, so it is the first written). Other edge
// types are untouched. Re-runnable.
func migrate084LateralEdgesUnique(ctx context.Context, d *Driver) error {
	if _, err := d.db.ExecContext(ctx, `DELETE FROM edges WHERE edge_type IN ('refers_to_canonical', 'discovered_by')
		AND rowid NOT IN (SELECT MIN(rowid) FROM edges WHERE edge_type IN ('refers_to_canonical', 'discovered_by')
		                  GROUP BY edge_type, from_type, from_id, to_type, to_id)`); err != nil {
		return fmt.Errorf("collapse duplicate lateral edges: %w", err)
	}
	if _, err := d.db.ExecContext(ctx, `CREATE UNIQUE INDEX IF NOT EXISTS idx_edges_lateral_unique
		ON edges(edge_type, from_type, from_id, to_type, to_id)
		WHERE edge_type IN ('refers_to_canonical', 'discovered_by')`); err != nil {
		return fmt.Errorf("index lateral edges: %w", err)
	}
	return nil
}
