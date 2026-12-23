package cmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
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

// downKeys is a key provider that is configured but unreachable: every
// key operation fails with keys.ErrUnavailable.
type downKeys struct{ keys.Provider }

func (downKeys) Current(context.Context) (string, error) { return "", keys.ErrUnavailable }
func (downKeys) Wrap(context.Context, string, []byte, []byte) ([]byte, string, error) {
	return nil, "", keys.ErrUnavailable
}
func (downKeys) Unwrap(context.Context, string, []byte, []byte) ([]byte, error) {
	return nil, keys.ErrUnavailable
}

// An erase by source on an instance whose key is down while a sealed
// page set note is stored erases nothing, and its preview names nothing
// (exit 70, as the run): the objects stay, the command
// exits as a missing prerequisite and says to restore the key and run
// it again. With the key back, the erase removes the objects and the
// note.
func TestDeleteBySource_SealedPageNoteKeyDownErasesNothing(t *testing.T) {
	withTokenFlag(t)
	kp, err := keys.NewMemory("k1")
	require.NoError(t, err)
	db := setupTestDB(t, dpkmstest.WithKeyProvider(downKeys{kp}))
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	keyed := service.NewWithOptions(db.Driver, nil, nil, nil, "", nil, []service.Option{service.WithKeyProvider(kp)}, config.Config{})

	const page = "https://example.com/erase-cli-sealed"
	now := time.Now().UTC().Truncate(time.Second)
	o := storage.KnowledgeObject{
		ID: "o-cli-h1", Type: "note", RawContent: "quote h1", Source: page, SourceKey: page,
		Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
	}
	storage.QuoteAnchor{Exact: "quote h1"}.SetOn(&o.Metadata)
	require.NoError(t, service.EncryptObject(ctx, kp, &o, "", nil))
	require.NoError(t, db.Driver.Objects().Create(ctx, &o))
	_, err = keyed.SetPageNote(ctx, page, "SEALED-CLI-CANARY", 0)
	require.NoError(t, err)
	has, err := db.Driver.PageNotes().HasSealed(ctx)
	require.NoError(t, err)
	require.True(t, has, "fixture: the note is sealed")

	// The preview asks the erasure check, which answers the erasure's
	// refusal: it exits as a missing prerequisite and names nothing.
	out, err := db.exec("delete", "--dry-run", "--source-key", page)
	require.Error(t, err, out)
	assert.Equal(t, output.ExitPrerequisite, exitOf(err), "%v", err)
	assert.NotContains(t, out, o.ID)
	assert.NotContains(t, err.Error(), o.ID)

	out, err = db.exec("delete", "--confirm-token="+deleteToken(), "--source-key", page, "--tombstone")
	require.Error(t, err)
	assert.Equal(t, output.ExitPrerequisite, exitOf(err), "%v", err)
	assert.NotContains(t, out, "Erased")
	assert.Contains(t, err.Error(), "nothing was erased")
	var e *output.Error
	require.ErrorAs(t, err, &e)
	assert.Contains(t, e.SuggestedFix, "key provider")
	assert.Contains(t, e.SuggestedFix, "run the command again")
	_, err = db.Driver.Objects().Get(ctx, o.ID)
	require.NoError(t, err, "the object is not erased")
	has, err = db.Driver.PageNotes().HasSealed(ctx)
	require.NoError(t, err)
	assert.True(t, has, "the sealed note is not touched")
	tomb, err := db.Driver.Tombstones().Exists(ctx, page)
	require.NoError(t, err)
	assert.False(t, tomb, "no tombstone for an erase not done")

	// The key back: the same command erases the objects and the note.
	res, err := keyed.EraseBySourceKey(ctx, service.EraseBySourceOptions{SourceKey: page, Tombstone: true})
	require.NoError(t, err)
	assert.Equal(t, []string{o.ID}, res.DeletedIDs)
	assert.Equal(t, 1, res.PageNotesDeleted)
	has, err = db.Driver.PageNotes().HasSealed(ctx)
	require.NoError(t, err)
	assert.False(t, has)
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
