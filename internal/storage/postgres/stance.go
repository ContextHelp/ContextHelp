package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// stanceArg is s as the objects.stance column stores it: NULL for none.
func stanceArg(s *storage.Stance) any {
	if s == nil {
		return nil
	}
	return string(*s)
}

// nullStance is a stance column read back: nil for NULL.
func nullStance(v sql.NullString) *storage.Stance {
	if !v.Valid {
		return nil
	}
	return storage.StancePtr(storage.Stance(v.String))
}

// SetStance implements storage.ObjectStore: Patch with the stance
// alone.
func (s *ObjectStore) SetStance(ctx context.Context, id string, u storage.StanceUpdate) (bool, error) {
	res, err := s.Patch(ctx, id, storage.ObjectPatchWrite{Stance: &u, IfVersion: u.IfVersion})
	if err != nil {
		return false, err
	}
	return res.StanceChanged, nil
}

// StanceHistory implements storage.ObjectStore. A restricted viewer's
// store answers none before it reaches here (the history is
// owner-private).
func (s *ObjectStore) StanceHistory(ctx context.Context, id string) ([]storage.StanceChange, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT previous, next, changed_at, principal FROM stance_history WHERE object_id = $1 ORDER BY id`, id)
	if err != nil {
		return nil, fmt.Errorf("stance history %s: %w", id, err)
	}
	defer rows.Close()
	var out []storage.StanceChange
	for rows.Next() {
		var (
			prev, next sql.NullString
			c          storage.StanceChange
		)
		if err := rows.Scan(&prev, &next, &c.ChangedAt, &c.Principal); err != nil {
			return nil, fmt.Errorf("stance history %s: scan: %w", id, err)
		}
		c.ChangedAt = c.ChangedAt.UTC()
		c.Previous, c.Next = nullStance(prev), nullStance(next)
		out = append(out, c)
	}
	return out, rows.Err()
}

// StanceCounts implements storage.ObjectStore: one GROUP BY over the
// rows List would match. A restricted viewer's store refuses before it
// reaches here (the stance is owner-private).
func (s *ObjectStore) StanceCounts(ctx context.Context, filter storage.ObjectFilter) (map[storage.Stance]int, error) {
	conditions, args, _ := objectListConditionsPG(filter, 1, s.scope)
	conditions = append(conditions, "stance IS NOT NULL")
	// #nosec G202 -- the conditions are objectListConditionsPG's fixed predicates; values are bound.
	rows, err := s.db.QueryContext(ctx, "SELECT stance, COUNT(*) FROM objects WHERE "+strings.Join(conditions, " AND ")+" GROUP BY stance", args...)
	if err != nil {
		return nil, fmt.Errorf("stance counts: %w", err)
	}
	return scanStanceCounts(rows)
}

// StanceCountsBySQL implements storage.ObjectStore: one GROUP BY over the
// rows ListBySQL would match, the NULL stance group included. A
// restricted viewer's store refuses before it reaches here.
func (s *ObjectStore) StanceCountsBySQL(ctx context.Context, where string, args []any, filter storage.ObjectFilter) (map[storage.Stance]int, error) {
	// List's predicates are numbered after the caller's placeholders, as
	// in ListBySQL, so where runs exactly as compiled.
	conditions, condArgs, _ := objectListConditionsPG(filter, len(args)+1, s.scope)
	if where != "" {
		conditions = append([]string{"(" + where + ")"}, conditions...)
	}
	args = append(append([]any(nil), args...), condArgs...)
	clause := ""
	if len(conditions) > 0 {
		clause = " WHERE " + strings.Join(conditions, " AND ")
	}
	// #nosec G202 -- where is a compiled RSQL predicate (values bound in args); the rest are objectListConditionsPG's fixed predicates.
	rows, err := s.db.QueryContext(ctx, "SELECT stance, COUNT(*) FROM objects"+clause+" GROUP BY stance", args...)
	if err != nil {
		return nil, fmt.Errorf("stance counts by sql: %w", err)
	}
	return scanStanceCounts(rows)
}

// scanStanceCounts reads (stance, count) rows into a map, closing rows;
// a NULL stance counts under the empty Stance.
func scanStanceCounts(rows *sql.Rows) (map[storage.Stance]int, error) {
	defer rows.Close()
	out := map[storage.Stance]int{}
	for rows.Next() {
		var (
			st sql.NullString
			n  int
		)
		if err := rows.Scan(&st, &n); err != nil {
			return nil, fmt.Errorf("stance counts: scan: %w", err)
		}
		out[storage.Stance(st.String)] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("stance counts: %w", err)
	}
	return out, nil
}
