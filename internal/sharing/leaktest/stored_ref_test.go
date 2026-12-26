package leaktest

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blobref"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// Text a caller submits that looks like a blob ref is plain text: it is
// kept as written, never resolved, and never counts as a reference to
// the blob it names.

func ownerCtx() context.Context {
	return sharing.WithViewer(context.Background(), sharing.Unrestricted)
}

func (f *storedFixture) capture(t *testing.T, p Principal, path string, body map[string]any) string {
	t.Helper()
	r := f.call(t, p, http.MethodPost, path, body)
	var res struct {
		ObjectID string `json:"object_id"`
		ID       string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(r.Body, &res), "%d %.300s", r.Status, r.Body)
	if res.ObjectID == "" {
		res.ObjectID = res.ID
	}
	require.NotEmpty(t, res.ObjectID, "%d %.300s", r.Status, r.Body)
	return res.ObjectID
}

// pushed stores a peer's object that claims the victim's blob every way
// an object can name one.
func (f *storedFixture) pushed(t *testing.T, ref, key string) []string {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	obj := func(id, raw string, meta map[string]any) storage.KnowledgeObject {
		return storage.KnowledgeObject{ID: id, Type: "note", RawContent: raw, ContentHash: "sha256:" + id, Metadata: meta, CreatedAt: now, UpdatedAt: now}
	}
	art := obj("pushed-artifact", "artifact claim", map[string]any{blob.MetaOriginalBlobKey: key})
	art.Graph = &storage.ObjectGraph{Nodes: []storage.GraphNode{{
		ID: storage.NewNodeID("pushed-artifact", storage.NodeTypeArtifact, 0), NodeType: storage.NodeTypeArtifact,
		Label: "original", Metadata: map[string]any{blob.MetaBlobKey: key},
	}}}
	objs := []storage.KnowledgeObject{
		obj("pushed-ref", ref, nil),
		obj("pushed-meta", ref, map[string]any{"blob_key": key}),
		obj("pushed-preview", "cut", map[string]any{"blob_key": key, "content_truncated": true}),
		art,
	}
	n, err := f.Server.Stack.Service.FederationAccept(ownerCtx(), objs, nil, nil)
	require.NoError(t, err)
	require.Equal(t, len(objs), n)
	return []string{"pushed-ref", "pushed-meta", "pushed-preview", "pushed-artifact"}
}

func TestSubmittedRefIsPlainText(t *testing.T) { submittedRefIsPlainText(t, storageutil.NewTestDriver) }

func submittedRefIsPlainText(t *testing.T, open openStore) {
	f := seedStored(t, open)
	key := f.keys[1] // storedHead's
	ref := blobref.For(key)
	policy := maskPolicy("stored-forger", sharing.RedactCategory)
	policy.Data, policy.Redact = "source==forged", sharing.Redact{}
	forger := storedPrincipal(t, f.Fixture, "prn_leak_stored_forger", authn.RoleWriter, policy)

	captured := map[string]string{
		"analyze raw": f.capture(t, forger, "/analyze", map[string]any{"content": ref, "raw": true, "type": "text", "source": "forged"}),
		"inbox":       f.capture(t, forger, "/inbox", map[string]any{"content": ref, "source": "forged"}),
		"owner":       f.capture(t, f.Owner(), "/analyze", map[string]any{"content": ref, "raw": true, "type": "text", "source": "owner-note"}),
	}
	for name, id := range captured {
		t.Run(name, func(t *testing.T) {
			r := f.call(t, f.Owner(), http.MethodGet, "/objects/"+id, nil)
			require.Equal(t, http.StatusOK, r.Status, "%.300s", r.Body)
			assert.True(t, strings.Contains(string(r.Body), ref), "kept as written: %.300s", r.Body)
			r = f.call(t, forger, http.MethodGet, "/objects/"+id, nil)
			assert.NotContains(t, string(r.Body), storedHeadMail)
			assert.NotContains(t, string(r.Body), "tailmarker")
		})
	}
	ids := f.pushed(t, ref, key)
	for _, id := range ids {
		t.Run(id, func(t *testing.T) {
			r := f.call(t, f.Owner(), http.MethodGet, "/objects/"+id, nil)
			require.Equal(t, http.StatusOK, r.Status, "%.300s", r.Body)
			assert.NotContains(t, string(r.Body), "tailmarker")
		})
	}

	d := f.Server.Driver
	n, err := d.Objects().CountBlobRefs(ownerCtx(), key)
	require.NoError(t, err)
	assert.Equal(t, 1, n, "only the object that stored the blob refers to it")

	// Deleting a claimant leaves the blob; deleting its object removes
	// it, whatever still claims it.
	for _, id := range append(ids[:2:2], captured["owner"]) {
		_, err := blob.DeleteObjectWithOptions(ownerCtx(), d, id, blob.DeleteOptions{Immediate: true})
		require.NoError(t, err)
	}
	have, err := d.Blobs().Exists(ownerCtx(), key)
	require.NoError(t, err)
	assert.True(t, have, "a claimant's delete removed another object's blob")
	_, err = blob.DeleteObjectWithOptions(ownerCtx(), d, storedHead, blob.DeleteOptions{Immediate: true})
	require.NoError(t, err)
	have, err = d.Blobs().Exists(ownerCtx(), key)
	require.NoError(t, err)
	assert.False(t, have, "a claimant kept the deleted object's blob alive")
}

// A note that merely mentions blob:// links is a note.
func TestNoteAboutRefsReads(t *testing.T) { noteAboutRefsReads(t, storageutil.NewTestDriver) }

func noteAboutRefsReads(t *testing.T, open openStore) {
	f := seedStored(t, open)
	note := "blob:// links are how large content is named"
	id := f.capture(t, f.Owner(), "/analyze", map[string]any{"content": note, "raw": true, "type": "text", "source": "n"})
	r := f.call(t, f.Owner(), http.MethodGet, "/objects/"+id, nil)
	require.Equal(t, http.StatusOK, r.Status, "%.300s", r.Body)
	assert.Contains(t, string(r.Body), note)
}
