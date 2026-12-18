package storage

import (
	"context"
	"time"
)

// InstanceKey is a secret of the instance itself (the content hash key
// of encrypted objects, say), stored wrapped under the key provider: the
// store never holds it in clear.
type InstanceKey struct {
	// Name says what the key is for; one row per name.
	Name string
	// KeyID is the provider key Wrapped is wrapped under.
	KeyID string
	// Wrapped is the key as the provider wrapped it.
	Wrapped   []byte
	CreatedAt time.Time
	UpdatedAt time.Time
}

// InstanceKeyStore keeps the instance's wrapped secrets. It is an
// optional driver surface (InstanceKeysProvider), read and written
// through the unscoped driver only.
type InstanceKeyStore interface {
	// Get returns the key stored under name, or nil and no error when
	// there is none.
	Get(ctx context.Context, name string) (*InstanceKey, error)
	// Create stores k. A key already stored under k.Name is kept and
	// ErrAlreadyExists returned.
	Create(ctx context.Context, k InstanceKey) error
	// Rewrap replaces the wrapping of the key stored under k.Name with
	// k.KeyID and k.Wrapped, and sets its UpdatedAt; the creation time
	// stays. ErrNotFound when no key is stored under the name.
	Rewrap(ctx context.Context, k InstanceKey) error
}

// InstanceKeysProvider is a driver that keeps instance keys.
type InstanceKeysProvider interface {
	InstanceKeys() InstanceKeyStore
}
