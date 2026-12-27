package http_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// Setting a selective expiry that can reach the content of an object with
// an original warns that the file goes too.
func TestSetObjectExpiry_WarnsOfOriginalDeletion(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	srv := dpkmstest.Start(t, driver, dpkmstest.WithKeys())
	for _, id := range []string{"o-with", "o-without"} {
		obj := &storage.KnowledgeObject{ID: id, Type: "image", Status: "active", RawContent: "text",
			CreatedAt: writeSeedTime, UpdatedAt: writeSeedTime}
		if id == "o-with" {
			require.NoError(t, blob.AttachOriginal(obj, blob.DescribeOriginal(nil, "bytes", "image/png", "a.png"), ""))
		}
		require.NoError(t, driver.Objects().Create(ownerCtx(), obj))
	}

	for _, tc := range []struct {
		id, scope string
		warned    bool
	}{
		{"o-with", "emails", true},
		{"o-with", "raw content", true},
		{"o-with", "salary figures", true},
		{"o-with", "metadata", false},
		{"o-with", "inbox note", false},
		{"o-with", "", false},
		{"o-without", "emails", false},
	} {
		resp, body := sendJSON(t, srv, http.MethodPut, "/api/v1/objects/"+tc.id+"/expiry", dpkmstest.RoleAdmin,
			map[string]any{"ttl": "7d", "expiry_scope": tc.scope})
		require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
		var got struct {
			Warning string `json:"warning"`
		}
		require.NoError(t, json.Unmarshal(body, &got))
		if tc.warned {
			assert.Contains(t, got.Warning, "original file", "%s %q", tc.id, tc.scope)
		} else {
			assert.Empty(t, got.Warning, "%s %q", tc.id, tc.scope)
		}
	}
}
