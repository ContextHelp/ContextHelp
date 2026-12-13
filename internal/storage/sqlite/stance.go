package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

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

// SetStance implements storage.ObjectStore: the read, the conditional
// check, the write and the history entry run in one transaction, under
// SQLite's single write lock.
func (s *ObjectStore) SetStance(ctx context.Context, id string, u storage.StanceUpdate) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("set stance: begin tx: %w", err)
	}
	defer tx.Rollback()

	var (
		cur     sql.NullString
		version int64
	)
	err = tx.QueryRowContext(ctx, `SELECT stance, version FROM objects WHERE id = ?`, id).Scan(&cur, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("set stance %s: %w", id, storage.ErrNotFound)
	}
	if err != nil {
		return false, fmt.Errorf("set stance %s: read: %w", id, err)
	}
	if u.IfVersion > 0 && version != u.IfVersion {
		return false, fmt.Errorf("set stance %s: version %d, want %d: %w", id, version, u.IfVersion, storage.ErrObjectChanged)
	}
	prev := nullStance(cur)
	if storage.SameStance(prev, u.Next) {
		return false, nil
	}
	if err := assertNotHeldTx(ctx, tx, id); err != nil {
		return false, err
	}
	at := u.At.UTC().Format(time.RFC3339)
	if _, err := tx.ExecContext(ctx, `UPDATE objects SET stance = ?, updated_at = ? WHERE id = ?`,
		stanceArg(u.Next), at, id); err != nil {
		return false, fmt.Errorf("set stance %s: %w", id, err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO stance_history (object_id, previous, next, changed_at, principal) VALUES (?, ?, ?, ?, ?)`,
		id, stanceArg(prev), stanceArg(u.Next), at, u.By); err != nil {
		return false, fmt.Errorf("set stance %s: history: %w", id, err)
	}
	if err := appendOutboxTx(ctx, tx); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("set stance %s: commit: %w", id, err)
	}
	return true, nil
}

// StanceHistory implements storage.ObjectStore. A restricted viewer's
// store answers none before it reaches here (the history is
// owner-private).
func (s *ObjectStore) StanceHistory(ctx context.Context, id string) ([]storage.StanceChange, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT previous, next, changed_at, principal FROM stance_history WHERE object_id = ? ORDER BY id`, id)
	if err != nil {
		return nil, fmt.Errorf("stance history %s: %w", id, err)
	}
	defer rows.Close()
	var out []storage.StanceChange
	for rows.Next() {
		var (
			prev, next sql.NullString
			at         string
			c          storage.StanceChange
		)
		if err := rows.Scan(&prev, &next, &at, &c.Principal); err != nil {
			return nil, fmt.Errorf("stance history %s: scan: %w", id, err)
		}
		if c.ChangedAt, err = time.Parse(time.RFC3339, at); err != nil {
			return nil, fmt.Errorf("stance history %s: changed_at: %w", id, err)
		}
		c.Previous, c.Next = nullStance(prev), nullStance(next)
		out = append(out, c)
	}
	return out, rows.Err()
}

// StanceCounts implements storage.ObjectStore: one GROUP BY over the
// rows List would match. A restricted viewer's store refuses before it
// reaches here (the stance is owner-private).
func (s *ObjectStore) StanceCounts(ctx context.Context, filter storage.ObjectFilter) (map[storage.Stance]int, error) {
	conditions, args := objectListConditions(filter, false, s.scope)
	conditions = append(conditions, "stance IS NOT NULL")
	// #nosec G202 -- whereClause joins objectListConditions' fixed predicates; values are bound.
	rows, err := s.db.QueryContext(ctx, "SELECT stance, COUNT(*) FROM objects"+whereClause(conditions)+" GROUP BY stance", args...)
	if err != nil {
		return nil, fmt.Errorf("stance counts: %w", err)
	}
	defer rows.Close()
	out := map[storage.Stance]int{}
	for rows.Next() {
		var (
			st string
			n  int
		)
		if err := rows.Scan(&st, &n); err != nil {
			return nil, fmt.Errorf("stance counts: scan: %w", err)
		}
		out[storage.Stance(st)] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("stance counts: %w", err)
	}
	return out, nil
}
