package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// InstanceKeyStore implements storage.InstanceKeyStore for Postgres.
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
	var k storage.InstanceKey
	err := s.db.QueryRowContext(ctx,
		`SELECT name, key_id, wrapped, created_at, updated_at FROM instance_keys WHERE name = $1`, name,
	).Scan(&k.Name, &k.KeyID, &k.Wrapped, &k.CreatedAt, &k.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("instance key %s: %w", name, err)
	}
	k.CreatedAt, k.UpdatedAt = k.CreatedAt.UTC(), k.UpdatedAt.UTC()
	return &k, nil
}

// Create inserts k, never over a stored key.
func (s *InstanceKeyStore) Create(ctx context.Context, k storage.InstanceKey) error {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO instance_keys (name, key_id, wrapped, created_at, updated_at) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (name) DO NOTHING`,
		k.Name, k.KeyID, k.Wrapped, k.CreatedAt.UTC(), k.UpdatedAt.UTC())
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
		`UPDATE instance_keys SET key_id = $1, wrapped = $2, updated_at = $3 WHERE name = $4`,
		k.KeyID, k.Wrapped, k.UpdatedAt.UTC(), k.Name)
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
