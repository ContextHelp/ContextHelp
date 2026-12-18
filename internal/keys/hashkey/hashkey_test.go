package hashkey_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/keys/hashkey"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

func instanceKeys(t *testing.T, drv storage.StorageDriver) storage.InstanceKeyStore {
	t.Helper()
	p, ok := drv.(storage.InstanceKeysProvider)
	if !ok {
		t.Fatalf("driver %T keeps no instance keys", drv)
	}
	return p.InstanceKeys()
}

// The first Key generates one 32-byte key and stores it wrapped under
// the provider's current key, never in clear; every later Key, from any
// keyer on the store, returns the same key.
func TestKey_GeneratedOnceStoredWrapped(t *testing.T) {
	ctx := context.Background()
	drv := storageutil.NewTestDriver(t)
	kp, err := keys.NewMemory("k1")
	if err != nil {
		t.Fatal(err)
	}
	key, err := hashkey.New(drv, kp).Key(ctx)
	if err != nil {
		t.Fatalf("Key: %v", err)
	}
	if len(key) != keys.MaterialSize {
		t.Fatalf("key length = %d, want %d", len(key), keys.MaterialSize)
	}
	row, err := instanceKeys(t, drv).Get(ctx, hashkey.Name)
	if err != nil || row == nil {
		t.Fatalf("stored hash key = %v, %v", row, err)
	}
	if row.KeyID != "k1" {
		t.Errorf("hash key wrapped under %q, want the current key k1", row.KeyID)
	}
	if bytes.Contains(row.Wrapped, key) {
		t.Fatal("hash key stored in clear")
	}
	again, err := hashkey.New(drv, kp).Key(ctx)
	if err != nil {
		t.Fatalf("Key (second keyer): %v", err)
	}
	if !bytes.Equal(again, key) {
		t.Fatal("a second keyer got another hash key")
	}
}

// Rotating the encryption key rewraps the hash key under the new key:
// the hash key itself never changes, and it still opens once the old
// key is retired.
func TestRewrap_RotationKeepsHashKey(t *testing.T) {
	ctx := context.Background()
	drv := storageutil.NewTestDriver(t)
	kp, err := keys.NewMemory("k1")
	if err != nil {
		t.Fatal(err)
	}
	key, err := hashkey.New(drv, kp).Key(ctx)
	if err != nil {
		t.Fatalf("Key: %v", err)
	}
	if _, err := kp.Rotate("k2"); err != nil {
		t.Fatal(err)
	}
	usedID, ok, err := hashkey.Rewrap(ctx, drv, kp, "", time.Now())
	if err != nil || !ok {
		t.Fatalf("Rewrap = %q, %v, %v", usedID, ok, err)
	}
	if usedID != "k2" {
		t.Errorf("rewrapped under %q, want k2", usedID)
	}
	row, err := instanceKeys(t, drv).Get(ctx, hashkey.Name)
	if err != nil || row == nil || row.KeyID != "k2" {
		t.Fatalf("stored hash key after rewrap = %+v, %v; want wrapped under k2", row, err)
	}
	if err := kp.Retire("k1"); err != nil {
		t.Fatal(err)
	}
	after, err := hashkey.New(drv, kp).Key(ctx)
	if err != nil {
		t.Fatalf("Key after retiring k1: %v", err)
	}
	if !bytes.Equal(after, key) {
		t.Fatal("rotation changed the hash key")
	}
}

// Rewrap with no hash key stored yet stores none and reports so.
func TestRewrap_NoKeyStored(t *testing.T) {
	ctx := context.Background()
	drv := storageutil.NewTestDriver(t)
	kp, err := keys.NewMemory("k1")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := hashkey.Rewrap(ctx, drv, kp, "", time.Now()); err != nil || ok {
		t.Fatalf("Rewrap(no key) = ok %v, %v; want false, nil", ok, err)
	}
	if row, err := instanceKeys(t, drv).Get(ctx, hashkey.Name); err != nil || row != nil {
		t.Fatalf("Rewrap stored a hash key: %+v, %v", row, err)
	}
}

// A key provider that cannot open the stored hash key fails closed: Key
// returns the provider's error, never a fresh key in its place, and
// tries again on the next call.
func TestKey_UnwrapFailureFailsClosed(t *testing.T) {
	ctx := context.Background()
	drv := storageutil.NewTestDriver(t)
	kp, err := keys.NewMemory("k1")
	if err != nil {
		t.Fatal(err)
	}
	key, err := hashkey.New(drv, kp).Key(ctx)
	if err != nil {
		t.Fatalf("Key: %v", err)
	}
	k := hashkey.New(drv, kp)
	kp.SetDown(true)
	if got, err := k.Key(ctx); err == nil || !errors.Is(err, keys.ErrUnavailable) {
		t.Fatalf("Key with the provider down = %x, %v; want ErrUnavailable", got, err)
	}
	kp.SetDown(false)
	got, err := k.Key(ctx)
	if err != nil {
		t.Fatalf("Key once the provider is back: %v", err)
	}
	if !bytes.Equal(got, key) {
		t.Fatal("Key replaced the stored hash key")
	}
}

// A store that keeps no instance keys has no hash key: Key refuses.
func TestKey_StoreWithoutInstanceKeys(t *testing.T) {
	kp, err := keys.NewMemory("k1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hashkey.New(nil, kp).Key(context.Background()); !errors.Is(err, keys.ErrUnavailable) {
		t.Fatalf("Key on no store = %v, want ErrUnavailable", err)
	}
}
