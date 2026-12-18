package http

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestEvaProfileWriteFixtures records the profile-create-*,
// profile-patch-* and profile-delete-* eva fixtures from the handlers
// through the router, over an instance config file the profile writer
// edits. A row's version is a hash of the row, so the answers are
// deterministic. Re-record after changing a profile write answer:
//
//	EVA_RECORD=1 go test -tags fts5 ./internal/server/http/ -run TestEvaProfileWriteFixtures
//
// Without the flag the test fails when a committed fixture differs.
func TestEvaProfileWriteFixtures(t *testing.T) {
	e := newProfileWriteEnv(t, RouterConfig{})
	fixtures := map[string][]byte{}
	var order []string
	keep := func(name string, code, want int, body []byte) {
		t.Helper()
		require.Equal(t, want, code, "%s: %s", name, body)
		fixtures[name] = body
		order = append(order, name)
	}

	rec := e.do(t, http.MethodPost, "/api/v1/profiles", `{"name":"research","description":"Research notes","tags":["papers","reading"],"default":true}`, "")
	keep("profile-create-default.json", rec.Code, http.StatusCreated, rec.Body.Bytes())
	rec = e.do(t, http.MethodPost, "/api/v1/profiles", `{"name":"acme:writer"}`, "")
	keep("profile-create-placeholder.json", rec.Code, http.StatusCreated, rec.Body.Bytes())

	read := e.rowETag(t, "ops", "")
	rec = e.do(t, http.MethodPatch, "/api/v1/profiles/ops", `{"description":"Operations","tags":["pager"]}`, "", "If-Match", strconv.Quote(read))
	keep("profile-patch-fields.json", rec.Code, http.StatusOK, rec.Body.Bytes())
	rec = e.do(t, http.MethodPatch, "/api/v1/profiles/ops", `{"description":"","tags":[],"default":true}`, "")
	keep("profile-patch-cleared.json", rec.Code, http.StatusOK, rec.Body.Bytes())

	rec = e.do(t, http.MethodDelete, "/api/v1/profiles/home", "", "")
	keep("profile-delete-confirm.json", rec.Code, http.StatusPreconditionRequired, rec.Body.Bytes())
	rec = e.do(t, http.MethodDelete, "/api/v1/profiles/home", "", "", "If-Match", `"0123456789abcdef0123456789abcdef"`)
	keep("profile-delete-stale.json", rec.Code, http.StatusPreconditionFailed, rec.Body.Bytes())

	record := os.Getenv("EVA_RECORD") == "1"
	for _, name := range order {
		var v any
		require.NoError(t, json.Unmarshal(bytes.TrimSpace(fixtures[name]), &v))
		got, err := json.MarshalIndent(v, "", "  ")
		require.NoError(t, err)
		got = append(got, '\n')
		path := filepath.Join(evaFixturesDir, name)
		if record {
			require.NoError(t, os.WriteFile(path, got, 0o600))
			continue
		}
		want, err := os.ReadFile(path)
		require.NoError(t, err, "missing fixture; record with EVA_RECORD=1")
		assert.Equal(t, string(want), string(got), "%s is stale; re-record with EVA_RECORD=1", name)
	}
}
