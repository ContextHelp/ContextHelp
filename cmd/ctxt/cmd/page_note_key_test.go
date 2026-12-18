package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/console/output"
)

// cannedInstance serves one answer for method and path, and points the
// test database's client config at it.
func cannedInstance(t *testing.T, db *testDB, method, path string, status int, body any) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc(method+" "+path, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	require.NoError(t, os.MkdirAll(filepath.Dir(db.ClientConfigPath), 0o700))
	require.NoError(t, os.WriteFile(db.ClientConfigPath, []byte("server:\n  urls:\n    - "+srv.URL+"\n"), 0o600))
}

// An erase by source whose sealed page set note the instance could not
// reach (its key unavailable) is not reported as done: the command
// warns and exits non-zero, saying to erase again once the key is back.
func TestDeleteBySource_SealedPageNoteUnavailableExitsNonZero(t *testing.T) {
	withTokenFlag(t)
	db := setupTestDB(t)
	cannedInstance(t, db, http.MethodDelete, "/api/v1/objects/by-source", http.StatusOK, map[string]any{
		"source_key": "https://example.com/p#sel:1", "matched_ids": []string{"o1"}, "deleted_ids": []string{"o1"},
		"page_notes_deleted": 0, "sealed_page_notes_unavailable": true,
	})
	out, err := db.exec("delete", "--confirm-token="+deleteToken(), "--source-key", "https://example.com/p#sel:1")
	require.Error(t, err)
	assert.Equal(t, output.ExitPrerequisite, exitOf(err), "%v", err)
	assert.Contains(t, out, "Erased 1 object(s)")
	assert.Contains(t, out, "warning: a sealed page set note may be left")
	var e *output.Error
	require.ErrorAs(t, err, &e)
	assert.Contains(t, e.SuggestedFix, "run the erase again once the key is back")
}

// A set note edit the instance refuses for want of its key (503
// KEY_UNAVAILABLE) exits as a missing prerequisite and says what to do.
func TestEditPage_KeyUnavailableSaysWhatToDo(t *testing.T) {
	db := setupTestDB(t)
	cannedInstance(t, db, http.MethodPatch, "/api/v1/captures/note", http.StatusServiceUnavailable, map[string]any{
		"error": map[string]any{"code": "KEY_UNAVAILABLE", "message": "the page's set note is sealed and the key is unavailable: nothing was written"},
	})
	for _, args := range [][]string{{"--note", "x"}, {"--clear-note"}} {
		_, err := db.exec(append([]string{"edit", "--page", "https://example.com/p"}, args...)...)
		require.Error(t, err)
		assert.Equal(t, output.ExitPrerequisite, exitOf(err), "%v: %v", args, err)
		var e *output.Error
		require.ErrorAs(t, err, &e)
		assert.Contains(t, e.SuggestedFix, "key provider")
		assert.Contains(t, e.SuggestedFix, "run the command again")
	}
}
