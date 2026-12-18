package cmd

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/keys/hashkey"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// storage rekey rewraps the content hash key of encrypted objects with
// the database key: under the key the rotation names, the hash key
// itself unchanged. With no hash key stored yet it writes nothing.
func TestRewrapHashKey_RotationKeepsHashKey(t *testing.T) {
	ctx := context.Background()
	drv := storageutil.NewTestDriver(t)
	kp, err := keys.NewMemory("k1")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := rewrapHashKey(ctx, drv, kp, "", &out); err != nil {
		t.Fatalf("rewrap with no hash key: %v", err)
	}
	if out.Len() != 0 {
		t.Errorf("rewrap with no hash key printed %q", out.String())
	}
	key, err := hashkey.New(drv, kp).Key(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := kp.Rotate("k2"); err != nil {
		t.Fatal(err)
	}
	if err := rewrapHashKey(ctx, drv, kp, "k2", &out); err != nil {
		t.Fatalf("rewrap: %v", err)
	}
	if !strings.Contains(out.String(), "content hash key") || !strings.Contains(out.String(), "k2") {
		t.Errorf("rewrap printed %q, want the content hash key under k2", out.String())
	}
	row, err := drv.(storage.InstanceKeysProvider).InstanceKeys().Get(ctx, hashkey.Name)
	if err != nil || row == nil || row.KeyID != "k2" {
		t.Fatalf("hash key after rewrap = %+v, %v; want wrapped under k2", row, err)
	}
	if err := kp.Retire("k1"); err != nil {
		t.Fatal(err)
	}
	after, err := hashkey.New(drv, kp).Key(ctx)
	if err != nil || !bytes.Equal(after, key) {
		t.Fatalf("hash key after rotation = changed %v, %v; want it unchanged", !bytes.Equal(after, key), err)
	}
}
