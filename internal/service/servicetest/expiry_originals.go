package servicetest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blobref"
)

const originalMail = "bob@example.com"

type spans []string

func (s spans) LocateSpans(context.Context, string, string) ([]string, error) { return s, nil }

// failingBlobDelete is a driver whose blob store deletes nothing.
type failingBlobDelete struct{ storage.StorageDriver }

func (d failingBlobDelete) Blobs() storage.BlobStore {
	return noDelete{d.StorageDriver.Blobs()}
}

type noDelete struct{ storage.BlobStore }

func (noDelete) Delete(context.Context, string) error { return errors.New("delete refused") }

// refusedWrite is a driver whose guarded object write fails.
type refusedWrite struct{ storage.StorageDriver }

func (d refusedWrite) Objects() storage.ObjectStore {
	return refusedWriteObjects{d.StorageDriver.Objects()}
}

type refusedWriteObjects struct{ storage.ObjectStore }

func (refusedWriteObjects) UpdateUnchanged(context.Context, *storage.KnowledgeObject, int64) error {
	return errors.New("write refused")
}

type originalCase struct {
	drv storage.StorageDriver
	db  *sql.DB
	ctx context.Context
	now time.Time
}

// captured stores an object the way the worker leaves a captured image:
// text in raw_content, the file's bytes only in the blob store, an
// artifact node and metadata naming them. The file is content's alone.
func (c originalCase) captured(t *testing.T, id, content, scope string, edit ...func(*storage.KnowledgeObject)) string {
	t.Helper()
	file := "\x89PNG\x00\xff" + content + "|" + t.Name()
	orig, err := blob.PutOriginal(c.ctx, c.drv.Blobs(), nil, file, "image/png", "scan.png")
	require.NoError(t, err)
	past := c.now.Add(-time.Minute)
	obj := &storage.KnowledgeObject{ID: id, Type: "image", Status: storage.ObjectStatusActive,
		RawContent: content, TextContent: content, ContentType: "image/png",
		ExpiresAt: &past, ExpiryScope: scope, CreatedAt: c.now, UpdatedAt: c.now}
	require.NoError(t, blob.AttachOriginal(obj, orig, file))
	for _, f := range edit {
		f(obj)
	}
	require.NoError(t, c.drv.Objects().Create(c.ctx, obj))
	t.Cleanup(func() { _ = c.drv.Objects().Delete(c.ctx, id) })
	return orig.Key
}

func (c originalCase) sweep(t *testing.T, drv storage.StorageDriver, loc spans) *service.ExpirySweepResult {
	t.Helper()
	svc := service.New(drv, nil, nil, nil, "", nil, config.Config{})
	svc.AllowPartialExpiry()
	if loc != nil {
		svc.SetExpirySpanLocator(loc)
	}
	res, err := svc.SweepExpired(c.ctx, c.now, 100)
	require.NoError(t, err)
	return res
}

func (c originalCase) exists(t *testing.T, key string) bool {
	t.Helper()
	ok, err := c.drv.Blobs().Exists(c.ctx, key)
	require.NoError(t, err)
	return ok
}

func (c originalCase) get(t *testing.T, id string) *storage.KnowledgeObject {
	t.Helper()
	o, err := c.drv.Objects().Get(c.ctx, id)
	require.NoError(t, err)
	return o
}

// due sets the expiry of id in the past again.
func (c originalCase) due(t *testing.T, id, scope string) {
	t.Helper()
	require.NoError(t, c.drv.Objects().SetExpiry(c.ctx, id, c.now.Add(-time.Minute), scope))
}

func (c originalCase) kept(t *testing.T, id, key string) {
	t.Helper()
	assert.True(t, c.exists(t, key), "the original was deleted")
	o, ok := blob.OriginalOf(c.get(t, id))
	require.True(t, ok, "the object lost its original")
	assert.Equal(t, key, o.Key)
	data, err := blob.Content(c.ctx, c.drv.Blobs(), blobref.For(o.Key))
	require.NoError(t, err)
	assert.NotEmpty(t, data)
}

// gone: the object reads as one that never had an original, nothing of
// it names the file or its hash, and the file is deleted.
func (c originalCase) gone(t *testing.T, id, key string) {
	t.Helper()
	got := c.get(t, id)
	_, ok := blob.OriginalOf(got)
	assert.False(t, ok, "the object still has an original")
	assert.NotContains(t, got.Metadata, storage.OriginalBlobKeyMeta)
	assert.NotContains(t, blob.Keys(got), key)
	data, err := json.Marshal(got)
	require.NoError(t, err)
	assert.NotContains(t, string(data), key)
	n, err := c.drv.Objects().CountBlobRefs(c.ctx, key)
	require.NoError(t, err)
	assert.Zero(t, n)
	assert.False(t, c.exists(t, key), "the original is still stored")
}

func (c originalCase) auditedDeleted(t *testing.T, id string) []any {
	t.Helper()
	entries, _, err := c.drv.AuditLog().List(c.ctx, storage.AuditFilter{ObjectID: id, EventType: "object.expiry_redacted"})
	require.NoError(t, err)
	out := make([]any, 0, len(entries))
	for _, e := range entries {
		data, err := json.Marshal(e.Payload)
		require.NoError(t, err)
		assert.NotContains(t, string(data), "scan.png")
		out = append(out, e.Payload["originals_deleted"])
	}
	return out
}

// RunExpiryOriginals checks, on drv, when a selective expiry deletes the
// original an object was captured from. db is drv's database, used to
// make rows as written before blob keys were recorded.
func RunExpiryOriginals(t *testing.T, drv storage.StorageDriver, db *sql.DB) {
	t.Helper()
	c := originalCase{drv: drv, db: db, ctx: sharing.WithViewer(context.Background(), sharing.Unrestricted),
		now: time.Now().UTC().Truncate(time.Second)}
	mail := "Write to " + originalMail + " about the review."

	for _, tc := range []struct {
		name, content, scope string
		loc                  spans
		edit                 func(*storage.KnowledgeObject)
	}{
		{name: "pattern", content: mail, scope: "emails"},
		{name: "locator", content: "Salary is 90000 a year.", scope: "salary figures", loc: spans{"90000"}},
		{name: "raw-content", content: mail, scope: "raw content, keep summary"},
		{name: "raw-content-and-metadata", content: mail, scope: "raw content and metadata"},
		{name: "text-only", content: "", scope: "emails",
			edit: func(o *storage.KnowledgeObject) { o.TextContent = mail }},
		{name: "summary-only", content: "nothing to match", scope: "emails",
			edit: func(o *storage.KnowledgeObject) { o.Summaries = []string{"from " + originalMail} }},
	} {
		t.Run("deleted/"+tc.name, func(t *testing.T) {
			id := "orig-del-" + tc.name
			var edits []func(*storage.KnowledgeObject)
			if tc.edit != nil {
				edits = append(edits, tc.edit)
			}
			key := c.captured(t, id, tc.content, tc.scope, edits...)
			res := c.sweep(t, drv, tc.loc)
			require.Equal(t, []string{id}, res.RedactedIDs)
			assert.Equal(t, 1, res.OriginalsDeleted)
			c.gone(t, id, key)
			assert.EqualValues(t, []any{float64(1)}, c.auditedDeleted(t, id))
		})
	}

	for _, tc := range []struct {
		name, content, scope string
		loc                  spans
		edit                 func(*storage.KnowledgeObject)
	}{
		{name: "metadata-scope", content: mail, scope: "metadata"},
		{name: "note-scope", content: mail, scope: "inbox note",
			edit: func(o *storage.KnowledgeObject) { o.InboxNote = "ask " + originalMail }},
		{name: "match-in-note-only", content: "nothing to match", scope: "emails",
			edit: func(o *storage.KnowledgeObject) { o.InboxNote = "ask " + originalMail }},
		{name: "no-match", content: "nothing to match", scope: "emails"},
		{name: "locator-finds-nothing", content: mail, scope: "salary figures", loc: spans{}},
		{name: "nothing-to-clear", content: "", scope: "raw content"},
	} {
		t.Run("kept/"+tc.name, func(t *testing.T) {
			id := "orig-keep-" + tc.name
			var edits []func(*storage.KnowledgeObject)
			if tc.edit != nil {
				edits = append(edits, tc.edit)
			}
			key := c.captured(t, id, tc.content, tc.scope, edits...)
			loc := tc.loc
			res := c.sweep(t, drv, loc)
			require.Equal(t, []string{id}, res.RedactedIDs)
			assert.Zero(t, res.OriginalsDeleted)
			// A metadata scope removes the key metadata holds; the
			// artifact node still names the original.
			if tc.name == "metadata-scope" {
				assert.True(t, c.exists(t, key))
				assert.Contains(t, blob.Keys(c.get(t, id)), key)
			} else {
				c.kept(t, id, key)
			}
			assert.EqualValues(t, []any{float64(0)}, c.auditedDeleted(t, id))
		})
	}

	// The file is still the content, and nothing of it matched.
	t.Run("kept/file is the content", func(t *testing.T) {
		key := c.captured(t, "orig-content", "", "emails", func(o *storage.KnowledgeObject) {
			ref, _ := o.Metadata[storage.OriginalBlobKeyMeta].(string)
			o.RawContent, o.TextContent = blobref.For(ref), ""
			o.Summaries = []string{"from " + originalMail}
		})
		res := c.sweep(t, drv, nil)
		require.Equal(t, []string{"orig-content"}, res.RedactedIDs)
		assert.Zero(t, res.OriginalsDeleted)
		c.kept(t, "orig-content", key)
	})

	t.Run("kept/file is the inline content", func(t *testing.T) {
		const file = "a plain text file, held in the row as it was captured"
		orig, err := blob.PutOriginal(c.ctx, drv.Blobs(), nil, file, "text/plain", "scan.png")
		require.NoError(t, err)
		past := c.now.Add(-time.Minute)
		obj := &storage.KnowledgeObject{ID: "orig-inline", Type: "text", Status: storage.ObjectStatusActive,
			RawContent: file, TextContent: file, Summaries: []string{"from " + originalMail},
			ExpiresAt: &past, ExpiryScope: "emails", CreatedAt: c.now, UpdatedAt: c.now}
		require.NoError(t, blob.AttachOriginal(obj, orig, file))
		require.NoError(t, drv.Objects().Create(c.ctx, obj))
		t.Cleanup(func() { _ = drv.Objects().Delete(c.ctx, obj.ID) })
		res := c.sweep(t, drv, nil)
		require.Equal(t, []string{obj.ID}, res.RedactedIDs)
		assert.Zero(t, res.OriginalsDeleted)
		c.kept(t, obj.ID, orig.Key)
	})

	t.Run("kept/held", func(t *testing.T) {
		key := c.captured(t, "orig-held", mail, "emails")
		svc := service.New(drv, nil, nil, nil, "", nil, config.Config{})
		_, err := svc.PlaceHold(c.ctx, service.PlaceHoldOptions{ObjectID: "orig-held", HoldID: "orig-hold",
			Reason: "litigation", PlacedBy: "admin"})
		require.NoError(t, err)
		res := c.sweep(t, drv, nil)
		assert.Equal(t, 1, res.SkippedHeld)
		assert.Zero(t, res.OriginalsDeleted)
		c.kept(t, "orig-held", key)
		_, err = svc.ReleaseHold(c.ctx, service.ReleaseHoldOptions{ObjectID: "orig-held", HoldID: "orig-hold",
			ReleasedBy: "admin", Reason: "closed"})
		require.NoError(t, err)
		require.NoError(t, drv.Objects().ClearExpiry(c.ctx, "orig-held"))
	})

	t.Run("kept/sealed", func(t *testing.T) {
		key := c.captured(t, "orig-sealed", mail, "emails",
			func(o *storage.KnowledgeObject) { o.Encrypted = true })
		t.Cleanup(func() { _ = drv.Objects().ClearExpiry(c.ctx, "orig-sealed") })
		res := c.sweep(t, drv, nil)
		assert.Equal(t, 1, res.SealedLeft)
		assert.Zero(t, res.OriginalsDeleted)
		c.kept(t, "orig-sealed", key)
		require.NoError(t, drv.Objects().ClearExpiry(c.ctx, "orig-sealed"))
	})

	t.Run("kept/written-since-listed", func(t *testing.T) {
		key := c.captured(t, "orig-changed", mail, "emails")
		racing := &writeAfterList{StorageDriver: drv, write: func() {
			o := c.get(t, "orig-changed")
			o.InboxNote = "kept"
			require.NoError(t, drv.Objects().Update(c.ctx, o))
		}}
		res := c.sweep(t, racing, nil)
		assert.Equal(t, 1, res.Changed)
		assert.Zero(t, res.OriginalsDeleted)
		c.kept(t, "orig-changed", key)
		require.NoError(t, drv.Objects().ClearExpiry(c.ctx, "orig-changed"))
	})

	t.Run("kept/write-refused", func(t *testing.T) {
		key := c.captured(t, "orig-refused", mail, "emails")
		res := c.sweep(t, refusedWrite{drv}, nil)
		assert.Equal(t, 1, res.Errors)
		assert.Zero(t, res.OriginalsDeleted)
		c.kept(t, "orig-refused", key)
		require.NoError(t, drv.Objects().ClearExpiry(c.ctx, "orig-refused"))
	})

	t.Run("shared original", func(t *testing.T) {
		share := func(o *storage.KnowledgeObject) { o.TextContent = o.RawContent }
		a := c.captured(t, "orig-shared-a", mail, "emails", share)
		b := c.captured(t, "orig-shared-b", mail, "emails", share)
		require.Equal(t, a, b)
		require.NoError(t, drv.Objects().ClearExpiry(c.ctx, "orig-shared-b"))

		res := c.sweep(t, drv, nil)
		assert.Equal(t, 1, res.OriginalsDeleted)
		c.kept(t, "orig-shared-b", a)
		_, ok := blob.OriginalOf(c.get(t, "orig-shared-a"))
		assert.False(t, ok)

		c.due(t, "orig-shared-b", "emails")
		assert.Equal(t, 1, c.sweep(t, drv, nil).OriginalsDeleted)
		c.gone(t, "orig-shared-b", a)
	})

	t.Run("failed release", func(t *testing.T) {
		key := c.captured(t, "orig-stuck", mail, "emails")
		res := c.sweep(t, failingBlobDelete{drv}, nil)
		require.Equal(t, []string{"orig-stuck"}, res.RedactedIDs)
		assert.Zero(t, res.Errors)
		assert.True(t, c.exists(t, key))
		n, err := drv.Objects().CountBlobRefs(c.ctx, key)
		require.NoError(t, err)
		assert.Zero(t, n, "the blob is left for the sweep, unreferenced")
	})

	// Rows whose original only the artifact node names.
	t.Run("node only/after a metadata expiry", func(t *testing.T) {
		key := c.captured(t, "orig-node", mail, "metadata")
		c.sweep(t, drv, nil)
		require.NotContains(t, c.get(t, "orig-node").Metadata, storage.OriginalBlobKeyMeta)
		c.due(t, "orig-node", "emails")
		assert.Equal(t, 1, c.sweep(t, drv, nil).OriginalsDeleted)
		c.gone(t, "orig-node", key)
	})

	for name, metadata := range map[string]bool{"key and node": true, "node only": false} {
		t.Run("row without recorded keys/"+name, func(t *testing.T) {
			id := "orig-legacy-" + map[bool]string{true: "both", false: "node"}[metadata]
			key := c.captured(t, id, mail, "emails", func(o *storage.KnowledgeObject) {
				if !metadata {
					o.Metadata = map[string]any{
						storage.ExpiryRedactedAtMeta:    c.now.Format(time.RFC3339),
						storage.ExpiryRedactedScopeMeta: "metadata"}
				}
			})
			// #nosec G202 -- id is one of the two built above.
			_, err := c.db.ExecContext(c.ctx, `UPDATE objects SET blob_keys = NULL WHERE id = '`+id+`'`)
			require.NoError(t, err)
			require.True(t, c.get(t, id).OwnsBlob(key))
			assert.Equal(t, 1, c.sweep(t, drv, nil).OriginalsDeleted)
			c.gone(t, id, key)
		})
	}

	// An id that node ids cannot be made from must not stop the sweep.
	t.Run("id with a slash", func(t *testing.T) {
		const id, file = "orig/slash", "\x89PNG\x00slash"
		key := blob.OriginalKey(file)
		require.NoError(t, blob.Put(c.ctx, drv.Blobs(), key, file, storage.BlobMeta{ContentType: "image/png", Size: int64(len(file))}))
		past := c.now.Add(-time.Minute)
		obj := &storage.KnowledgeObject{ID: id, Type: "image", Status: storage.ObjectStatusActive,
			RawContent: mail, ExpiresAt: &past, ExpiryScope: "emails", CreatedAt: c.now, UpdatedAt: c.now,
			Metadata: map[string]any{storage.OriginalBlobKeyMeta: key},
			Graph: &storage.ObjectGraph{Nodes: []storage.GraphNode{{ID: id + "/artifact/0",
				NodeType: storage.NodeTypeArtifact, Metadata: map[string]any{storage.ArtifactMetaBlobKey: key}}}}}
		obj.RecordBlobKey(key)
		require.NoError(t, drv.Objects().Create(c.ctx, obj))
		t.Cleanup(func() { _ = drv.Objects().Delete(c.ctx, id) })
		assert.Equal(t, 1, c.sweep(t, drv, nil).OriginalsDeleted)
		assert.False(t, c.exists(t, key))
		data, err := json.Marshal(c.get(t, id))
		require.NoError(t, err)
		assert.NotContains(t, string(data), key)
	})
}
