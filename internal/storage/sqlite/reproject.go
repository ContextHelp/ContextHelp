package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/projection"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/indexsig"
)

var _ storage.ProjectionStore = (*ObjectStore)(nil)

// CountStaleProjections implements storage.ProjectionStore.
func (s *ObjectStore) CountStaleProjections(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM objects WHERE projection_version != ?`,
		indexsig.ProjectionVersion).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count stale projections: %w", err)
	}
	return n, nil
}

// ListStaleProjections implements storage.ProjectionStore. Pages walk the
// id index from after, so a run reads each row once however few are stale.
func (s *ObjectStore) ListStaleProjections(ctx context.Context, after string, limit int) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id FROM objects WHERE id > ? AND projection_version != ? ORDER BY id LIMIT ?`,
		after, indexsig.ProjectionVersion, limit)
	if err != nil {
		return nil, fmt.Errorf("list stale projections: %w", err)
	}
	defer rows.Close()
	ids := make([]string, 0, max(limit, 0))
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("list stale projections: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Reproject implements storage.ProjectionStore.
//
// The transaction writes first: stamping the row takes SQLite's write lock
// before the row is read, so a concurrent Create/Update either committed
// before (the read sees it, and a row it already stamped is skipped) or
// waits until this commits. A read-first deferred transaction would fail
// with SQLITE_BUSY instead of queueing (see Reinforce).
func (s *ObjectStore) Reproject(ctx context.Context, id string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("reproject %s: begin tx: %w", id, err)
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx,
		`UPDATE objects SET projection_version = ? WHERE id = ? AND projection_version != ?`,
		indexsig.ProjectionVersion, id, indexsig.ProjectionVersion)
	if err != nil {
		return false, fmt.Errorf("reproject %s: stamp: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil // gone, or already current
	}

	if err := reindexRowTx(ctx, tx, id); err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return false, nil
		}
		return false, fmt.Errorf("reproject %s: %w", id, err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("reproject %s: commit: %w", id, err)
	}
	return true, nil
}

// reindexRowTx re-derives object id's FTS body from its stored fields
// (projection.ProjectIndex), rewrites the body and its objects_fts entry
// when they differ, and stamps the current projection version. It is
// what Update does to the index, for a row a narrower write (Reinforce)
// or a projection change left stale. A missing row wraps
// storage.ErrNotFound.
//
// The stored body must still be the one objects_fts indexed: the entry
// is dropped by re-reading it (see deleteObjectFTSTx).
func reindexRowTx(ctx context.Context, tx *sql.Tx, id string) error {
	obj, err := scanObject(tx.QueryRowContext(ctx, `SELECT
		id, type, subtype, raw_content, content_type, text_content,
		metadata, summaries, sections, tags, mentions,
		decisions, tasks, pipeline, source,
		registry_influences, content_hash, reinforcement_count, last_reinforced_at,
		created_at, updated_at, fts_indexed, status, inbox_note,
		remind_at, reminded_at, profile_id, graph_json, source_key, change_seq, classes, session_id, expires_at, expiry_scope, encrypted, encrypt_scope, stance, highlight_color, version
	FROM objects WHERE id = ?`, id))
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return err
		}
		return fmt.Errorf("load: %w", err)
	}
	cols := storage.MaskedPIIColumns()
	storedPII := make([]string, len(cols))
	var stored, storedMasked string
	dest := make([]any, 0, 2+len(cols))
	dest = append(dest, &stored, &storedMasked)
	for i := range storedPII {
		dest = append(dest, &storedPII[i])
	}
	// #nosec G202 -- cols are storage.MaskedPIIColumns, fixed names.
	if err := tx.QueryRowContext(ctx,
		`SELECT projected_fts_body, projected_fts_body_masked, `+strings.Join(cols, ", ")+` FROM objects WHERE id = ?`, id).Scan(dest...); err != nil {
		return fmt.Errorf("load body: %w", err)
	}

	index := projection.ProjectIndex(obj)
	body := index.FTSBody
	piiChanged := false
	for i, v := range maskedPIIArgs(index) {
		s, ok := v.(string)
		piiChanged = piiChanged || !ok || s != storedPII[i]
	}
	if body != stored || index.MaskedFTSBody != storedMasked || piiChanged {
		// Same order as Update: drop the entries while the row still holds
		// the old bodies, rewrite, then index the new bodies.
		if err := deleteObjectFTSTx(ctx, tx, id); err != nil {
			return fmt.Errorf("drop fts entry: %w", err)
		}
		args := append([]any{body, index.MaskedFTSBody}, maskedPIIArgs(index)...)
		// #nosec G202 -- maskedPIISets names storage.MaskedPIIColumns, fixed names.
		if _, err := tx.ExecContext(ctx,
			`UPDATE objects SET projected_fts_body = ?, projected_fts_body_masked = ?, `+maskedPIISets+`,
			        fts_indexed = CASE WHEN ? != '' THEN 1 ELSE fts_indexed END
			  WHERE id = ?`, append(args, body, id)...); err != nil {
			return fmt.Errorf("write body: %w", err)
		}
		if err := insertObjectFTSTx(ctx, tx, id, index); err != nil {
			return fmt.Errorf("index body: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE objects SET projection_version = ? WHERE id = ?`,
		indexsig.ProjectionVersion, id); err != nil {
		return fmt.Errorf("stamp: %w", err)
	}
	return nil
}
