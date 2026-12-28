package http

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// wireCaptureCases is one accepted body per lenient capture route.
func wireCaptureCases() []struct {
	name, path string
	body       map[string]any
} {
	return []struct {
		name, path string
		body       map[string]any
	}{
		{"page", "/api/v1/capture/page", map[string]any{
			"url": "https://example.com/p", "title": "P", "content": "page text", "pipeline": "text.short"}},
		{"selection", "/api/v1/capture/selection", map[string]any{
			"url": "https://example.com/s", "title": "S", "selection": "selected text", "pipeline": "text.short"}},
		{"element", "/api/v1/capture/element", map[string]any{
			"url": "https://example.com/e", "title": "E", "elements": []map[string]any{{"selector": "#main", "content": "element text"}}, "pipeline": "text.short"}},
		{"item", "/api/v1/capture/item", itemBody("https://papers.example.com/p/wire", "an item")},
	}
}

// smuggledCaptureFields are fields no capture body takes: the analyze
// body's own and the ones the server sets from the route kind.
func smuggledCaptureFields() map[string]any {
	return map[string]any{
		"known_hash": "deadbeef", "raw": true, "force": true, "llm_timeout": "1s",
		"metadata": map[string]any{"x": 1}, "no_fanout": true, "data": map[string]any{"y": 2},
		"supplied_content": false, "page_source": "https://evil.example/", "list_of": "obj_evil",
	}
}

// Through the page, selection and item routes, unknown fields are
// ignored: the capture is accepted as without them, and none reaches the
// job. The element route refuses each (TestCaptureElement_SmuggledFieldsRefused).
func TestCaptureRoutes_UnknownFieldsIgnored(t *testing.T) {
	for _, c := range wireCaptureCases() {
		if c.name == "element" {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			ts := newBundleOn(t, storageutil.NewTestDriver(t))
			defer ts.Close()
			for k, v := range smuggledCaptureFields() {
				c.body[k] = v
			}
			code, resp := postCapture(t, ts, c.path, c.body)
			require.Equal(t, http.StatusAccepted, code, "%v", resp)
			job, err := ts.svc.Store(ownerCtx()).Jobs().Get(ownerCtx(), resp["job_id"])
			require.NoError(t, err)
			assert.Equal(t, "ingest:text", job.Type, "supplied text, fan-out kept")
			assert.NotEqual(t, "https://evil.example/", job.UserPartOf)
			assert.NotEqual(t, "obj_evil", job.UserListOf)
			assert.Empty(t, job.UserLLMTimeout)
			assert.NotContains(t, job.UserData, "y", "data is not taken from the body")
			assert.Empty(t, job.UserAmbient)
		})
	}
}

// The element body is decoded strictly: each field no capture body
// takes, the server-set ones included, is 400 INVALID_REQUEST naming it,
// and nothing is enqueued.
func TestCaptureElement_SmuggledFieldsRefused(t *testing.T) {
	var element map[string]any
	for _, c := range wireCaptureCases() {
		if c.name == "element" {
			element = c.body
		}
	}
	require.NotNil(t, element)
	for k, v := range smuggledCaptureFields() {
		t.Run(k, func(t *testing.T) {
			ts := newBundleOn(t, storageutil.NewTestDriver(t))
			defer ts.Close()
			body := maps.Clone(element)
			body[k] = v
			code, resp := postCapture(t, ts, "/api/v1/capture/element", body)
			require.Equal(t, http.StatusBadRequest, code, "%v", resp)
			var env ErrorEnvelope
			require.NoError(t, json.Unmarshal([]byte(resp["raw"]), &env), "%v", resp)
			assert.Equal(t, "INVALID_REQUEST", env.Error.Code)
			assert.Equal(t, k, env.Error.Details["field"])
			assert.Equal(t, 0, countJobs(t, ts))
		})
	}
}

// Preview stays strict: a field beyond url and pipeline is 400
// BAD_REQUEST, today's answer.
func TestCapturePreview_StaysStrict(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	for k, v := range smuggledCaptureFields() {
		body := map[string]any{"url": "https://example.com/p", k: v}
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		resp, err := http.Post(ts.URL+"/api/v1/capture/preview", "application/json", bytes.NewReader(raw))
		require.NoError(t, err)
		data, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, k)
		var env ErrorEnvelope
		require.NoError(t, json.Unmarshal(data, &env), k)
		assert.Equal(t, "BAD_REQUEST", env.Error.Code, k)
	}
}

// Protection fields through the route: encrypt, encrypt_scope, expires_at and
// reach the job unchanged on every kind; expiry_scope is refused.
func TestCaptureRoutes_ProtectionFieldsReachJob(t *testing.T) {
	at := time.Now().Add(72 * time.Hour).UTC().Truncate(time.Second)
	for _, c := range wireCaptureCases() {
		t.Run(c.name, func(t *testing.T) {
			ts := newKeyedBundleOn(t, storageutil.NewTestDriver(t))
			defer ts.Close()
			c.body["encrypt"] = true
			c.body["encrypt_scope"] = "raw content, keep summary"
			c.body["expires_at"] = at.Format(time.RFC3339)
			c.body["auth_state"] = "auth-marker-7f3"
			code, resp := postCapture(t, ts, c.path, c.body)
			require.Equal(t, http.StatusAccepted, code, "%v", resp)
			job, err := ts.svc.Store(ownerCtx()).Jobs().Get(ownerCtx(), resp["job_id"])
			require.NoError(t, err)
			assert.True(t, job.UserEncrypt)
			assert.Equal(t, "raw content, keep summary", job.UserEncryptScope)
			require.NotNil(t, job.UserExpiresAt)
			assert.True(t, at.Equal(*job.UserExpiresAt))

			c.body["expiry_scope"] = "raw content, keep summary"
			code, resp = postCapture(t, ts, c.path, c.body)
			assert.Equal(t, http.StatusBadRequest, code, "%v", resp)
		})
	}
}

// The inbox ignores unknown fields, never applies them.
func TestCaptureInbox_UnknownFieldsIgnored(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	body := map[string]any{"content": "an idea", "source": "argument"}
	for k, v := range smuggledCaptureFields() {
		body[k] = v
	}
	body["status"] = "active"
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	resp, err := http.Post(ts.URL+"/api/v1/inbox", "application/json", bytes.NewReader(raw))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	var obj storage.KnowledgeObject
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&obj))
	stored, err := ts.svc.Store(ownerCtx()).Objects().Get(ownerCtx(), obj.ID)
	require.NoError(t, err)
	assert.Equal(t, "inbox", stored.Status, "status is not taken from the body")
	assert.NotContains(t, stored.Metadata, "client")
	assert.NotContains(t, stored.Metadata, "data")
	assert.False(t, strings.Contains(stored.ContentHash, "deadbeef"))
}
