package postgres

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
	var n storage.PageNote
	err := conn(ctx, s.db).QueryRowContext(ctx,
		`SELECT page_key, note, sealed, version, updated_at FROM page_notes WHERE page_key = $1`, key,
	).Scan(&n.Key, &n.Note, &n.Sealed, &n.Version, &n.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("page note: %w", storage.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("get page note: %w", err)
	}
	n.UpdatedAt = n.UpdatedAt.UTC()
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
			if _, err := q.ExecContext(ctx, `DELETE FROM page_notes WHERE page_key = $1`, drop); err != nil {
				return fmt.Errorf("put page note: drop: %w", err)
			}
		}
		if _, err := q.ExecContext(ctx, `INSERT INTO page_notes (page_key, note, sealed, version, updated_at) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (page_key) DO UPDATE SET note = EXCLUDED.note, sealed = EXCLUDED.sealed, version = EXCLUDED.version, updated_at = EXCLUDED.updated_at`,
			n.Key, n.Note, n.Sealed, n.Version, n.UpdatedAt.UTC()); err != nil {
			return fmt.Errorf("put page note: %w", err)
		}
		return nil
	})
}

func (s *pageNoteStore) Delete(ctx context.Context, key string) error {
	if _, err := conn(ctx, s.db).ExecContext(ctx, `DELETE FROM page_notes WHERE page_key = $1`, key); err != nil {
		return fmt.Errorf("delete page note: %w", err)
	}
	return nil
}

func (s *pageNoteStore) HasSealed(ctx context.Context) (bool, error) {
	var has bool
	if err := conn(ctx, s.db).QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM page_notes WHERE sealed = TRUE)`).Scan(&has); err != nil {
		return false, fmt.Errorf("page notes: sealed: %w", err)
	}
	return has, nil
}

// pageNoteLockClass is the first key of the two-key transaction
// advisory lock Locked takes per page; the second key hashes the page.
// Arbitrary but stable: "pnot" in ASCII.
const pageNoteLockClass int32 = 0x706e6f74

// Locked runs fn in one transaction that first takes an advisory lock on
// page: under READ COMMITTED a row lock does not cover a note not yet
// stored, so callers of one page queue on the page instead, and each
// sees every write committed before it took the lock.
func (s *pageNoteStore) Locked(ctx context.Context, page string, fn func(ctx context.Context) error) error {
	return inTx(ctx, s.db, func(ctx context.Context) error {
		if _, err := conn(ctx, s.db).ExecContext(ctx, `SELECT pg_advisory_xact_lock($1::integer, hashtext($2::text))`, pageNoteLockClass, page); err != nil {
			return fmt.Errorf("lock page note: %w", err)
		}
		return fn(ctx)
	})
}
