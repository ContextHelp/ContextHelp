package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
)

const expiryBody = "Call bob@example.com about the architecture review, then file the notes."

// sealedExternalized is an encrypted object whose content is externalized:
// the ref is sealed with it, so metadata.blob_key alone names the blob.
func sealedExternalized(t *testing.T, svc *Service, id string) string {
	t.Helper()
	key := storeExternalized(t, svc, id, expiryBody)
	p, err := keys.NewMemory("k1")
	require.NoError(t, err)
	ctx := ownerCtx()
	obj, err := svc.Store(ctx).Objects().Get(ctx, id)
	require.NoError(t, err)
	require.NoError(t, EncryptObject(ctx, p, obj, "", nil))
	require.NoError(t, svc.Store(ctx).Objects().Update(ctx, obj))
	return key
}

// Content the sweep cannot read is never stamped as redacted: the object
// keeps its expiry and nothing is rewritten.
func TestSweepExpired_EncryptedContentIsNotStampedRedacted(t *testing.T) {
	svc, drv, bs := newEraseTestService(t)
	svc.Cfg.Storage.Blob.Threshold = 32
	ctx := ownerCtx()
	now := time.Now().UTC().Truncate(time.Second)
	key := sealedExternalized(t, svc, "sealed")
	expire(t, drv, "sealed", "emails", now)
	before, err := drv.Objects().Get(ctx, "sealed")
	require.NoError(t, err)
	blobs, err := bs.List(ctx, "")
	require.NoError(t, err)

	svc.AllowPartialExpiry()
	res, err := svc.SweepExpired(ctx, now, 100)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Errors)
	assert.Empty(t, res.RedactedIDs)

	got, err := drv.Objects().Get(ctx, "sealed")
	require.NoError(t, err)
	assert.NotNil(t, got.ExpiresAt, "the expiry is gone: it will not be retried")
	assert.NotContains(t, got.Metadata, storage.ExpiryRedactedAtMeta)
	assert.Equal(t, before.RawContent, got.RawContent)
	assert.True(t, got.OwnsBlob(key))
	after, err := bs.List(ctx, "")
	require.NoError(t, err)
	assert.Len(t, after, len(blobs))
}

// Clearing the content needs no reading of it: the blob only metadata
// names goes with it.
func TestSweepExpired_EncryptedContentClearedWithItsBlob(t *testing.T) {
	svc, drv, bs := newEraseTestService(t)
	svc.Cfg.Storage.Blob.Threshold = 32
	ctx := ownerCtx()
	now := time.Now().UTC().Truncate(time.Second)
	key := sealedExternalized(t, svc, "sealed")
	expire(t, drv, "sealed", "raw content, keep summary", now)

	svc.AllowPartialExpiry()
	res, err := svc.SweepExpired(ctx, now, 100)
	require.NoError(t, err)
	require.Equal(t, []string{"sealed"}, res.RedactedIDs)
	got, err := drv.Objects().Get(ctx, "sealed")
	require.NoError(t, err)
	assert.False(t, got.OwnsBlob(key))
	have, err := bs.Exists(ctx, key)
	require.NoError(t, err)
	assert.False(t, have, "the cleared content is still stored")
}

// A redaction of the metadata alone leaves sealed content readable.
func TestSweepExpired_MetadataScopeKeepsSealedContentBlob(t *testing.T) {
	svc, drv, bs := newEraseTestService(t)
	svc.Cfg.Storage.Blob.Threshold = 32
	ctx := ownerCtx()
	now := time.Now().UTC().Truncate(time.Second)
	key := sealedExternalized(t, svc, "sealed")
	expire(t, drv, "sealed", "metadata", now)

	svc.AllowPartialExpiry()
	res, err := svc.SweepExpired(ctx, now, 100)
	require.NoError(t, err)
	require.Equal(t, []string{"sealed"}, res.RedactedIDs)
	got, err := drv.Objects().Get(ctx, "sealed")
	require.NoError(t, err)
	assert.True(t, got.OwnsBlob(key), "the sealed content lost its blob")
	have, err := bs.Exists(ctx, key)
	require.NoError(t, err)
	assert.True(t, have)
}

// A row an earlier release redacted in place still names the blob of the
// content as it was: the next redaction of the content lets go of it.
func TestSweepExpired_OlderRedactedRowLetsGoOfItsBlob(t *testing.T) {
	for _, scope := range []string{"emails", "raw content, keep summary"} {
		t.Run(scope, func(t *testing.T) {
			svc, drv, bs := newEraseTestService(t)
			svc.Cfg.Storage.Blob.Threshold = 32
			ctx := ownerCtx()
			now := time.Now().UTC().Truncate(time.Second)
			key := storeExternalized(t, svc, "older", expiryBody)
			obj, err := drv.Objects().Get(ctx, "older")
			require.NoError(t, err)
			obj.RawContent, obj.TextContent = "redacted once", "redacted once"
			require.NoError(t, drv.Objects().Update(ctx, obj))
			expire(t, drv, "older", scope, now)

			svc.AllowPartialExpiry()
			res, err := svc.SweepExpired(ctx, now, 100)
			require.NoError(t, err)
			require.Equal(t, []string{"older"}, res.RedactedIDs)
			have, err := bs.Exists(ctx, key)
			require.NoError(t, err)
			assert.False(t, have, "the blob of the content as it was is still stored")
		})
	}
}

// faultyBlobs fails the calls it is told to.
type faultyBlobs struct {
	storage.BlobStore
	exists, delete bool
}

var errFault = errors.New("blob store fault")

func (b *faultyBlobs) Exists(ctx context.Context, key string) (bool, error) {
	if b.exists {
		return false, errFault
	}
	return b.BlobStore.Exists(ctx, key)
}

func (b *faultyBlobs) Delete(ctx context.Context, key string) error {
	if b.delete {
		return errFault
	}
	return b.BlobStore.Delete(ctx, key)
}

type faultyDriver struct {
	storage.StorageDriver
	blobs *faultyBlobs
}

func (d faultyDriver) Blobs() storage.BlobStore { return d.blobs }

// Once the redacted row is written it is not swept again: a store failure
// after that must not leave the old blob or the audit entry behind.
func TestSweepExpired_StoreFailureAfterTheWrite(t *testing.T) {
	for _, tc := range []string{"check of the new blob", "delete of the old blob"} {
		t.Run(tc, func(t *testing.T) {
			_, drv, bs := newEraseTestService(t)
			faults := &faultyBlobs{BlobStore: bs}
			wrapped := faultyDriver{StorageDriver: drv, blobs: faults}
			svc := New(wrapped, nil, nil, nil, "", nil)
			svc.Cfg.Storage.Blob.Threshold = 32
			ctx := ownerCtx()
			now := time.Now().UTC().Truncate(time.Second)
			key := storeExternalized(t, svc, "doc", expiryBody)
			expire(t, drv, "doc", "emails", now)
			faults.exists = tc == "check of the new blob"
			faults.delete = !faults.exists

			svc.AllowPartialExpiry()
			_, err := svc.SweepExpired(ctx, now, 100)
			require.NoError(t, err)
			entries, _, err := drv.AuditLog().List(ctx, storage.AuditFilter{ObjectID: "doc", EventType: "object.expiry_redacted"})
			require.NoError(t, err)
			assert.Len(t, entries, 1, "audit entry")

			faults.delete = false
			_, err = blob.Sweep(ctx, wrapped, blob.SweepOptions{Now: now.Add(2 * blob.DefaultSweepGrace)})
			require.NoError(t, err)
			have, err := bs.Exists(context.Background(), key)
			require.NoError(t, err)
			assert.False(t, have, "the unredacted blob is still stored")
		})
	}
}
