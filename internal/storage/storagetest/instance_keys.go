package storagetest

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// InstanceKeysConformance pins the instance key store: a missing name
// reads as nil and no error; Create stores the wrapped bytes as given
// and never replaces a stored key; Rewrap replaces the wrapping and key
// id of a stored key only, keeps its creation time, and refuses a name
// with no key.
func InstanceKeysConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	p, ok := drv.(storage.InstanceKeysProvider)
	if !ok {
		t.Fatalf("driver %T has no InstanceKeys()", drv)
	}
	ks := p.InstanceKeys()
	ctx := context.Background()
	at := fixtureTime()

	if got, err := ks.Get(ctx, "content_hash"); err != nil || got != nil {
		t.Fatalf("Get(missing) = %v, %v; want nil, nil", got, err)
	}
	first := storage.InstanceKey{Name: "content_hash", KeyID: "k1", Wrapped: []byte{0, 1, 2, 0xff}, CreatedAt: at, UpdatedAt: at}
	if err := ks.Create(ctx, first); err != nil {
		t.Fatalf("Create: %v", err)
	}
	second := first
	second.KeyID, second.Wrapped = "k9", []byte("other")
	if err := ks.Create(ctx, second); !errors.Is(err, storage.ErrAlreadyExists) {
		t.Fatalf("Create(taken name) = %v, want ErrAlreadyExists", err)
	}
	assertInstanceKey(t, ks, first)

	rewrapped := first
	rewrapped.KeyID, rewrapped.Wrapped = "k2", []byte("rewrapped")
	rewrapped.CreatedAt, rewrapped.UpdatedAt = at.Add(time.Hour), at.Add(time.Hour)
	if err := ks.Rewrap(ctx, rewrapped); err != nil {
		t.Fatalf("Rewrap: %v", err)
	}
	rewrapped.CreatedAt = first.CreatedAt
	assertInstanceKey(t, ks, rewrapped)

	if err := ks.Rewrap(ctx, storage.InstanceKey{Name: "missing", KeyID: "k2", Wrapped: []byte("x"), UpdatedAt: at}); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Rewrap(missing) = %v, want ErrNotFound", err)
	}
	if got, err := ks.Get(ctx, "missing"); err != nil || got != nil {
		t.Fatalf("Rewrap(missing) stored a key: %v, %v", got, err)
	}
}

func assertInstanceKey(t *testing.T, ks storage.InstanceKeyStore, want storage.InstanceKey) {
	t.Helper()
	got, err := ks.Get(context.Background(), want.Name)
	if err != nil || got == nil {
		t.Fatalf("Get(%s) = %v, %v", want.Name, got, err)
	}
	if got.KeyID != want.KeyID || !bytes.Equal(got.Wrapped, want.Wrapped) {
		t.Errorf("Get(%s) = key %q wrapped %x, want key %q wrapped %x", want.Name, got.KeyID, got.Wrapped, want.KeyID, want.Wrapped)
	}
	if !got.CreatedAt.Equal(want.CreatedAt) || !got.UpdatedAt.Equal(want.UpdatedAt) {
		t.Errorf("Get(%s) times = %v / %v, want %v / %v", want.Name, got.CreatedAt, got.UpdatedAt, want.CreatedAt, want.UpdatedAt)
	}
}
