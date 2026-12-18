package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// A highlight's note and colour over PATCH /api/v1/objects/{id}. The
// admin key is the owner's; the writer key is a restricted principal
// whose grant shows everything; the reader key has no write:objects.

const hlPage = "https://example.com/highlighted"

// seedHighlight stores o-hl, a highlight of hlPage carrying the owner's
// note.
func seedHighlight(t *testing.T, driver storage.StorageDriver) {
	t.Helper()
	o := &storage.KnowledgeObject{
		ID: "o-hl", Type: "note", Status: "active", Source: hlPage, ContentHash: "sha256:o-hl",
		RawContent: "the quoted words", TextContent: "the quoted words", InboxNote: "owner's note",
		CreatedAt: writeSeedTime, UpdatedAt: writeSeedTime,
	}
	storage.QuoteAnchor{Exact: "the quoted words", Prefix: "before ", Suffix: " after"}.SetOn(&o.Metadata)
	require.NoError(t, driver.Objects().Create(ownerCtx(), o))
}

func errorDetails(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var env struct {
		Error struct {
			Details map[string]any `json:"details"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(body, &env), string(body))
	return env.Error.Details
}

func testHighlightNoteAndColor(t *testing.T, fresh freshFn) {
	setup := func(t *testing.T) (*dpkmstest.Server, storage.StorageDriver) {
		t.Helper()
		srv, driver := fresh(t)
		seedHighlight(t, driver)
		return srv, driver
	}

	t.Run("owner sets and clears note and colour", func(t *testing.T) {
		srv, driver := setup(t)
		resp, body := sendJSON(t, srv, http.MethodPatch, "/api/v1/objects/o-hl", dpkmstest.RoleAdmin,
			map[string]any{"note": "a sharper note", "highlight_color": "pink"})
		require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
		var got map[string]any
		require.NoError(t, json.Unmarshal(body, &got))
		assert.Equal(t, "a sharper note", got["inbox_note"])
		assert.Equal(t, "pink", got["highlight_color"])
		stored := storedObject(t, driver, "o-hl")
		assert.Equal(t, "a sharper note", stored.InboxNote)
		require.NotNil(t, stored.HighlightColor)
		assert.Equal(t, storage.HighlightPink, *stored.HighlightColor)
		assert.Equal(t, strconv.Quote(strconv.FormatInt(stored.Version, 10)), resp.Header.Get("ETag"))

		resp, body = sendJSON(t, srv, http.MethodPatch, "/api/v1/objects/o-hl", dpkmstest.RoleAdmin,
			`{"note": "", "highlight_color": null}`)
		require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
		got = map[string]any{}
		require.NoError(t, json.Unmarshal(body, &got))
		assert.NotContains(t, got, "inbox_note")
		assert.NotContains(t, got, "highlight_color")
		stored = storedObject(t, driver, "o-hl")
		assert.Empty(t, stored.InboxNote)
		assert.Nil(t, stored.HighlightColor)
	})

	t.Run("owner's highlight rows carry the colour", func(t *testing.T) {
		srv, _ := setup(t)
		resp, body := sendJSON(t, srv, http.MethodPatch, "/api/v1/objects/o-hl", dpkmstest.RoleAdmin, map[string]any{"highlight_color": "cyan"})
		require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
		path := "/api/v1/captures?kind=selection&source=" + url.QueryEscape(hlPage)

		resp, body = sendJSON(t, srv, http.MethodGet, path, dpkmstest.RoleAdmin, nil)
		require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
		var page struct {
			Data []map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(body, &page))
		require.Len(t, page.Data, 1)
		assert.Equal(t, "cyan", page.Data[0]["highlight_color"])

		resp, body = sendJSON(t, srv, http.MethodGet, path, dpkmstest.RoleWriter, nil)
		require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
		assert.NotContains(t, string(body), "highlight_color")
		assert.NotContains(t, string(body), "cyan")
		assert.NotContains(t, string(body), "owner's note")
	})

	t.Run("rejects", func(t *testing.T) {
		srv, driver := setup(t)
		before := storedObject(t, driver, "o-hl")
		for _, tc := range []struct {
			name, path string
			body       any
			status     int
			code       string
		}{
			{"colour outside the set", "/api/v1/objects/o-hl", map[string]any{"highlight_color": "red"}, http.StatusBadRequest, "INVALID_REQUEST"},
			{"colour in another case", "/api/v1/objects/o-hl", map[string]any{"highlight_color": "Pink"}, http.StatusBadRequest, "INVALID_REQUEST"},
			{"colour not a string", "/api/v1/objects/o-hl", map[string]any{"highlight_color": 1}, http.StatusBadRequest, "INVALID_REQUEST"},
			{"note not a string", "/api/v1/objects/o-hl", map[string]any{"note": []string{"x"}}, http.StatusBadRequest, "INVALID_REQUEST"},
			{"colour on an object that is not a highlight", "/api/v1/objects/o-w", map[string]any{"highlight_color": "yellow"}, http.StatusBadRequest, "INVALID_REQUEST"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				resp, body := sendJSON(t, srv, http.MethodPatch, tc.path, dpkmstest.RoleAdmin, tc.body)
				require.Equal(t, tc.status, resp.StatusCode, string(body))
				assert.Equal(t, tc.code, apiErrorCode(t, body))
			})
		}
		after := storedObject(t, driver, "o-hl")
		assert.Equal(t, before.Version, after.Version, "a rejected patch wrote")
		assert.Nil(t, storedObject(t, driver, "o-w").HighlightColor)
	})

	t.Run("stale if-match", func(t *testing.T) {
		srv, driver := setup(t)
		before := storedObject(t, driver, "o-hl")
		raw, err := json.Marshal(map[string]any{"note": "late", "highlight_color": "yellow"})
		require.NoError(t, err)
		req, err := http.NewRequest(http.MethodPatch, srv.URL+"/api/v1/objects/o-hl", bytes.NewReader(raw))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+srv.Token(dpkmstest.RoleAdmin))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("If-Match", strconv.Quote(strconv.FormatInt(before.Version+4, 10)))
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		require.Equal(t, http.StatusPreconditionFailed, resp.StatusCode, string(body))
		after := storedObject(t, driver, "o-hl")
		assert.Equal(t, "owner's note", after.InboxNote)
		assert.Nil(t, after.HighlightColor)
	})

	t.Run("if-match: owner only", func(t *testing.T) {
		srv, driver := setup(t)
		before := storedObject(t, driver, "o-hl")
		ifMatch := func(role string, version int64) (*http.Response, []byte) {
			t.Helper()
			req, err := http.NewRequest(http.MethodPatch, srv.URL+"/api/v1/objects/o-hl", bytes.NewReader([]byte(`{"subtype":"note.long"}`)))
			require.NoError(t, err)
			req.Header.Set("Authorization", "Bearer "+srv.Token(role))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("If-Match", strconv.Quote(strconv.FormatInt(version, 10)))
			resp, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			return resp, body
		}

		// A restricted principal's If-Match is refused whatever version
		// it names, the current one included: the version is the
		// owner's, and the refusal tells none.
		for _, version := range []int64{before.Version, before.Version + 4} {
			resp, body := ifMatch(dpkmstest.RoleWriter, version)
			require.Equal(t, http.StatusForbidden, resp.StatusCode, string(body))
			assert.Equal(t, "OWNER_ONLY_FIELD", apiErrorCode(t, body))
			assert.Equal(t, map[string]any{"field": "version"}, errorDetails(t, body))
			assert.Contains(t, string(body), "If-Match")
			assert.Empty(t, resp.Header.Get("ETag"))
			for _, v := range []int64{before.Version, version} {
				assert.NotContains(t, string(body), strconv.FormatInt(v, 10))
				for name, values := range resp.Header {
					if name == "Content-Length" {
						continue
					}
					for _, value := range values {
						assert.NotContains(t, []string{strconv.FormatInt(v, 10), strconv.Quote(strconv.FormatInt(v, 10))}, value, name)
					}
				}
			}
			after := storedObject(t, driver, "o-hl")
			assert.Equal(t, before.Version, after.Version, "a refused patch wrote")
			assert.Equal(t, before.Subtype, after.Subtype)
		}

		// The owner keeps If-Match: a stale version is a 412 naming the
		// current one, the current version goes through.
		resp, body := ifMatch(dpkmstest.RoleAdmin, before.Version+4)
		require.Equal(t, http.StatusPreconditionFailed, resp.StatusCode, string(body))
		assert.Equal(t, map[string]any{"version": float64(before.Version)}, errorDetails(t, body))
		assert.Equal(t, strconv.Quote(strconv.FormatInt(before.Version, 10)), resp.Header.Get("ETag"))
		resp, body = ifMatch(dpkmstest.RoleAdmin, before.Version)
		require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
		after := storedObject(t, driver, "o-hl")
		assert.Equal(t, "note.long", after.Subtype)
		assert.Equal(t, "owner's note", after.InboxNote)
		assert.Equal(t, strconv.Quote(strconv.FormatInt(after.Version, 10)), resp.Header.Get("ETag"))
	})

	t.Run("a key without write:objects is refused", func(t *testing.T) {
		srv, driver := setup(t)
		readOnly := mintOwnerKey(t, driver, authn.ScopeReadObjects)
		for _, body := range []map[string]any{{"note": "x"}, {"highlight_color": "pink"}} {
			resp, out := sendJSON(t, srv, http.MethodPatch, "/api/v1/objects/o-hl", dpkmstest.RoleReader, body)
			assertInsufficientScope(t, resp, out, authn.ScopeWriteObjects)
			resp, out = sendWithToken(t, srv, http.MethodPatch, "/api/v1/objects/o-hl", readOnly, body)
			assertInsufficientScope(t, resp, out, authn.ScopeWriteObjects)
		}
		after := storedObject(t, driver, "o-hl")
		assert.Equal(t, "owner's note", after.InboxNote)
		assert.Nil(t, after.HighlightColor)
	})

	t.Run("an owner key with write:objects edits", func(t *testing.T) {
		srv, driver := setup(t)
		key := mintOwnerKey(t, driver, authn.ScopeReadObjects, authn.ScopeWriteObjects, authn.ScopeReadJobs)
		resp, body := sendWithToken(t, srv, http.MethodPatch, "/api/v1/objects/o-hl", key, map[string]any{"note": "from the browser", "highlight_color": "yellow"})
		require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
		after := storedObject(t, driver, "o-hl")
		assert.Equal(t, "from the browser", after.InboxNote)
		assert.Equal(t, storage.HighlightYellow, *after.HighlightColor)
	})

	t.Run("restricted caller", func(t *testing.T) {
		srv, driver := setup(t)
		resp, body := sendJSON(t, srv, http.MethodPatch, "/api/v1/objects/o-hl", dpkmstest.RoleAdmin, map[string]any{"highlight_color": "pink"})
		require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
		before := storedObject(t, driver, "o-hl")

		for _, tc := range []struct {
			name, field string
			body        any
		}{
			{"note", "note", map[string]any{"note": "writer's note"}},
			{"clear note", "note", map[string]any{"note": ""}},
			{"colour", "highlight_color", map[string]any{"highlight_color": "yellow"}},
			{"clear colour", "highlight_color", `{"highlight_color": null}`},
			{"subtype and note", "note", map[string]any{"subtype": "note.long", "note": "writer's note"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				resp, body := sendJSON(t, srv, http.MethodPatch, "/api/v1/objects/o-hl", dpkmstest.RoleWriter, tc.body)
				require.Equal(t, http.StatusForbidden, resp.StatusCode, string(body))
				assert.Equal(t, "OWNER_ONLY_FIELD", apiErrorCode(t, body))
				assert.Equal(t, tc.field, errorDetails(t, body)["field"])
				after := storedObject(t, driver, "o-hl")
				assert.Equal(t, before.Version, after.Version, "a refused patch wrote")
				assert.Equal(t, "owner's note", after.InboxNote)
				assert.Equal(t, before.HighlightColor, after.HighlightColor)
			})
		}

		// A field the writer may edit goes through and keeps the owner's
		// note and colour; the writer's answer carries neither.
		resp, body = sendJSON(t, srv, http.MethodPatch, "/api/v1/objects/o-hl", dpkmstest.RoleWriter, map[string]any{"subtype": "note.long"})
		require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
		assert.NotContains(t, string(body), "owner's note")
		assert.NotContains(t, string(body), "highlight_color")
		after := storedObject(t, driver, "o-hl")
		assert.Equal(t, "note.long", after.Subtype)
		assert.Equal(t, "owner's note", after.InboxNote)
		require.NotNil(t, after.HighlightColor)
		assert.Equal(t, storage.HighlightPink, *after.HighlightColor)

		resp, body = sendJSON(t, srv, http.MethodGet, "/api/v1/objects/o-hl", dpkmstest.RoleWriter, nil)
		require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
		assert.NotContains(t, string(body), "owner's note")
		assert.NotContains(t, string(body), "highlight_color")
	})
}

// mintOwnerKey mints a key for the instance owner narrowed to scopes.
func mintOwnerKey(t *testing.T, driver storage.StorageDriver, scopes ...authn.Scope) string {
	t.Helper()
	secret, _, err := authn.NewKeysOver(driver.Auth(), nil).Mint(context.Background(), authn.MintKey{
		PrincipalID: dpkmstest.PrincipalAdmin, Name: "narrow owner key", Scopes: scopes,
	})
	require.NoError(t, err)
	return secret
}

func sendWithToken(t *testing.T, srv *dpkmstest.Server, method, path, token string, body any) (*http.Response, []byte) {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	req, err := http.NewRequest(method, srv.URL+path, bytes.NewReader(raw))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp, out
}
