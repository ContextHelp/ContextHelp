package http

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// A non-owner administrator holding delete:objects posts an erase
// obligation: refused (the route is the owner's), nothing erased, the
// owner's set note kept.
func TestOwnerObligations_NonOwnerAdminRefused(t *testing.T) {
	ts, _, _, drv := newGatedServerWithDriver(t, storageutil.NewTestDriver(t))
	const page = "https://example.com/obligation-nonowner"
	now := time.Now().UTC()
	require.NoError(t, drv.Objects().Create(ownerCtx(), &storage.KnowledgeObject{ID: "on-1", Type: "note", RawContent: "x", Source: page, SourceKey: page,
		ContentHash: "sha256:on-1", Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now}))
	require.NoError(t, drv.PageNotes().Put(ownerCtx(), storage.PageNote{Key: page, Note: "owner note", Version: 1, UpdatedAt: now}, ""))
	body := `{"id":"on-e","kind":"erase","subjects":["` + page + `"],"effective_at":"` + now.Format(time.RFC3339) + `","tombstone":true}`
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/obligations", strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+adminTokens[adminPersonID])
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	assert.Equal(t, http.StatusForbidden, resp.StatusCode, "%s", raw)
	_, err = drv.Objects().Get(ownerCtx(), "on-1")
	require.NoError(t, err, "nothing erased")
	n, err := drv.PageNotes().Get(ownerCtx(), page)
	require.NoError(t, err)
	assert.Equal(t, "owner note", n.Note)
}
