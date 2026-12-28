package http_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

func TestObjectExpiryAndWatchExpiryHTTP(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	srv := dpkmstest.Start(t, driver, dpkmstest.WithKeys())

	require.NoError(t, driver.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
		ID: "o-exp-1", Type: "note", Status: "active",
		RawContent: "ephemeral text", TextContent: "ephemeral text",
		CreatedAt: writeSeedTime, UpdatedAt: writeSeedTime,
	}))

	// 1. PUT /api/v1/objects/{id}/expiry with a TTL; a scope is refused and
	// changes nothing.
	for _, field := range []string{"expiry_scope", "scope"} {
		resp, body := sendJSON(t, srv, http.MethodPut, "/api/v1/objects/o-exp-1/expiry", dpkmstest.RoleAdmin, map[string]any{
			"ttl": "7d", field: "emails and phone numbers",
		})
		requirePartialRefused(t, resp, body)
	}
	before, err := driver.Objects().Get(ownerCtx(), "o-exp-1")
	require.NoError(t, err)
	require.Nil(t, before.ExpiresAt)
	resp, body := sendJSON(t, srv, http.MethodPut, "/api/v1/objects/o-exp-1/expiry", dpkmstest.RoleAdmin, map[string]any{
		"ttl": "7d",
	})
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))

	got, err := driver.Objects().Get(ownerCtx(), "o-exp-1")
	require.NoError(t, err)
	require.NotNil(t, got.ExpiresAt)

	// 2. Place hold -> DELETE /api/v1/objects/{id}/expiry returns 409 Conflict.
	resp, body = sendJSON(t, srv, http.MethodPost, "/api/v1/holds", dpkmstest.RoleAdmin, map[string]any{
		"object_id": "o-exp-1", "hold_id": "h-exp-1", "reason": "legal hold",
	})
	require.Equal(t, http.StatusCreated, resp.StatusCode, string(body))

	resp, body = sendJSON(t, srv, http.MethodDelete, "/api/v1/objects/o-exp-1/expiry", dpkmstest.RoleAdmin, nil)
	require.Equal(t, http.StatusConflict, resp.StatusCode, string(body))

	// 3. Release hold -> DELETE clears expiry.
	resp, body = sendJSON(t, srv, http.MethodDelete, "/api/v1/holds/h-exp-1?object_id=o-exp-1", dpkmstest.RoleAdmin, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))

	resp, body = sendJSON(t, srv, http.MethodDelete, "/api/v1/objects/o-exp-1/expiry", dpkmstest.RoleAdmin, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))

	got2, err := driver.Objects().Get(ownerCtx(), "o-exp-1")
	require.NoError(t, err)
	require.Nil(t, got2.ExpiresAt)
	require.Empty(t, got2.ExpiryScope)

	// 4. POST /api/v1/inbox with expires_at.
	exp := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)
	inbox := map[string]any{"content": "temporary inbox", "type": "text",
		"expires_at": exp.Format(time.RFC3339), "expiry_scope": "raw content, keep summary"}
	resp, body = sendJSON(t, srv, http.MethodPost, "/api/v1/inbox", dpkmstest.RoleAdmin, inbox)
	requirePartialRefused(t, resp, body)
	delete(inbox, "expiry_scope")
	resp, body = sendJSON(t, srv, http.MethodPost, "/api/v1/inbox", dpkmstest.RoleAdmin, inbox)
	require.Equal(t, http.StatusCreated, resp.StatusCode, string(body))
	var inboxResp struct {
		ID        string     `json:"id"`
		ExpiresAt *time.Time `json:"expires_at"`
	}
	require.NoError(t, json.Unmarshal(body, &inboxResp))
	require.NotEmpty(t, inboxResp.ID)
	require.NotNil(t, inboxResp.ExpiresAt)

	// 5. POST and PATCH /api/v1/watches with expiry_ttl.
	watch := map[string]any{"path": t.TempDir(), "expiry_ttl": "14d", "expiry_scope": "PII", "paused": true}
	resp, body = sendJSON(t, srv, http.MethodPost, "/api/v1/watches", dpkmstest.RoleAdmin, watch)
	requirePartialRefused(t, resp, body)
	delete(watch, "expiry_scope")
	resp, body = sendJSON(t, srv, http.MethodPost, "/api/v1/watches", dpkmstest.RoleAdmin, watch)
	require.Equal(t, http.StatusCreated, resp.StatusCode, string(body))
	var watchResp struct {
		ID        string `json:"id"`
		ExpiryTTL string `json:"expiry_ttl"`
	}
	require.NoError(t, json.Unmarshal(body, &watchResp))
	require.Equal(t, "14d", watchResp.ExpiryTTL)
	at := "/api/v1/watches/" + watchResp.ID
	resp, body = sendJSON(t, srv, http.MethodPatch, at, dpkmstest.RoleAdmin, map[string]any{"expiry_scope": "PII"})
	requirePartialRefused(t, resp, body)
	resp, body = sendJSON(t, srv, http.MethodPatch, at, dpkmstest.RoleAdmin, map[string]any{"expiry_scope": ""})
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
}

// requirePartialRefused checks the answer to an expiry of part of an object.
func requirePartialRefused(t *testing.T, resp *http.Response, body []byte) {
	t.Helper()
	require.Equal(t, http.StatusBadRequest, resp.StatusCode, string(body))
	require.Contains(t, string(body), "switched off")
}
