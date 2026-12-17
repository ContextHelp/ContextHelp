package http

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/graph"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/pkg/taxonomy"
)

// captureDone posts body to a capture endpoint, expects 202 and runs the
// worker until the job settles completed; it returns the job.
func captureDone(t *testing.T, ts *testServerBundle, path string, body map[string]any) *storage.Job {
	t.Helper()
	code, resp := postCapture(t, ts, path, body)
	require.Equal(t, http.StatusAccepted, code, "%s: %v", path, resp)
	job := runWorkerUntilDone(t, ts, resp["job_id"])
	require.Equal(t, storage.JobCompleted, job.Status, "job error: %s", job.Error)
	return job
}

// seedPage stores an owner's object and returns its ID.
func seedPage(t *testing.T, ts *testServerBundle, id, sourceKey string) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	const body = "a page the owner captured earlier"
	require.NoError(t, ts.svc.Store(ownerCtx()).Objects().Create(ownerCtx(), &storage.KnowledgeObject{
		ID: id, Type: "url", RawContent: body, TextContent: body, Source: sourceKey, SourceKey: sourceKey,
		Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now, ReinforcementCount: 1,
		ContentHash: storageutil.ContentHash(body, sourceKey),
	}))
}

// partOf reports the part-of edges leaving child and the has-part edges
// reaching it, as "parent" IDs each.
func partOf(t *testing.T, ts *testServerBundle, child string) (parents, inverse []string) {
	t.Helper()
	st := ts.svc.Store(ownerCtx()).Edges()
	out, err := st.ListFrom(ownerCtx(), storage.EdgeEndpointObject, child)
	require.NoError(t, err)
	for _, e := range out {
		if e.EdgeType == string(graph.LinkPartOf) {
			parents = append(parents, e.ToID)
		}
	}
	in, err := st.ListTo(ownerCtx(), storage.EdgeEndpointObject, child)
	require.NoError(t, err)
	for _, e := range in {
		if e.EdgeType == string(graph.LinkHasPart) {
			inverse = append(inverse, e.FromID)
		}
	}
	return parents, inverse
}

func objectBySourceKey(t *testing.T, ts *testServerBundle, key string) *storage.KnowledgeObject {
	t.Helper()
	obj, err := ts.svc.Store(ownerCtx()).Objects().GetBySourceKey(ownerCtx(), key, "")
	if err != nil {
		require.ErrorIs(t, err, storage.ErrNotFound)
		return nil
	}
	return obj
}

// attach_to makes a selection or element part of the named object: its
// own object linked part-of (and has-part back), and no page object is
// looked up or created for its URL.
func TestCapture_AttachToLinksNoNewPageObject(t *testing.T) {
	for _, c := range []struct {
		path string
		body map[string]any
	}{
		{"/api/v1/capture/selection", map[string]any{"selection": "a quoted passage about otters"}},
		{"/api/v1/capture/element", map[string]any{"elements": []map[string]any{{"selector": "#t", "content": "| otter | count |"}}}},
	} {
		t.Run(c.path, func(t *testing.T) {
			ts := newTestServerBundle(t)
			defer ts.Close()
			seedPage(t, ts, "page-target", "https://example.com/earlier")
			c.body["url"] = "https://example.com/attach"
			c.body["pipeline"] = "text.short"
			c.body["attach_to"] = "page-target"

			job := captureDone(t, ts, c.path, c.body)
			require.NotEqual(t, "page-target", job.ResultID)
			parents, inverse := partOf(t, ts, job.ResultID)
			assert.Equal(t, []string{"page-target"}, parents)
			assert.Equal(t, []string{"page-target"}, inverse)
			assert.Nil(t, objectBySourceKey(t, ts, "https://example.com/attach"), "a page object was created")
		})
	}
}

// attachBody is a body for capture route path attached to target, with
// the fields that route takes (the element body is decoded strictly).
func attachBody(path, target string) map[string]any {
	b := map[string]any{"url": "https://example.com/x", "pipeline": "text.short", "attach_to": target}
	switch path {
	case "/api/v1/capture/selection":
		b["selection"] = "s"
	case "/api/v1/capture/element":
		b["elements"] = []map[string]any{{"selector": "#c", "content": "c"}}
	default:
		b["content"] = "c"
	}
	return b
}

// attach_to naming an object the caller cannot see (here: none) is a 404
// and enqueues nothing.
func TestCapture_AttachToMissingIs404(t *testing.T) {
	for _, path := range []string{"/api/v1/capture/page", "/api/v1/capture/selection", "/api/v1/capture/element"} {
		t.Run(path, func(t *testing.T) {
			ts := newTestServerBundle(t)
			defer ts.Close()
			code, resp := postCapture(t, ts, path, attachBody(path, "no-such-object"))
			assert.Equal(t, http.StatusNotFound, code, "%v", resp)
			jobs, _, err := ts.svc.ListJobs(ownerCtx(), storage.JobFilter{Limit: 10})
			require.NoError(t, err)
			assert.Empty(t, jobs)
		})
	}
}

// attach_to naming a list is refused for every capture that takes it, the
// owner included: 400 INVALID_REQUEST, nothing enqueued, no edge on the
// list. A list gains members only through POST /capture/item.
func TestCapture_AttachToListIs400(t *testing.T) {
	for _, path := range []string{"/api/v1/capture/page", "/api/v1/capture/selection", "/api/v1/capture/element"} {
		t.Run(path, func(t *testing.T) {
			ts := newTestServerBundle(t)
			defer ts.Close()
			now := time.Now().UTC().Truncate(time.Second)
			require.NoError(t, ts.svc.Store(ownerCtx()).Objects().Create(ownerCtx(), &storage.KnowledgeObject{
				ID: "list-target", Type: taxonomy.TypeList, Source: "https://example.com/l", SourceKey: "https://example.com/l#list",
				Status: storage.ObjectStatusActive, ContentHash: "sha256:list-target", CreatedAt: now, UpdatedAt: now,
			}))
			code, resp := postCapture(t, ts, path, attachBody(path, "list-target"))
			assert.Equal(t, http.StatusBadRequest, code, "%v", resp)
			assert.Contains(t, resp["raw"], `"code":"INVALID_REQUEST"`)
			assert.Contains(t, resp["raw"], "list")
			jobs, _, err := ts.svc.ListJobs(ownerCtx(), storage.JobFilter{Limit: 10})
			require.NoError(t, err)
			assert.Empty(t, jobs)
			edges := ts.svc.Store(ownerCtx()).Edges()
			out, err := edges.ListFrom(ownerCtx(), storage.EdgeEndpointObject, "list-target")
			require.NoError(t, err)
			assert.Empty(t, out)
		})
	}
}

// A list's source key is reserved to item captures: a capture by the
// owner whose source_key has the form, or a selection or element whose
// url (the key of the stub page object it would create) has it, is 400
// INVALID_REQUEST, and nothing is enqueued or stored; so is an item
// whose source has it.
func TestCapture_ListKeyFormIs400(t *testing.T) {
	key := service.ListSourceKey("https://example.com/l", "", "")
	cases := map[string]struct {
		path string
		body map[string]any
	}{
		"page source_key":      {"/api/v1/capture/page", map[string]any{"url": "https://example.com/l", "content": "c", "source_key": key}},
		"selection source_key": {"/api/v1/capture/selection", map[string]any{"url": "https://example.com/l", "selection": "s", "source_key": key}},
		"selection url":        {"/api/v1/capture/selection", map[string]any{"url": key, "selection": "s"}},
		"element url":          {"/api/v1/capture/element", map[string]any{"url": key, "elements": []map[string]any{{"selector": "#c", "content": "c"}}}},
		"item source": {"/api/v1/capture/item", map[string]any{
			"content": "an item", "source": key, "list": map[string]any{"url": "https://example.com/other"},
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			ts := newTestServerBundle(t)
			defer ts.Close()
			c.body["pipeline"] = "text.short"
			code, resp := postCapture(t, ts, c.path, c.body)
			assert.Equal(t, http.StatusBadRequest, code, "%v", resp)
			assert.Contains(t, resp["raw"], `"code":"INVALID_REQUEST"`)
			assert.Contains(t, resp["raw"], "#list")
			if c.path == "/api/v1/capture/item" {
				assert.NotContains(t, resp["raw"], "source_key", "an item takes no source_key")
			}
			jobs, _, err := ts.svc.ListJobs(ownerCtx(), storage.JobFilter{Limit: 10})
			require.NoError(t, err)
			assert.Empty(t, jobs)
			objs, _, err := ts.svc.Store(ownerCtx()).Objects().List(ownerCtx(), storage.ObjectFilter{Limit: 10})
			require.NoError(t, err)
			assert.Empty(t, objs)
		})
	}
}

// A selection from a URL with no page object creates a stub page object
// under the URL (marked as a stub) and links the selection to it; a
// second selection reuses the stub.
func TestCapture_SelectionWithoutPageCreatesStub(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	const u = "https://example.com/stubbed"
	first := captureDone(t, ts, "/api/v1/capture/selection", map[string]any{
		"url": u, "title": "Stubbed", "selection": "first passage about beavers", "pipeline": "text.short",
	})
	stub := objectBySourceKey(t, ts, u)
	require.NotNil(t, stub, "no stub page object")
	assert.Equal(t, true, stub.Metadata[storage.MetadataPageStub])
	assert.Equal(t, u, stub.Source)
	parents, inverse := partOf(t, ts, first.ResultID)
	assert.Equal(t, []string{stub.ID}, parents)
	assert.Equal(t, []string{stub.ID}, inverse)

	second := captureDone(t, ts, "/api/v1/capture/element", map[string]any{
		"url": u, "elements": []map[string]any{{"selector": "#dams", "content": "dam table"}}, "pipeline": "text.short",
	})
	parents, _ = partOf(t, ts, second.ResultID)
	assert.Equal(t, []string{stub.ID}, parents, "the second capture made another page object")
}

// A selection from a URL that has a page object is linked to it.
func TestCapture_SelectionLinksExistingPageObject(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	const u = "https://example.com/known"
	seedPage(t, ts, "page-known", u)
	job := captureDone(t, ts, "/api/v1/capture/selection", map[string]any{
		"url": u, "selection": "passage about herons", "pipeline": "text.short",
	})
	parents, _ := partOf(t, ts, job.ResultID)
	assert.Equal(t, []string{"page-known"}, parents)
	stored := objectBySourceKey(t, ts, u)
	require.NotNil(t, stored)
	assert.Nil(t, stored.Metadata[storage.MetadataPageStub], "the page object became a stub")
}

// A later page capture of the URL fills the stub in place: same object,
// the page's content, the stub mark gone, the selection still linked.
func TestCapture_PageCaptureFillsStub(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	const u = "https://example.com/filled"
	sel := captureDone(t, ts, "/api/v1/capture/selection", map[string]any{
		"url": u, "selection": "passage about kingfishers", "pipeline": "text.short",
	})
	stub := objectBySourceKey(t, ts, u)
	require.NotNil(t, stub)

	page := captureDone(t, ts, "/api/v1/capture/page", map[string]any{
		"url": u, "source_key": u, "title": "Filled", "content": "the whole page about kingfishers and their nests",
	})
	assert.Equal(t, stub.ID, page.ResultID, "the page capture made a new object")
	filled, err := ts.svc.GetObject(ownerCtx(), stub.ID)
	require.NoError(t, err)
	assert.Equal(t, "the whole page about kingfishers and their nests", filled.RawContent)
	assert.Nil(t, filled.Metadata[storage.MetadataPageStub], "still marked a stub")
	parents, _ := partOf(t, ts, sel.ResultID)
	assert.Equal(t, []string{stub.ID}, parents)
}

// A page capture attached to the page object its URL already names
// updates that object and links nothing to itself.
func TestCapture_PageAttachedToItsOwnPageObject(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	const u = "https://example.com/self"
	seedPage(t, ts, "page-self", u)
	job := captureDone(t, ts, "/api/v1/capture/page", map[string]any{
		"url": u, "content": "the page again, re-read", "source_key": u, "attach_to": "page-self",
	})
	assert.Equal(t, "page-self", job.ResultID)
	parents, inverse := partOf(t, ts, "page-self")
	assert.Empty(t, parents)
	assert.Empty(t, inverse)
}

// sitting_id lands in the object's metadata and filters RSQL search.
func TestCapture_SittingIDRoundTrips(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	job := captureDone(t, ts, "/api/v1/capture/selection", map[string]any{
		"url": "https://example.com/sit", "selection": "passage about grebes", "pipeline": "text.short",
		"sitting_id": "sit-42",
	})
	captureDone(t, ts, "/api/v1/capture/selection", map[string]any{
		"url": "https://example.com/sit", "selection": "passage about coots", "pipeline": "text.short",
		"sitting_id": "sit-other",
	})
	obj, err := ts.svc.GetObject(ownerCtx(), job.ResultID)
	require.NoError(t, err)
	assert.Equal(t, "sit-42", obj.Metadata[storage.MetadataSittingID])

	resp, err := http.Get(ts.URL + "/api/v1/search?q=" + url.QueryEscape("metadata.sitting_id==sit-42"))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var out struct {
		Data []storage.KnowledgeObject `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	ids := []string{}
	for _, o := range out.Data {
		ids = append(ids, o.ID)
	}
	assert.Equal(t, []string{job.ResultID}, ids)
}
