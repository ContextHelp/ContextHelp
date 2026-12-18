package service

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// sealedBinary is binary content (a NUL and invalid UTF-8): it cannot
// live in the row and is always externalized.
const sealedBinary = "\x89PNG\r\n\x1a\n\x00\xff\xfeledger scan"

// assertNoPlainBlobKey checks that obj, sealed binary content, names no
// blob by the plain SHA-256 of its bytes, and that the store holds none
// under it.
func assertNoPlainBlobKey(t *testing.T, e *sealedEnv, obj *storage.KnowledgeObject) {
	t.Helper()
	plain := blob.OriginalKey(sealedBinary)
	require.True(t, obj.Encrypted, "fixture: the object is encrypted")
	blobKey, _ := obj.Metadata[blob.MetaBlobKey].(string)
	require.NotEmpty(t, blobKey, "fixture: the content was externalized")
	assert.NotEqual(t, plain, blobKey, "metadata.blob_key is the plain hash of the content")
	assert.Equal(t, blob.SealedOriginalKey(e.hashKey(t), sealedBinary), blobKey)
	assert.NotEqual(t, plain, obj.Metadata[blob.MetaOriginalBlobKey], "original_blob_key is the plain hash of the content")
	assert.False(t, strings.Contains(obj.RawContent, plain), "raw_content names the plain hash")
	if orig, ok := blob.OriginalOf(obj); ok {
		assert.NotEqual(t, plain, orig.Key, "the original's blob key is the plain hash of the content")
		assert.NotEqual(t, plain, orig.SHA256, "the original records the plain SHA-256 of the content")
	}
	has, err := e.drv.Blobs().Exists(context.Background(), plain)
	require.NoError(t, err)
	assert.False(t, has, "a blob is stored under the plain hash of the content")
}

// RunSealedBinaryBlobKey pins the blob key of sealed binary content on
// drv's backend: never the plain SHA-256 of its bytes, whether a raw
// capture stores it at once or a job's pipeline runs over it (original
// and externalized content alike).
func RunSealedBinaryBlobKey(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	t.Run("raw capture", func(t *testing.T) {
		e := newSealedEnv(t, newDriver(t), config.Config{})
		req := sealedRaw()
		req.Content = sealedBinary
		assertNoPlainBlobKey(t, e, e.object(t, e.rawCapture(ownerCtx(), t, req)))
	})
	t.Run("job", func(t *testing.T) {
		e := newSealedEnv(t, newDriver(t), config.Config{})
		assertNoPlainBlobKey(t, e, e.object(t, e.capture(t, AnalyzeRequest{Content: sealedBinary, Encrypt: true})))
	})
}

func TestSealedBinaryBlobKey_SQLite(t *testing.T) {
	RunSealedBinaryBlobKey(t, storageutil.NewTestDriver)
}
