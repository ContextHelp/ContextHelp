package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// InstanceKeyStore implements storage.InstanceKeyStore for SQLite.
type InstanceKeyStore struct {
	db *sql.DB
}

var _ storage.InstanceKeyStore = (*InstanceKeyStore)(nil)

// InstanceKeys is the driver's instance key store.
func (d *Driver) InstanceKeys() storage.InstanceKeyStore {
	return &InstanceKeyStore{db: d.db}
}

// Get reads the key stored under name.
func (s *InstanceKeyStore) Get(ctx context.Context, name string) (*storage.InstanceKey, error) {
	var (
		k                storage.InstanceKey
		created, updated string
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT name, key_id, wrapped, created_at, updated_at FROM instance_keys WHERE name = ?`, name,
	).Scan(&k.Name, &k.KeyID, &k.Wrapped, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("instance key %s: %w", name, err)
	}
	if k.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
		return nil, fmt.Errorf("instance key %s: created_at: %w", name, err)
	}
	if k.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated); err != nil {
		return nil, fmt.Errorf("instance key %s: updated_at: %w", name, err)
	}
	return &k, nil
}

// Create inserts k, never over a stored key.
func (s *InstanceKeyStore) Create(ctx context.Context, k storage.InstanceKey) error {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO instance_keys (name, key_id, wrapped, created_at, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (name) DO NOTHING`,
		k.Name, k.KeyID, k.Wrapped, k.CreatedAt.UTC().Format(time.RFC3339Nano), k.UpdatedAt.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("instance key %s: create: %w", k.Name, err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("instance key %s: create: %w", k.Name, err)
	} else if n == 0 {
		return fmt.Errorf("instance key %s: %w", k.Name, storage.ErrAlreadyExists)
	}
	return nil
}

// Rewrap replaces the wrapping of the key stored under k.Name.
func (s *InstanceKeyStore) Rewrap(ctx context.Context, k storage.InstanceKey) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE instance_keys SET key_id = ?, wrapped = ?, updated_at = ? WHERE name = ?`,
		k.KeyID, k.Wrapped, k.UpdatedAt.UTC().Format(time.RFC3339Nano), k.Name)
	if err != nil {
		return fmt.Errorf("instance key %s: rewrap: %w", k.Name, err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("instance key %s: rewrap: %w", k.Name, err)
	} else if n == 0 {
		return fmt.Errorf("instance key %s: %w", k.Name, storage.ErrNotFound)
	}
	return nil
}
