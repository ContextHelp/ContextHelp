package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Patch implements storage.ObjectStore: the read, the version and hold
// checks and every write run in one transaction, under SQLite's single
// write lock.
func (s *ObjectStore) Patch(ctx context.Context, id string, p storage.ObjectPatchWrite) (storage.ObjectPatchResult, error) {
	var res storage.ObjectPatchResult
	if p.Object != nil && p.Object.ID != id {
		return res, fmt.Errorf("patch object %s: object part is %s", id, p.Object.ID)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return res, fmt.Errorf("patch object %s: begin tx: %w", id, err)
	}
	defer tx.Rollback()

	row, err := readPatchRowTx(ctx, tx, id)
	if err != nil {
		return res, err
	}
	if p.IfVersion > 0 && row.version != p.IfVersion {
		return res, fmt.Errorf("patch object %s: version %d, want %d: %w", id, row.version, p.IfVersion, storage.ErrObjectChanged)
	}
	stanceChanged := p.Stance != nil && !storage.SameStance(row.stance, p.Stance.Next)
	colorChanged := p.HighlightColor != nil && !storage.SameHighlightColor(row.color, p.HighlightColor.Next)
	if p.Object == nil && !stanceChanged && !colorChanged {
		return res, nil
	}
	if err := s.writePatchTx(ctx, tx, id, p, row.stance, stanceChanged, colorChanged); err != nil {
		return res, err
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("patch object %s: commit: %w", id, err)
	}
	return storage.ObjectPatchResult{Written: true, StanceChanged: stanceChanged, HighlightColorChanged: colorChanged}, nil
}

// writePatchTx runs the writes of a patch that changes something, after
// the hold check: the object part, the stance (prev is the stance it
// replaces), the highlight color, the outbox entry.
func (s *ObjectStore) writePatchTx(ctx context.Context, tx *sql.Tx, id string, p storage.ObjectPatchWrite, prev *storage.Stance, stanceChanged, colorChanged bool) error {
	if err := assertNotHeldTx(ctx, tx, id); err != nil {
		return err
	}
	if p.Object != nil {
		if err := s.updateTx(ctx, tx, p.Object); err != nil {
			return err
		}
	}
	if stanceChanged {
		if err := patchStanceTx(ctx, tx, id, prev, p.Stance); err != nil {
			return err
		}
	}
	if colorChanged {
		if err := patchHighlightColorTx(ctx, tx, id, p.HighlightColor); err != nil {
			return err
		}
	}
	return appendOutboxTx(ctx, tx)
}

// patchRow is what Patch reads of the row before it writes.
type patchRow struct {
	stance  *storage.Stance
	color   *storage.HighlightColor
	version int64
}

func readPatchRowTx(ctx context.Context, tx *sql.Tx, id string) (patchRow, error) {
	var (
		stance, color sql.NullString
		row           patchRow
	)
	err := tx.QueryRowContext(ctx, `SELECT stance, highlight_color, version FROM objects WHERE id = ?`, id).Scan(&stance, &color, &row.version)
	if errors.Is(err, sql.ErrNoRows) {
		return row, fmt.Errorf("patch object %s: %w", id, storage.ErrNotFound)
	}
	if err != nil {
		return row, fmt.Errorf("patch object %s: read: %w", id, err)
	}
	row.stance, row.color = nullStance(stance), nullHighlightColor(color)
	return row, nil
}

// patchStanceTx writes u's stance and its history entry; prev is the
// stance it replaces.
func patchStanceTx(ctx context.Context, tx *sql.Tx, id string, prev *storage.Stance, u *storage.StanceUpdate) error {
	at := u.At.UTC().Format(time.RFC3339)
	if _, err := tx.ExecContext(ctx, `UPDATE objects SET stance = ?, updated_at = ? WHERE id = ?`,
		stanceArg(u.Next), at, id); err != nil {
		return fmt.Errorf("patch object %s: stance: %w", id, err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO stance_history (object_id, previous, next, changed_at, principal) VALUES (?, ?, ?, ?, ?)`,
		id, stanceArg(prev), stanceArg(u.Next), at, u.By); err != nil {
		return fmt.Errorf("patch object %s: stance history: %w", id, err)
	}
	return nil
}

func patchHighlightColorTx(ctx context.Context, tx *sql.Tx, id string, u *storage.HighlightColorUpdate) error {
	if _, err := tx.ExecContext(ctx, `UPDATE objects SET highlight_color = ?, updated_at = ? WHERE id = ?`,
		highlightColorArg(u.Next), u.At.UTC().Format(time.RFC3339), id); err != nil {
		return fmt.Errorf("patch object %s: highlight colour: %w", id, err)
	}
	return nil
}
