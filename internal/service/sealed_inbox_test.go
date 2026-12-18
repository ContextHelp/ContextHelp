package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/keys/hashkey"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// sealedInbox is an encrypted inbox capture of sealedText from
// sealedSource.
func sealedInbox() InboxCaptureRequest {
	return InboxCaptureRequest{Content: sealedText, Source: sealedSource, Encrypt: true}
}

// RunSealedInboxContentHash pins the content hash of an encrypted inbox
// capture on drv's backend, as RunSealedRawContentHash pins a raw
// capture's: the keyed hash of its plaintext, never a plain one; no key
// refuses the capture with nothing stored; a keyed hash an encrypted
// twin holds is not taken, and the twin is recorded. A plaintext inbox
// capture keeps its plain hash.
func RunSealedInboxContentHash(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	sum := sha256.Sum256([]byte(sealedText))
	plainInbox := hex.EncodeToString(sum[:])
	plain := storageutil.ContentHash(sealedText, sealedSource)

	t.Run("keyed hash stored", func(t *testing.T) {
		e := newSealedEnv(t, newDriver(t), config.Config{})
		got, err := e.svc.CaptureToInbox(ownerCtx(), sealedInbox())
		require.NoError(t, err)
		obj := e.object(t, got.ID)
		require.True(t, obj.Encrypted, "fixture: the object is encrypted")
		assert.NotEqual(t, plainInbox, obj.ContentHash, "an encrypted inbox capture stores the plain hash of its plaintext")
		assert.NotEqual(t, plain, obj.ContentHash)
		assert.Equal(t, storageutil.KeyedContentHash(e.hashKey(t), sealedText, sealedSource), obj.ContentHash)
	})

	t.Run("no hash key: refused, nothing stored", func(t *testing.T) {
		e := newSealedEnv(t, newDriver(t), config.Config{})
		ks := e.drv.(storage.InstanceKeysProvider).InstanceKeys()
		now := time.Now().UTC()
		require.NoError(t, ks.Create(context.Background(), storage.InstanceKey{Name: hashkey.Name, KeyID: "retired", Wrapped: []byte("wrapped"), CreatedAt: now, UpdatedAt: now}))
		_, err := e.svc.CaptureToInbox(ownerCtx(), sealedInbox())
		require.Error(t, err, "the inbox capture was stored without its hash key")
		objs, _, err := e.drv.Objects().List(ownerCtx(), storage.ObjectFilter{Status: storage.ObjectStatusAll})
		require.NoError(t, err)
		assert.Empty(t, objs, "an object was stored without its hash key")
	})

	t.Run("encrypted twin", func(t *testing.T) {
		e := newSealedEnv(t, newDriver(t), config.Config{})
		first, err := e.svc.CaptureToInbox(ownerCtx(), sealedInbox())
		require.NoError(t, err)
		second, err := e.svc.CaptureToInbox(ownerCtx(), sealedInbox())
		require.NoError(t, err)
		require.NotEqual(t, first.ID, second.ID)
		got := e.object(t, second.ID)
		assert.True(t, got.Encrypted)
		assert.Empty(t, got.ContentHash, "a hash the twin holds is not taken")
		assert.Equal(t, first.ID, got.Metadata[metaDuplicateOf], "the visible twin is recorded")
	})

	t.Run("plaintext keeps its plain hash", func(t *testing.T) {
		e := newSealedEnv(t, newDriver(t), config.Config{})
		req := sealedInbox()
		req.Encrypt = false
		got, err := e.svc.CaptureToInbox(ownerCtx(), req)
		require.NoError(t, err)
		assert.Equal(t, plainInbox, e.object(t, got.ID).ContentHash)
	})
}

func TestSealedInboxContentHash_SQLite(t *testing.T) {
	RunSealedInboxContentHash(t, storageutil.NewTestDriver)
}
