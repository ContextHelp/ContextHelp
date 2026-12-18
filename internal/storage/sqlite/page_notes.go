package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// pageNoteStore implements storage.PageNoteStore on page_notes.
type pageNoteStore struct{ db *sql.DB }

var _ storage.PageNoteStore = (*pageNoteStore)(nil)

func (s *pageNoteStore) Get(ctx context.Context, key string) (*storage.PageNote, error) {
	var (
		n       storage.PageNote
		updated int64
	)
	err := conn(ctx, s.db).QueryRowContext(ctx,
		`SELECT page_key, note, sealed, version, updated_at FROM page_notes WHERE page_key = ?`, key,
	).Scan(&n.Key, &n.Note, &n.Sealed, &n.Version, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("page note: %w", storage.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("get page note: %w", err)
	}
	n.UpdatedAt = fromMillis(updated)
	return &n, nil
}

func (s *pageNoteStore) Put(ctx context.Context, n storage.PageNote, drop string) error {
	if n.Key == "" {
		return errors.New("put page note: key is required")
	}
	if n.Version < 1 {
		return fmt.Errorf("put page note: version %d: want 1 or more", n.Version)
	}
	return inTx(ctx, s.db, func(ctx context.Context) error {
		q := conn(ctx, s.db)
		if drop != "" && drop != n.Key {
			if _, err := q.ExecContext(ctx, `DELETE FROM page_notes WHERE page_key = ?`, drop); err != nil {
				return fmt.Errorf("put page note: drop: %w", err)
			}
		}
		if _, err := q.ExecContext(ctx, `INSERT INTO page_notes (page_key, note, sealed, version, updated_at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(page_key) DO UPDATE SET note = excluded.note, sealed = excluded.sealed, version = excluded.version, updated_at = excluded.updated_at`,
			n.Key, n.Note, n.Sealed, n.Version, toMillis(n.UpdatedAt)); err != nil {
			return fmt.Errorf("put page note: %w", err)
		}
		return nil
	})
}

func (s *pageNoteStore) Delete(ctx context.Context, key string) error {
	if _, err := conn(ctx, s.db).ExecContext(ctx, `DELETE FROM page_notes WHERE page_key = ?`, key); err != nil {
		return fmt.Errorf("delete page note: %w", err)
	}
	return nil
}

func (s *pageNoteStore) HasSealed(ctx context.Context) (bool, error) {
	var has bool
	if err := conn(ctx, s.db).QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM page_notes WHERE sealed = 1)`).Scan(&has); err != nil {
		return false, fmt.Errorf("page notes: sealed: %w", err)
	}
	return has, nil
}

// Locked runs fn in one transaction. Every transaction here takes the
// database's write lock as it begins (_txlock=immediate), so callers of
// one page, and every other writer, queue behind it.
func (s *pageNoteStore) Locked(ctx context.Context, _ string, fn func(ctx context.Context) error) error {
	return inTx(ctx, s.db, fn)
}
