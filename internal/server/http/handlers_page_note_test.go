package http_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// A page's set note over PATCH /api/v1/captures/note and GET
// /api/v1/captures. The admin key is the owner's; the writer key is a
// restricted principal whose grant shows everything; the reader key has
// no write:objects.

const pageNotePath = "/api/v1/captures/note"

func storedPageNote(t *testing.T, driver storage.StorageDriver, source string) (string, bool) {
	t.Helper()
	row, err := driver.PageNotes().Get(context.Background(), source)
	if errors.Is(err, storage.ErrNotFound) {
		return "", false
	}
	require.NoError(t, err)
	return row.Note, true
}

// capturesBody reads GET /captures of hlPage as role into its keys.
func capturesBody(t *testing.T, srv *dpkmstest.Server, role string) (map[string]json.RawMessage, string) {
	t.Helper()
	resp, body := sendJSON(t, srv, http.MethodGet, "/api/v1/captures?kind=selection&source="+url.QueryEscape(hlPage), role, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	var m map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &m))
	return m, string(body)
}

func testPageSetNote(t *testing.T, fresh freshFn) {
	setup := func(t *testing.T) (*dpkmstest.Server, storage.StorageDriver) {
		t.Helper()
		srv, driver := fresh(t)
		seedHighlight(t, driver)
		return srv, driver
	}
	ownerSets := func(t *testing.T, srv *dpkmstest.Server, note string) {
		t.Helper()
		resp, body := sendJSON(t, srv, http.MethodPatch, pageNotePath, dpkmstest.RoleAdmin, map[string]any{"source": hlPage, "note": note})
		require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	}

	t.Run("a held page refuses set and clear", func(t *testing.T) {
		srv, driver := setup(t)
		ownerSets(t, srv, "HELD-NOTE-CANARY")
		resp, body := sendJSON(t, srv, http.MethodPost, "/api/v1/holds", dpkmstest.RoleAdmin, map[string]any{
			"object_id": "o-hl", "hold_id": "lh-note", "reason": "litigation hold",
		})
		require.Equal(t, http.StatusCreated, resp.StatusCode, string(body))
		for _, note := range []string{"overwrite", ""} {
			resp, body = sendJSON(t, srv, http.MethodPatch, pageNotePath, dpkmstest.RoleAdmin, map[string]any{"source": hlPage, "note": note})
			require.Equal(t, http.StatusConflict, resp.StatusCode, "note %q: %s", note, body)
			assert.Contains(t, string(body), `"hold_in_force"`)
			assert.NotContains(t, string(body), "HELD-NOTE-CANARY")
			stored, ok := storedPageNote(t, driver, hlPage)
			require.True(t, ok)
			assert.Equal(t, "HELD-NOTE-CANARY", stored, "the held note is unchanged")
		}
		resp, body = sendJSON(t, srv, http.MethodDelete, "/api/v1/holds/lh-note?object_id=o-hl&reason=settled", dpkmstest.RoleAdmin, nil)
		require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
		ownerSets(t, srv, "after release")
	})

	t.Run("owner sets, reads and clears", func(t *testing.T) {
		srv, driver := setup(t)
		resp, body := sendJSON(t, srv, http.MethodPatch, pageNotePath, dpkmstest.RoleAdmin, map[string]any{"source": hlPage, "note": "why this page"})
		require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
		assert.JSONEq(t, `{"source":"`+hlPage+`","note":"why this page","version":1}`, string(body))
		assert.Equal(t, `"1"`, resp.Header.Get("ETag"))
		note, ok := storedPageNote(t, driver, hlPage)
		require.True(t, ok)
		assert.Equal(t, "why this page", note)

		m, _ := capturesBody(t, srv, dpkmstest.RoleAdmin)
		assert.JSONEq(t, `"why this page"`, string(m["set_note"]))
		assert.JSONEq(t, `1`, string(m["set_note_version"]))

		resp, body = sendJSON(t, srv, http.MethodPatch, pageNotePath, dpkmstest.RoleAdmin, map[string]any{"source": hlPage, "note": ""})
		require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
		assert.JSONEq(t, `{"source":"`+hlPage+`","note":"","version":2}`, string(body))
		note, _ = storedPageNote(t, driver, hlPage)
		assert.Empty(t, note, "cleared: the row keeps the version, no text")
		m, _ = capturesBody(t, srv, dpkmstest.RoleAdmin)
		assert.JSONEq(t, `""`, string(m["set_note"]))
		assert.Equal(t, "owner's note", storedObject(t, driver, "o-hl").InboxNote, "the highlight's own note stays")
	})

	t.Run("If-Match conditions the write on the version", func(t *testing.T) {
		srv, driver := setup(t)
		ownerSets(t, srv, "first")
		resp, body := stanceRequest(t, srv, http.MethodPatch, pageNotePath, dpkmstest.RoleAdmin, `"1"`, map[string]any{"source": hlPage, "note": "second"})
		require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
		assert.Equal(t, `"2"`, resp.Header.Get("ETag"))

		for _, note := range []string{"lost update", ""} {
			resp, body = stanceRequest(t, srv, http.MethodPatch, pageNotePath, dpkmstest.RoleAdmin, `"1"`, map[string]any{"source": hlPage, "note": note})
			require.Equal(t, http.StatusPreconditionFailed, resp.StatusCode, string(body))
			assert.Equal(t, "PRECONDITION_FAILED", apiErrorCode(t, body))
			assert.Equal(t, map[string]any{"version": float64(2)}, errorDetails(t, body))
			assert.Equal(t, `"2"`, resp.Header.Get("ETag"))
		}
		resp, body = stanceRequest(t, srv, http.MethodPatch, pageNotePath, dpkmstest.RoleAdmin, "two", map[string]any{"source": hlPage, "note": "x"})
		require.Equal(t, http.StatusBadRequest, resp.StatusCode, string(body))
		assert.Equal(t, "INVALID_REQUEST", apiErrorCode(t, body))
		stored, _ := storedPageNote(t, driver, hlPage)
		assert.Equal(t, "second", stored)
	})

	t.Run("restricted viewer reads no set note", func(t *testing.T) {
		srv, _ := setup(t)
		ownerSets(t, srv, "the owner's set note")
		m, body := capturesBody(t, srv, dpkmstest.RoleWriter)
		for _, key := range []string{"set_note", "set_note_version", "set_note_unavailable"} {
			assert.NotContains(t, m, key)
		}
		assert.NotContains(t, body, "the owner's set note")
		assert.Contains(t, body, "o-hl", "the viewer still gets the highlight")
	})

	t.Run("rejects", func(t *testing.T) {
		srv, driver := setup(t)
		ownerSets(t, srv, "kept")
		for _, tc := range []struct {
			name   string
			body   any
			status int
			code   string
		}{
			{"no source", map[string]any{"note": "x"}, http.StatusBadRequest, "INVALID_PARAM"},
			{"source too long", map[string]any{"source": "https://example.com/" + strings.Repeat("a", 9<<10), "note": "x"}, http.StatusBadRequest, "INVALID_PARAM"},
			{"no note", map[string]any{"source": hlPage}, http.StatusBadRequest, "INVALID_REQUEST"},
			{"null note", `{"source": "` + hlPage + `", "note": null}`, http.StatusBadRequest, "INVALID_REQUEST"},
			{"note not a string", map[string]any{"source": hlPage, "note": 1}, http.StatusBadRequest, "INVALID_REQUEST"},
			{"unknown field", map[string]any{"source": hlPage, "note": "x", "highlight_color": "pink"}, http.StatusBadRequest, "INVALID_REQUEST"},
			{"page without highlights", map[string]any{"source": "https://example.com/bare", "note": "x"}, http.StatusNotFound, "NOT_FOUND"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				resp, body := sendJSON(t, srv, http.MethodPatch, pageNotePath, dpkmstest.RoleAdmin, tc.body)
				require.Equal(t, tc.status, resp.StatusCode, string(body))
				assert.Equal(t, tc.code, apiErrorCode(t, body))
			})
		}
		note, _ := storedPageNote(t, driver, hlPage)
		assert.Equal(t, "kept", note)
		_, ok := storedPageNote(t, driver, "https://example.com/bare")
		assert.False(t, ok)
	})

	t.Run("a key without write:objects is refused", func(t *testing.T) {
		srv, driver := setup(t)
		ownerSets(t, srv, "kept")
		readOnly := mintOwnerKey(t, driver, authn.ScopeReadObjects)
		for _, note := range []string{"x", ""} {
			body := map[string]any{"source": hlPage, "note": note}
			resp, out := sendJSON(t, srv, http.MethodPatch, pageNotePath, dpkmstest.RoleReader, body)
			assertInsufficientScope(t, resp, out, authn.ScopeWriteObjects)
			resp, out = sendWithToken(t, srv, http.MethodPatch, pageNotePath, readOnly, body)
			assertInsufficientScope(t, resp, out, authn.ScopeWriteObjects)
		}
		note, _ := storedPageNote(t, driver, hlPage)
		assert.Equal(t, "kept", note)
	})

	t.Run("an owner key with write:objects edits", func(t *testing.T) {
		srv, driver := setup(t)
		key := mintOwnerKey(t, driver, authn.ScopeReadObjects, authn.ScopeWriteObjects, authn.ScopeReadJobs)
		resp, body := sendWithToken(t, srv, http.MethodPatch, pageNotePath, key, map[string]any{"source": hlPage, "note": "from the browser"})
		require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
		note, _ := storedPageNote(t, driver, hlPage)
		assert.Equal(t, "from the browser", note)
	})

	t.Run("restricted caller never overwrites the owner's note", func(t *testing.T) {
		srv, driver := setup(t)
		ownerSets(t, srv, "the owner's set note")
		for name, note := range map[string]string{"set": "writer's note", "clear": "", "same": "the owner's set note"} {
			t.Run(name, func(t *testing.T) {
				resp, body := sendJSON(t, srv, http.MethodPatch, pageNotePath, dpkmstest.RoleWriter, map[string]any{"source": hlPage, "note": note})
				require.Equal(t, http.StatusForbidden, resp.StatusCode, string(body))
				assert.Equal(t, "OWNER_ONLY_FIELD", apiErrorCode(t, body))
				assert.Equal(t, map[string]any{"field": "note"}, errorDetails(t, body))
				assert.NotContains(t, string(body), "the owner's set note")
				stored, ok := storedPageNote(t, driver, hlPage)
				require.True(t, ok)
				assert.Equal(t, "the owner's set note", stored)
			})
		}
	})
}
