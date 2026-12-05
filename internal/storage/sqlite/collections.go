package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/rowscan"
)

// collectionStore implements storage.CollectionStore for SQLite.
type collectionStore struct {
	db *sql.DB
}

var _ storage.CollectionStore = (*collectionStore)(nil)

const collectionColumns = `id, profile_id, kind, name, medium, feed_id, settings, created_at, updated_at`

func fmtTS(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func parseTS(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

func (s *collectionStore) Create(ctx context.Context, c *storage.Collection) error {
	if err := prepareCollection(c); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := insertCollection(ctx, tx, c); err != nil {
		return err
	}
	return tx.Commit()
}

// CreateFeedCollection inserts a feed collection if its feed still exists.
// The transaction holds SQLite's write lock from its start, so the feed
// cannot be deleted between the check and the insert.
func (s *collectionStore) CreateFeedCollection(ctx context.Context, c *storage.Collection) error {
	if c.Kind != storage.CollectionKindFeed {
		return fmt.Errorf("%w: CreateFeedCollection takes a feed collection, not %q", storage.ErrInvalidCollection, c.Kind)
	}
	if err := prepareCollection(c); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var one int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM feeds WHERE id = ?`, c.FeedID).Scan(&one); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("feed %q: %w", c.FeedID, storage.ErrNotFound)
		}
		return err
	}
	if err := insertCollection(ctx, tx, c); err != nil {
		return err
	}
	return tx.Commit()
}

func prepareCollection(c *storage.Collection) error {
	if err := c.ValidateKind(); err != nil {
		return err
	}
	if err := c.ValidateMedium(); err != nil {
		return err
	}
	if c.Medium == "" {
		c.Medium = storage.DefaultCollectionMedium
	}
	now := time.Now().UTC()
	c.CreatedAt, c.UpdatedAt = now, now
	return nil
}

func insertCollection(ctx context.Context, tx *sql.Tx, c *storage.Collection) error {
	now := c.CreatedAt
	var feedID any
	if c.FeedID != "" {
		feedID = c.FeedID
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO collections (`+collectionColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.ProfileID, c.Kind, c.Name, c.Medium, feedID, c.Settings.JSON(), fmtTS(now), fmtTS(now))
	if err != nil {
		if sentinel := constraintErr(err); sentinel != nil {
			return fmt.Errorf("create collection %q: %w", c.ID, storage.ErrAlreadyExists)
		}
		return fmt.Errorf("create collection: %w", err)
	}
	return nil
}

func (s *collectionStore) Get(ctx context.Context, id string) (*storage.Collection, error) {
	return s.one(ctx, `WHERE id = ?`, id)
}

func (s *collectionStore) GetByFeed(ctx context.Context, feedID string) (*storage.Collection, error) {
	return s.one(ctx, `WHERE feed_id = ?`, feedID)
}

func (s *collectionStore) one(ctx context.Context, where string, arg any) (*storage.Collection, error) {
	c, err := scanCollection(s.db.QueryRowContext(ctx, `SELECT `+collectionColumns+` FROM collections `+where, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("collection %v: %w", arg, storage.ErrNotFound)
	}
	return c, err
}

func (s *collectionStore) List(ctx context.Context, f storage.CollectionFilter) ([]*storage.Collection, error) {
	query := `SELECT ` + collectionColumns + ` FROM collections`
	var conds []string
	var args []any
	if f.ProfileID != "" {
		conds = append(conds, "profile_id = ?")
		args = append(args, f.ProfileID)
	}
	if f.Kind != "" {
		conds = append(conds, "kind = ?")
		args = append(args, f.Kind)
	}
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += ` ORDER BY created_at DESC, id`
	if f.Limit > 0 {
		query += fmt.Sprintf(` LIMIT %d OFFSET %d`, f.Limit, f.Offset) // #nosec G202 -- integer values
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return rowscan.AllScanner(rows, scanCollection)
}

func (s *collectionStore) UpdateSettings(ctx context.Context, id string, set storage.CollectionSettings) error {
	res, err := s.db.ExecContext(ctx, `UPDATE collections SET settings = ?, updated_at = ? WHERE id = ?`,
		set.JSON(), fmtTS(time.Now()), id)
	if err != nil {
		return fmt.Errorf("update collection settings: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("collection %q: %w", id, storage.ErrNotFound)
	}
	return nil
}

func (s *collectionStore) PatchSettings(ctx context.Context, id string, p storage.CollectionSettingsPatch) (storage.CollectionSettings, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return storage.CollectionSettings{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var raw string
	if err := tx.QueryRowContext(ctx, `SELECT settings FROM collections WHERE id = ?`, id).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return storage.CollectionSettings{}, fmt.Errorf("collection %q: %w", id, storage.ErrNotFound)
		}
		return storage.CollectionSettings{}, err
	}
	cur, err := storage.ParseCollectionSettings([]byte(raw))
	if err != nil {
		return storage.CollectionSettings{}, fmt.Errorf("collection %s: %w", id, err)
	}
	merged := p.Apply(cur)
	if _, err := tx.ExecContext(ctx, `UPDATE collections SET settings = ?, updated_at = ? WHERE id = ?`,
		merged.JSON(), fmtTS(time.Now()), id); err != nil {
		return storage.CollectionSettings{}, fmt.Errorf("patch collection settings: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return storage.CollectionSettings{}, err
	}
	return merged, nil
}

func (s *collectionStore) Delete(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM collections WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete collection: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("collection %q: %w", id, storage.ErrNotFound)
	}
	return nil
}

func scanCollection(row rowscan.Scanner) (*storage.Collection, error) {
	var c storage.Collection
	var feedID sql.NullString
	var settings, created, updated string
	if err := row.Scan(&c.ID, &c.ProfileID, &c.Kind, &c.Name, &c.Medium, &feedID, &settings, &created, &updated); err != nil {
		return nil, err
	}
	var err error
	if c.Settings, err = storage.ParseCollectionSettings([]byte(settings)); err != nil {
		return nil, fmt.Errorf("collection %s: %w", c.ID, err)
	}
	c.FeedID = feedID.String
	c.CreatedAt, c.UpdatedAt = parseTS(created), parseTS(updated)
	return &c, nil
}

// AddItem links an object to a collection. The insert skips a row that
// conflicts (ON CONFLICT DO NOTHING), so two adds of one item at once
// cannot surface a constraint error: the second finds the row and reports
// "not added".
func (s *collectionStore) AddItem(ctx context.Context, it *storage.CollectionItem) (bool, error) {
	if it.CollectionID == "" || it.ObjectID == "" || it.ItemKey == "" {
		return false, fmt.Errorf("%w: an item needs a collection, an object and a key", storage.ErrInvalidCollection)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if it.Position <= 0 {
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(position), 0) + 1 FROM collection_items WHERE collection_id = ?`,
			it.CollectionID).Scan(&it.Position); err != nil {
			return false, err
		}
	}
	it.AddedAt = time.Now().UTC()
	home := 0
	if it.Home {
		home = 1
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO collection_items (collection_id, object_id, item_key, home, position, added_at) VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT DO NOTHING`,
		it.CollectionID, it.ObjectID, it.ItemKey, home, it.Position, fmtTS(it.AddedAt))
	if err != nil {
		if sentinel := constraintErr(err); sentinel != nil {
			return false, fmt.Errorf("add item %q to %s: %w", it.ItemKey, it.CollectionID, sentinel)
		}
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		return true, tx.Commit()
	}
	// Something is there: the same object under the key is a no-op, any
	// other row in the way (another object under the key, or this object
	// under another key) is a refusal.
	var have string
	err = tx.QueryRowContext(ctx, `SELECT object_id FROM collection_items WHERE collection_id = ? AND item_key = ?`,
		it.CollectionID, it.ItemKey).Scan(&have)
	switch {
	case err == nil && have == it.ObjectID:
		return false, nil
	case err == nil || errors.Is(err, sql.ErrNoRows):
		return false, fmt.Errorf("item key %q of collection %s conflicts with another row: %w", it.ItemKey, it.CollectionID, storage.ErrAlreadyExists)
	}
	return false, err
}

func (s *collectionStore) RemoveItem(ctx context.Context, collectionID, itemKey string) (string, error) {
	var objectID string
	err := s.db.QueryRowContext(ctx, `DELETE FROM collection_items WHERE collection_id = ? AND item_key = ? RETURNING object_id`, collectionID, itemKey).Scan(&objectID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("item %q of collection %s: %w", itemKey, collectionID, storage.ErrNotFound)
	}
	if err != nil {
		return "", fmt.Errorf("remove item: %w", err)
	}
	return objectID, nil
}

func (s *collectionStore) ListItems(ctx context.Context, collectionID string, limit, offset int) ([]*storage.CollectionItem, error) {
	query := `SELECT collection_id, object_id, item_key, home, position, added_at FROM collection_items
		WHERE collection_id = ? ORDER BY position, object_id`
	if limit > 0 {
		query += fmt.Sprintf(` LIMIT %d OFFSET %d`, limit, offset) // #nosec G202 -- integer values
	}
	rows, err := s.db.QueryContext(ctx, query, collectionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return rowscan.All(rows, func(r *sql.Rows) (*storage.CollectionItem, error) {
		var it storage.CollectionItem
		var home int
		var added string
		if err := r.Scan(&it.CollectionID, &it.ObjectID, &it.ItemKey, &home, &it.Position, &added); err != nil {
			return nil, err
		}
		it.Home, it.AddedAt = home != 0, parseTS(added)
		return &it, nil
	})
}
