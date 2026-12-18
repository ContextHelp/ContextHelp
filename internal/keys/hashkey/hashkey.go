// Package hashkey keeps the instance's content hash key: the HMAC key
// an encrypted object's content hash is taken with, so the stored hash
// says nothing about the plaintext to a reader of the database.
//
// There is one random 32-byte key per instance. It is stored wrapped
// under the key provider's current key (storage.InstanceKeyStore, under
// Name) and unwrapped on first use. Rotating the encryption key rewraps
// it (Rewrap); the key itself never changes, so encrypted duplicates
// keep merging across a rotation. Fail closed: when the provider or the
// store cannot give the key, callers get an error and never a plain
// hash in its place.
package hashkey

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Name is the instance key row the content hash key is stored under.
const Name = "content_hash"

// aad binds the wrapped key to its row.
func aad() []byte { return []byte("instance-key:" + Name) }

// Keyer hands out the instance's content hash key, unwrapping it once
// and keeping it in memory. A failure is not kept: the next call tries
// again.
type Keyer struct {
	store storage.InstanceKeyStore
	kp    keys.Provider
	now   func() time.Time

	mu  sync.Mutex
	key []byte
}

// New is a keyer over drv's instance keys (none when drv keeps none or
// is nil) and kp.
func New(drv storage.StorageDriver, kp keys.Provider) *Keyer {
	return &Keyer{store: instanceKeys(drv), kp: kp, now: time.Now}
}

func instanceKeys(drv storage.StorageDriver) storage.InstanceKeyStore {
	if p, ok := drv.(storage.InstanceKeysProvider); ok {
		return p.InstanceKeys()
	}
	return nil
}

// Key returns the content hash key: the stored one, unwrapped, or, when
// none is stored, a new random key stored wrapped under the provider's
// current key. Two keyers racing to create it settle on the one stored
// first.
func (k *Keyer) Key(ctx context.Context) ([]byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.key != nil {
		return k.key, nil
	}
	if k.store == nil || k.kp == nil {
		return nil, fmt.Errorf("content hash key: %w", keys.ErrUnavailable)
	}
	key, err := k.load(ctx)
	if err != nil {
		return nil, err
	}
	if key == nil {
		if key, err = k.create(ctx); err != nil {
			return nil, err
		}
	}
	k.key = key
	return key, nil
}

func (k *Keyer) load(ctx context.Context) ([]byte, error) {
	row, err := k.store.Get(ctx, Name)
	if err != nil {
		return nil, fmt.Errorf("content hash key: %w", err)
	}
	if row == nil {
		return nil, nil
	}
	key, err := k.kp.Unwrap(ctx, row.KeyID, row.Wrapped, aad())
	if err != nil {
		return nil, fmt.Errorf("content hash key: unwrap: %w", err)
	}
	if len(key) != keys.MaterialSize {
		return nil, fmt.Errorf("content hash key: length %d: %w", len(key), keys.ErrUnwrap)
	}
	return key, nil
}

func (k *Keyer) create(ctx context.Context) ([]byte, error) {
	key := make([]byte, keys.MaterialSize)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("content hash key: generate: %w", err)
	}
	wrapped, usedID, err := k.kp.Wrap(ctx, "", key, aad())
	if err != nil {
		return nil, fmt.Errorf("content hash key: wrap: %w", err)
	}
	now := k.now().UTC()
	err = k.store.Create(ctx, storage.InstanceKey{Name: Name, KeyID: usedID, Wrapped: wrapped, CreatedAt: now, UpdatedAt: now})
	if errors.Is(err, storage.ErrAlreadyExists) {
		// Another process stored one first: that one is the key.
		stored, lerr := k.load(ctx)
		if lerr != nil {
			return nil, lerr
		}
		if stored == nil {
			return nil, fmt.Errorf("content hash key: %w", keys.ErrUnavailable)
		}
		return stored, nil
	}
	if err != nil {
		return nil, fmt.Errorf("content hash key: store: %w", err)
	}
	return key, nil
}

// Rewrap rewraps the stored content hash key under toKeyID ("" is the
// provider's current key), at now. The key itself is unchanged. It
// returns the key id the hash key is wrapped under now, and false with
// nothing written when no hash key is stored yet.
func Rewrap(ctx context.Context, drv storage.StorageDriver, kp keys.Provider, toKeyID string, now time.Time) (string, bool, error) {
	store := instanceKeys(drv)
	if store == nil || kp == nil {
		return "", false, fmt.Errorf("rewrap content hash key: %w", keys.ErrUnavailable)
	}
	row, err := store.Get(ctx, Name)
	if err != nil {
		return "", false, fmt.Errorf("rewrap content hash key: %w", err)
	}
	if row == nil {
		return "", false, nil
	}
	wrapped, usedID, err := kp.Rewrap(ctx, row.KeyID, row.Wrapped, aad(), toKeyID)
	if err != nil {
		return "", false, fmt.Errorf("rewrap content hash key: %w", err)
	}
	row.KeyID, row.Wrapped, row.UpdatedAt = usedID, wrapped, now.UTC()
	if err := store.Rewrap(ctx, *row); err != nil {
		return "", false, fmt.Errorf("rewrap content hash key: %w", err)
	}
	return usedID, true, nil
}
