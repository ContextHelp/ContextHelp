package storagetest

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// BlobOwnershipConformance pins which of the keys a row names are blobs
// of the object: those the server recorded for it (BlobKeys, its own
// column), never those only its content or metadata name. db rewinds a
// row to one written before the column.
func BlobOwnershipConformance(t *testing.T, drv storage.StorageDriver, db ProjectionDB) {
	t.Helper()
	ctx := context.Background()
	objs := drv.Objects()
	key, other := bk("ownership"), bk("ownershipother")
	row := func(id, raw string, meta map[string]any) *storage.KnowledgeObject {
		return &storage.KnowledgeObject{ID: id, Type: restrictedVisibleType, RawContent: raw, Metadata: meta,
			CreatedAt: fixtureTime(), UpdatedAt: fixtureTime()}
	}
	claims := func() map[string]any {
		return map[string]any{storage.ArtifactMetaBlobKey: key, storage.OriginalBlobKeyMeta: key}
	}
	count := func(t *testing.T, k string) int {
		t.Helper()
		n, err := objs.CountBlobRefs(ctx, k)
		require.NoError(t, err)
		return n
	}
	get := func(t *testing.T, id string) *storage.KnowledgeObject {
		t.Helper()
		o, err := objs.Get(ctx, id)
		require.NoError(t, err)
		return o
	}

	require.NoError(t, objs.Create(ctx, row("claimant", "blob://"+key, claims())))
	assert.Zero(t, count(t, key), "a row that only names a key refers to no blob")
	assert.Empty(t, get(t, "claimant").BlobKeys)
	require.NoError(t, objs.Update(ctx, get(t, "claimant")))
	assert.Zero(t, count(t, key), "an update of it records nothing")

	require.NoError(t, objs.Create(ctx, serverStored(row("holder", "blob://"+key, map[string]any{storage.ArtifactMetaBlobKey: key}))))
	assert.Equal(t, 1, count(t, key))
	assert.True(t, get(t, "holder").OwnsBlob(key))

	// Written back by a caller that built the object itself.
	require.NoError(t, objs.Update(ctx, row("holder", "blob://"+key, map[string]any{storage.ArtifactMetaBlobKey: key})))
	assert.True(t, get(t, "holder").OwnsBlob(key), "the row keeps the key it records and names")

	require.NoError(t, objs.Update(ctx, row("holder", "blob://"+other, nil)))
	assert.Zero(t, count(t, key), "a key no longer named is released")
	assert.Zero(t, count(t, other), "a key only named is not taken")

	// Rows written before the column.
	require.NoError(t, objs.Create(ctx, row("legacy", "blob://"+key, map[string]any{storage.ArtifactMetaBlobKey: key})))
	require.NoError(t, objs.Create(ctx, row("legacy-text", "blob://"+other, nil)))
	for _, id := range []string{"legacy", "legacy-text"} {
		// #nosec G202 -- id is one of the two literals above; the two
		// drivers spell a bound parameter differently.
		_, err := db.DB.ExecContext(ctx, `UPDATE objects SET blob_keys = NULL WHERE id = '`+id+`'`)
		require.NoError(t, err)
	}
	assert.True(t, get(t, "legacy").OwnsBlob(key), "ref and metadata.blob_key as the server wrote them")
	assert.Equal(t, 1, count(t, key))
	assert.Empty(t, get(t, "legacy-text").BlobKeys, "a ref alone is a caller's text")
	require.NoError(t, objs.Update(ctx, get(t, "legacy")))
	assert.Equal(t, 1, count(t, key), "an update records the derived key")
	t.Run("legacy rows the server left without the pair", func(t *testing.T) {
		legacyWithoutPair(t, drv, db)
	})
}

// legacyWithoutPair covers the rows written before the column in which
// the server itself left no ref beside metadata.blob_key: a sealed
// capture, whose ref is inside the sealed content, and an expiry
// redaction of the metadata, which dropped the key and kept the ref.
// Losing either key would delete a blob the row still stands on.
func legacyWithoutPair(t *testing.T, drv storage.StorageDriver, db ProjectionDB) {
	t.Helper()
	ctx := context.Background()
	objs := drv.Objects()
	sealed, redacted := bk("ownershipsealed"), bk("ownershipredacted")
	for _, o := range []*storage.KnowledgeObject{
		{ID: "legacy-sealed", RawContent: "sealed content", Encrypted: true,
			Metadata: map[string]any{storage.ArtifactMetaBlobKey: sealed}},
		{ID: "legacy-redacted", RawContent: "blob://" + redacted,
			Metadata: map[string]any{"expiry_redacted_at": "2026-01-02T03:04:05Z"}},
	} {
		o.Type, o.CreatedAt, o.UpdatedAt = restrictedVisibleType, fixtureTime(), fixtureTime()
		require.NoError(t, objs.Create(ctx, o))
		_, err := db.DB.ExecContext(ctx, `UPDATE objects SET blob_keys = NULL WHERE id LIKE 'legacy-%'`)
		require.NoError(t, err)
	}
	for id, key := range map[string]string{"legacy-sealed": sealed, "legacy-redacted": redacted} {
		for _, when := range []string{"as stored", "after an update"} {
			n, err := objs.CountBlobRefs(ctx, key)
			require.NoError(t, err)
			assert.Equal(t, 1, n, "%s %s", id, when)
			got, err := objs.Get(ctx, id)
			require.NoError(t, err)
			assert.True(t, got.OwnsBlob(key), "%s %s", id, when)
			require.NoError(t, objs.Update(ctx, got))
		}
	}
}
