package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// stanceObject is the object body the stance routes answer.
type stanceObject struct {
	ID            string                 `json:"id"`
	Stance        *string                `json:"stance"`
	StanceHistory []storage.StanceChange `json:"stance_history"`
	Version       int64                  `json:"version"`
}

// stanceRequest sends method path as role with an optional If-Match.
func stanceRequest(t *testing.T, srv *dpkmstest.Server, method, path, role, ifMatch string, body any) (*http.Response, []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, srv.URL+path, rd)
	require.NoError(t, err)
	if tok := srv.Token(role); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp, out
}

func decodeStanceObject(t *testing.T, body []byte) stanceObject {
	t.Helper()
	var o stanceObject
	require.NoError(t, json.Unmarshal(body, &o), string(body))
	return o
}

func freshStanceServer(t *testing.T) (*dpkmstest.Server, storage.StorageDriver) {
	t.Helper()
	driver := storageutil.NewTestDriver(t)
	srv := dpkmstest.Start(t, driver, dpkmstest.WithKeys())
	seedWriteObject(t, driver)
	return srv, driver
}

// GET returns the version (and its ETag); PATCH sets the stance, records
// history by the caller, bumps the version; null clears it.
func TestStanceHTTP_PatchAndGet(t *testing.T) {
	srv, _ := freshStanceServer(t)

	resp, body := stanceRequest(t, srv, http.MethodGet, "/api/v1/objects/o-w", dpkmstest.RoleAdmin, "", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	got := decodeStanceObject(t, body)
	assert.Equal(t, int64(1), got.Version)
	assert.Nil(t, got.Stance)
	assert.Equal(t, `"1"`, resp.Header.Get("ETag"))

	resp, body = stanceRequest(t, srv, http.MethodPatch, "/api/v1/objects/o-w", dpkmstest.RoleAdmin, `"1"`, map[string]any{"stance": "lean-agree"})
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	got = decodeStanceObject(t, body)
	require.NotNil(t, got.Stance)
	assert.Equal(t, "lean-agree", *got.Stance)
	assert.Equal(t, int64(2), got.Version)
	assert.Equal(t, `"2"`, resp.Header.Get("ETag"))
	require.Len(t, got.StanceHistory, 1)
	assert.Nil(t, got.StanceHistory[0].Previous)
	assert.Equal(t, storage.StanceLeanAgree, *got.StanceHistory[0].Next)
	assert.Equal(t, srv.Principal(dpkmstest.RoleAdmin), got.StanceHistory[0].Principal)

	// Without If-Match the patch is unconditional; null clears.
	resp, body = stanceRequest(t, srv, http.MethodPatch, "/api/v1/objects/o-w", dpkmstest.RoleAdmin, "", map[string]any{"stance": nil})
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	got = decodeStanceObject(t, body)
	assert.Nil(t, got.Stance)
	assert.Equal(t, int64(3), got.Version)

	resp, body = stanceRequest(t, srv, http.MethodGet, "/api/v1/objects/o-w", dpkmstest.RoleAdmin, "", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	got = decodeStanceObject(t, body)
	require.Len(t, got.StanceHistory, 2)
	assert.Equal(t, storage.StanceLeanAgree, *got.StanceHistory[1].Previous)
	assert.Nil(t, got.StanceHistory[1].Next)
}

// A stale If-Match is 412 with the current version, and nothing is
// written; a bare number is accepted like the quoted ETag.
func TestStanceHTTP_IfMatchMismatch(t *testing.T) {
	srv, driver := freshStanceServer(t)
	for _, ifMatch := range []string{`"7"`, "7"} {
		resp, body := stanceRequest(t, srv, http.MethodPatch, "/api/v1/objects/o-w", dpkmstest.RoleAdmin, ifMatch,
			map[string]any{"stance": "agree", "title": "changed"})
		require.Equal(t, http.StatusPreconditionFailed, resp.StatusCode, string(body))
		var env struct {
			Error struct {
				Code    string         `json:"code"`
				Details map[string]any `json:"details"`
			} `json:"error"`
		}
		require.NoError(t, json.Unmarshal(body, &env))
		assert.Equal(t, "PRECONDITION_FAILED", env.Error.Code)
		assert.EqualValues(t, 1, env.Error.Details["version"])
		assert.Equal(t, `"1"`, resp.Header.Get("ETag"))
	}
	obj := storedObject(t, driver, "o-w")
	assert.Nil(t, obj.Stance)
	assert.Equal(t, int64(1), obj.Version)
	assert.Equal(t, []string{"first summary", "second summary"}, obj.Summaries)

	resp, body := stanceRequest(t, srv, http.MethodPatch, "/api/v1/objects/o-w", dpkmstest.RoleAdmin, "1", map[string]any{"title": "changed"})
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	assert.Equal(t, int64(2), decodeStanceObject(t, body).Version)
}

// A stance outside the set, or an If-Match that names no version, is a
// 400 naming what is allowed.
func TestStanceHTTP_PatchRejects(t *testing.T) {
	srv, driver := freshStanceServer(t)
	for _, c := range []struct {
		name    string
		ifMatch string
		body    any
		want    string
	}{
		{"unknown stance", "", map[string]any{"stance": "strongly-agree"}, storage.StanceNames()},
		{"wrong case", "", map[string]any{"stance": "Agree"}, storage.StanceNames()},
		{"not a string", "", map[string]any{"stance": 3}, storage.StanceNames()},
		{"bad if-match", "W/abc", map[string]any{"stance": "agree"}, "If-Match"},
	} {
		t.Run(c.name, func(t *testing.T) {
			resp, body := stanceRequest(t, srv, http.MethodPatch, "/api/v1/objects/o-w", dpkmstest.RoleAdmin, c.ifMatch, c.body)
			require.Equal(t, http.StatusBadRequest, resp.StatusCode, string(body))
			assert.Contains(t, string(body), c.want)
		})
	}
	assert.Equal(t, int64(1), storedObject(t, driver, "o-w").Version)
}

// ETag carries the version, quoted.
func TestStanceHTTP_ETagFormat(t *testing.T) {
	srv, _ := freshStanceServer(t)
	resp, _ := stanceRequest(t, srv, http.MethodGet, "/api/v1/objects/o-w", dpkmstest.RoleAdmin, "", nil)
	assert.Equal(t, strconv.Quote("1"), resp.Header.Get("ETag"))
}
