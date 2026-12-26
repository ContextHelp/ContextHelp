package storagetest

import (
	"context"
	"maps"
	"strconv"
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
	t.Run("legacy row shapes", func(t *testing.T) { legacyShapes(t, drv, db) })
	t.Run("writes of an older binary", func(t *testing.T) { olderWriter(t, drv, db) })
	t.Run("writes that record no keys", func(t *testing.T) { unrecordingWrites(t, drv) })
}

// legacyShapes pins which keys a row written before the column holds,
// for every shape the server left and the shapes it never did. The
// object read (storage.LegacyBlobKeys) and the reference count (each
// driver's SQL) must agree on every one.
func legacyShapes(t *testing.T, drv storage.StorageDriver, db ProjectionDB) {
	t.Helper()
	ctx := context.Background()
	objs := drv.Objects()
	redaction := map[string]any{"expiry_redacted_at": "2026-01-02T03:04:05Z", "expiry_redacted_scope": "metadata"}
	with := func(base map[string]any, kv ...string) map[string]any {
		m := maps.Clone(base)
		if m == nil {
			m = map[string]any{}
		}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	for i, c := range []struct {
		name      string
		owned     bool
		raw       func(ref string) string
		meta      func(key string) map[string]any
		encrypted bool
		node      bool
	}{
		{name: "ref and blob_key", owned: true, meta: func(k string) map[string]any { return with(nil, "blob_key", k) }},
		{name: "ref alone", meta: func(string) map[string]any { return nil }},
		{name: "blob_key alone", raw: inlineBody, meta: func(k string) map[string]any { return with(nil, "blob_key", k) }},
		{name: "sealed capture", owned: true, raw: inlineBody, encrypted: true,
			meta: func(k string) map[string]any { return with(nil, "blob_key", k) }},
		{name: "text redacted by expiry", owned: true, raw: inlineBody,
			meta: func(k string) map[string]any { return with(redaction, "blob_key", k) }},
		{name: "metadata redacted by expiry", owned: true,
			meta: func(string) map[string]any { return with(redaction) }},
		// A blob_key that is no string is read as absent.
		{name: "redacted, blob_key a number", owned: true,
			meta: func(string) map[string]any { return withBlobKey(redaction, 7) }},
		{name: "redacted, blob_key a boolean", owned: true,
			meta: func(string) map[string]any { return withBlobKey(redaction, false) }},
		{name: "redacted, blob_key an object", owned: true,
			meta: func(string) map[string]any { return withBlobKey(redaction, map[string]any{"a": "b"}) }},
		{name: "redacted, blob_key null", owned: true,
			meta: func(string) map[string]any { return withBlobKey(redaction, nil) }},
		{name: "redaction time without its scope",
			meta: func(string) map[string]any { return with(nil, "expiry_redacted_at", "2026-01-02T03:04:05Z") }},
		{name: "original and its node", owned: true, raw: inlineBody, node: true,
			meta: func(k string) map[string]any { return with(nil, "original_blob_key", k) }},
		{name: "original key without its node", raw: inlineBody,
			meta: func(k string) map[string]any { return with(nil, "original_blob_key", k) }},
		// An expiry of the metadata dropped original_blob_key and left
		// the graph.
		{name: "original after its metadata was redacted", owned: true, raw: inlineBody, node: true,
			meta: func(string) map[string]any { return with(redaction) }},
		{name: "original node alone", raw: inlineBody, node: true,
			meta: func(string) map[string]any { return nil }},
	} {
		id := "shape-" + strconv.Itoa(i)
		key := bk("ownershipshape" + strconv.Itoa(i))
		o := &storage.KnowledgeObject{ID: id, Type: restrictedVisibleType, RawContent: "blob://" + key,
			Metadata: c.meta(key), Encrypted: c.encrypted, CreatedAt: fixtureTime(), UpdatedAt: fixtureTime()}
		if c.raw != nil {
			o.RawContent = c.raw("blob://" + key)
		}
		if c.node {
			o.Graph = &storage.ObjectGraph{Nodes: []storage.GraphNode{{
				ID: storage.NewNodeID(id, storage.NodeTypeArtifact, 0), NodeType: storage.NodeTypeArtifact,
				Metadata: map[string]any{"blob_key": key},
			}}}
		}
		require.NoError(t, objs.Create(ctx, o), c.name)
		// #nosec G202 -- id is built from the loop index; the two drivers
		// spell a bound parameter differently.
		_, err := db.DB.ExecContext(ctx, `UPDATE objects SET blob_keys = NULL WHERE id = '`+id+`'`)
		require.NoError(t, err, c.name)

		got, err := objs.Get(ctx, id)
		require.NoError(t, err, c.name)
		assert.Equal(t, c.owned, got.OwnsBlob(key), "%s: read", c.name)
		n, err := objs.CountBlobRefs(ctx, key)
		require.NoError(t, err, c.name)
		assert.Equal(t, c.owned, n == 1, "%s: count = %d", c.name, n)
		require.NoError(t, objs.Update(ctx, got), c.name)
		n, err = objs.CountBlobRefs(ctx, key)
		require.NoError(t, err, c.name)
		assert.Equal(t, c.owned, n == 1, "%s: count after an update = %d", c.name, n)
	}
}

func inlineBody(string) string { return "inline body" }

// withBlobKey is a copy of m with v as its blob_key.
func withBlobKey(m map[string]any, v any) map[string]any {
	out := maps.Clone(m)
	out["blob_key"] = v
	return out
}

// olderWriter: a binary from before the column updates a row without
// naming blob_keys, so what it records is stale. The row is then read as
// one of its own, and keeps the content that binary stored.
func olderWriter(t *testing.T, drv storage.StorageDriver, db ProjectionDB) {
	t.Helper()
	ctx := context.Background()
	objs := drv.Objects()
	key := bk("ownershipolder")
	require.NoError(t, objs.Create(ctx, &storage.KnowledgeObject{ID: "older", Type: restrictedVisibleType,
		RawContent: "small", CreatedAt: fixtureTime(), UpdatedAt: fixtureTime()}))
	owns := func(want bool, when string) {
		t.Helper()
		got, err := objs.Get(ctx, "older")
		require.NoError(t, err)
		assert.Equal(t, want, got.OwnsBlob(key), when)
		n, err := objs.CountBlobRefs(ctx, key)
		require.NoError(t, err)
		assert.Equal(t, want, n == 1, "%s: count = %d", when, n)
	}
	// #nosec G202 -- key is a fixture's hex digest.
	_, err := db.DB.ExecContext(ctx, `UPDATE objects SET raw_content = 'blob://`+key+`', text_content = 'pre',
		metadata = '{"blob_key":"`+key+`"}' WHERE id = 'older'`)
	require.NoError(t, err)
	owns(true, "content it externalized")

	got, err := objs.Get(ctx, "older")
	require.NoError(t, err)
	require.NoError(t, objs.Update(ctx, got))
	_, err = db.DB.ExecContext(ctx, `UPDATE objects SET status = 'archived' WHERE id = 'older'`)
	require.NoError(t, err)
	owns(true, "after writes that leave the content")

	_, err = db.DB.ExecContext(ctx, `UPDATE objects SET raw_content = 'inline again', metadata = '{}' WHERE id = 'older'`)
	require.NoError(t, err)
	owns(false, "content it replaced")
}

// unrecordingWrites: this binary's own writes of content or metadata
// never make a row read as one from before the column, which would
// trust what a caller put there.
func unrecordingWrites(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	objs := drv.Objects()
	key := bk("ownershipclaim")
	ref := "blob://" + key
	o := &storage.KnowledgeObject{ID: "claim-writes", Type: restrictedVisibleType, RawContent: ref,
		Metadata: map[string]any{"blob_key": key}, CreatedAt: fixtureTime(), UpdatedAt: fixtureTime()}
	require.NoError(t, objs.Create(ctx, o))
	zero := func(when string) {
		t.Helper()
		n, err := objs.CountBlobRefs(ctx, key)
		require.NoError(t, err)
		assert.Zero(t, n, when)
		got, err := objs.Get(ctx, o.ID)
		require.NoError(t, err)
		assert.Empty(t, got.BlobKeys, when)
	}
	zero("created")
	for i, text := range []string{"changed", ref, ref} {
		got, err := objs.Get(ctx, o.ID)
		require.NoError(t, err)
		got.TextContent = text
		got.Metadata["round"] = i
		require.NoError(t, objs.Update(ctx, got))
		zero("updated")
	}
	rts, ok := objs.(storage.RefTextStore)
	require.True(t, ok)
	wrote, err := rts.ReplaceRefText(ctx, o.ID, ref, "repaired", true)
	require.NoError(t, err)
	require.True(t, wrote)
	zero("ref text replaced")
}
