//go:build integration

package postgres_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blobref"
	pgdrv "github.com/ideacrafterslabs/ctxt/internal/storage/postgres"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// A row written before blob_keys whose columns are encrypted names its
// blobs only inside the sealed columns: they are opened to count its
// references, so neither a sweep nor a delete takes them.
func TestPostgres_EncryptedOlderRowsHoldTheirBlobs(t *testing.T) {
	drv := freshEncryptedDriver(t)
	ctx := context.Background()
	objs := drv.Objects()
	content, original, orphan := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	for _, key := range []string{content, original, orphan} {
		require.NoError(t, drv.Blobs().Put(ctx, key, strings.NewReader("blob "+key), storage.BlobMeta{}))
	}
	now := time.Now().UTC()
	older := &storage.KnowledgeObject{ID: "older", Type: "note", RawContent: blobref.For(content),
		Metadata: map[string]any{"blob_key": content, "original_blob_key": original},
		Graph: &storage.ObjectGraph{Nodes: []storage.GraphNode{{
			ID: storage.NewNodeID("older", storage.NodeTypeArtifact, 0), NodeType: storage.NodeTypeArtifact,
			Metadata: map[string]any{"blob_key": original},
		}}},
		CreatedAt: now, UpdatedAt: now}
	require.NoError(t, objs.Create(ctx, older))
	newer := &storage.KnowledgeObject{ID: "newer", Type: "note", RawContent: blobref.For(content),
		Metadata: map[string]any{"blob_key": content}, CreatedAt: now, UpdatedAt: now}
	newer.RecordBlobKey(content)
	require.NoError(t, objs.Create(ctx, newer))
	_, err := drv.DB().ExecContext(ctx, `UPDATE objects SET blob_keys = NULL WHERE id = 'older'`)
	require.NoError(t, err)

	count := func(key string, want int) {
		t.Helper()
		n, err := objs.CountBlobRefs(ctx, key)
		require.NoError(t, err)
		assert.Equal(t, want, n, "references to %s", key[:1])
	}
	count(content, 2)
	count(original, 1)
	count(orphan, 0)

	res, err := blob.Sweep(ctx, drv, blob.SweepOptions{Now: now.Add(2 * blob.DefaultSweepGrace)})
	require.NoError(t, err)
	assert.Equal(t, []string{orphan}, res.Deleted)

	_, err = blob.DeleteObjectWithOptions(ctx, drv, "newer", blob.DeleteOptions{Immediate: true})
	require.NoError(t, err)
	count(content, 1)
	have, err := drv.Blobs().Exists(ctx, content)
	require.NoError(t, err)
	assert.True(t, have, "the older row's content was deleted")

	// A row rewritten since it was last opened is opened again.
	_, err = drv.DB().ExecContext(ctx, `UPDATE objects SET raw_content = 'gone', metadata = '{}' WHERE id = 'older'`)
	require.NoError(t, err)
	count(content, 0)
}

// Key rotation rewrites every sealed column: a row keeps the blob keys it
// records, and an older row is opened again under the new key.
func TestPostgres_KeyRotationKeepsBlobKeys(t *testing.T) {
	dsn, _ := freshDatabaseDSN(t)
	p, err := keys.NewMemory("k1")
	require.NoError(t, err)
	drv, err := pgdrv.New(dsn, storageutil.NewTestBlobStore(t), pgdrv.WithEncryption(pgdrv.EncryptionConfig{
		ColumnEncryption: config.ColumnEncryptionAll, FTSOnEncrypted: config.FTSOnEncryptedOmit, KeyProvider: p,
	}))
	require.NoError(t, err)
	ctx := context.Background()
	t.Cleanup(func() { _ = drv.Close(ctx) })
	require.NoError(t, drv.Migrate(ctx))
	objs := drv.Objects()

	now := time.Now().UTC()
	recorded, older := strings.Repeat("d", 64), strings.Repeat("e", 64)
	for id, key := range map[string]string{"recorded": recorded, "older": older} {
		o := &storage.KnowledgeObject{ID: id, Type: "note", RawContent: blobref.For(key),
			Metadata: map[string]any{"blob_key": key}, CreatedAt: now, UpdatedAt: now}
		o.RecordBlobKey(key)
		require.NoError(t, objs.Create(ctx, o))
	}
	_, err = drv.DB().ExecContext(ctx, `UPDATE objects SET blob_keys = NULL WHERE id = 'older'`)
	require.NoError(t, err)
	for _, key := range []string{recorded, older} {
		n, err := objs.CountBlobRefs(ctx, key)
		require.NoError(t, err)
		require.Equal(t, 1, n)
	}

	_, err = p.Rotate("k2")
	require.NoError(t, err)
	rewrapped, err := drv.RewrapEncryptedObjects(ctx, "k2")
	require.NoError(t, err)
	require.Equal(t, 2, rewrapped)
	require.NoError(t, p.Retire("k1"))

	var stored string
	require.NoError(t, drv.DB().QueryRowContext(ctx,
		`SELECT COALESCE(blob_keys->>'k', '') FROM objects WHERE id = 'recorded'`).Scan(&stored))
	assert.Contains(t, stored, recorded, "rotation dropped the recorded keys")
	for _, key := range []string{recorded, older} {
		n, err := objs.CountBlobRefs(ctx, key)
		require.NoError(t, err)
		assert.Equal(t, 1, n)
	}
}

// An older row that cannot be opened stops every delete of a blob.
func TestPostgres_UnreadableOlderRowStopsSweep(t *testing.T) {
	drv := freshEncryptedDriver(t)
	ctx := context.Background()
	orphan := strings.Repeat("f", 64)
	require.NoError(t, drv.Blobs().Put(ctx, orphan, strings.NewReader("blob"), storage.BlobMeta{}))
	now := time.Now().UTC()
	require.NoError(t, drv.Objects().Create(ctx, &storage.KnowledgeObject{ID: "unreadable", Type: "note",
		RawContent: "text", CreatedAt: now, UpdatedAt: now}))
	_, err := drv.DB().ExecContext(ctx,
		`UPDATE objects SET raw_content = 'ctxt-enc:v1:AAAA', blob_keys = NULL WHERE id = 'unreadable'`)
	require.NoError(t, err)

	res, err := blob.Sweep(ctx, drv, blob.SweepOptions{Now: now.Add(2 * blob.DefaultSweepGrace)})
	require.ErrorContains(t, err, "no blob is deleted")
	assert.Empty(t, res.Deleted)
	have, err := drv.Blobs().Exists(ctx, orphan)
	require.NoError(t, err)
	assert.True(t, have)
}
