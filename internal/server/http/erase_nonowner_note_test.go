package http

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// A non-owner administrator holding delete:objects erases by the
// address of a page whose set note is the owner's: the note is kept,
// the answer counts no note, and a hold on a capture it does not match
// is neither its refusal nor named to it.
func TestEraseBySource_NonOwnerAdminLeavesPageNote(t *testing.T) {
	ts, _, _, drv := newGatedServerWithDriver(t, storageutil.NewTestDriver(t))
	const page = "https://example.com/nonowner-erase"
	token := adminTokens[adminPersonID]
	erase := func() (*http.Response, []byte) {
		return gatedDoAs(t, token, http.MethodDelete, ts.URL+"/api/v1/objects/by-source?source_key="+url.QueryEscape(page))
	}
	noteKept := func() {
		t.Helper()
		n, err := drv.PageNotes().Get(ownerCtx(), page)
		require.NoError(t, err, "the owner's note is kept")
		assert.Equal(t, "owner note", n.Note)
	}
	require.NoError(t, drv.PageNotes().Put(ownerCtx(), storage.PageNote{Key: page, Note: "owner note", Version: 1, UpdatedAt: time.Now()}, ""))

	resp, body := erase()
	require.Equal(t, http.StatusOK, resp.StatusCode, "%s", body)
	var res struct {
		PageNotesDeleted int `json:"page_notes_deleted"`
	}
	require.NoError(t, json.Unmarshal(body, &res))
	assert.Zero(t, res.PageNotesDeleted, "the answer claims no note")
	noteKept()

	now := time.Now()
	require.NoError(t, drv.Objects().Create(ownerCtx(), &storage.KnowledgeObject{ID: "nh-hid", Type: "contact", RawContent: "x", Source: page,
		ContentHash: "sha256:nh-hid", Status: storage.ObjectStatusInbox, CreatedAt: now, UpdatedAt: now}))
	_, perr := drv.Holds().Place(ownerCtx(), &storage.ObjectHold{ObjectID: "nh-hid", HoldID: "lh-secret", Source: "bos", Reason: "secret case", PlacedBy: "bos", PlacedAt: now})
	require.NoError(t, perr)
	resp, body = erase()
	assert.Equal(t, http.StatusOK, resp.StatusCode, "%s", body)
	for _, hidden := range []string{"nh-hid", "lh-secret", "secret case", "owner note"} {
		assert.NotContains(t, string(body), hidden)
	}
	noteKept()
}
