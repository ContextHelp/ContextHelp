package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// againstInstance starts an in-process dpkms and returns a runner for
// dpkms commands pinned to it with --server-url.
func againstInstance(t *testing.T) func(args ...string) (string, error) {
	t.Helper()
	srv := dpkmstest.Start(t, storageutil.NewTestDriver(t))
	db := setupTestDB(t)
	return func(args ...string) (string, error) {
		return db.run(append([]string{"--server-url", srv.URL}, args...)...)
	}
}

// The pipeline commands against a real instance: create, show, list,
// archive, unarchive, enqueue and remove, each through its own route.
func TestPipelineCommands_AgainstInstance(t *testing.T) {
	run := againstInstance(t)
	file := filepath.Join(t.TempDir(), "mine.json")
	require.NoError(t, os.WriteFile(file, []byte(`{"name":"route-reach","description":"d","steps":[{"name":"tagger"}]}`), 0o600))

	out, err := run("pipeline", "create", file, "--note", "test pipeline")
	require.NoError(t, err, out)
	var created map[string]string
	require.NoError(t, json.Unmarshal([]byte(out), &created), out)
	assert.NotEmpty(t, created["id"])

	out, err = run("pipeline", "show", "route-reach")
	require.NoError(t, err, out)
	assert.Contains(t, out, "route-reach")

	out, err = run("pipeline", "list", "--name", "route-reach")
	require.NoError(t, err, out)
	assert.Contains(t, out, "route-reach")

	out, err = run("pipeline", "archive", "route-reach", "--note", "retire it")
	require.NoError(t, err, out)

	out, err = run("pipeline", "unarchive", "route-reach", "--note", "bring it back")
	require.NoError(t, err, out)

	content := filepath.Join(t.TempDir(), "note.txt")
	require.NoError(t, os.WriteFile(content, []byte("some words to process"), 0o600))
	out, err = run("pipeline", "enqueue", content, "--pipeline", "text.short")
	require.NoError(t, err, out)
	var queued map[string]string
	require.NoError(t, json.Unmarshal([]byte(out), &queued), out)
	assert.NotEmpty(t, queued["job_id"])

	out, err = run("pipeline", "remove", "route-reach", "--note", "done with it")
	require.NoError(t, err, out)
	out, err = run("pipeline", "list", "--name", "route-reach", "--include-archived")
	require.NoError(t, err, out)
	assert.NotContains(t, out, "route-reach", "removed pipeline still listed")
}

// The step commands against a real instance: install from a local
// directory, list, uninstall; and the registry verbs against a local
// manifest server.
func TestStepCommands_AgainstInstance(t *testing.T) {
	run := againstInstance(t)
	dir := t.TempDir()
	skill := "---\nname: reach-step\nversion: 1.0.0\nexecution:\n  type: external\n  executable: run.sh\n---\n\ntest step\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(skill), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "run.sh"), []byte("#!/bin/sh\ncat\n"), 0o700)) // #nosec G306 -- test step executable

	out, err := run("pipeline", "step", "install", "reach-step", "--path", dir)
	require.NoError(t, err, out)
	out, err = run("pipeline", "step", "list")
	require.NoError(t, err, out)
	assert.Contains(t, out, "reach-step")
	out, err = run("pipeline", "step", "show", "reach-step")
	require.NoError(t, err, out)
	assert.Contains(t, out, "reach-step")
	assert.Contains(t, out, "1.0.0")
	out, err = run("pipeline", "step", "uninstall", "reach-step")
	require.NoError(t, err, out)
	out, err = run("pipeline", "step", "list")
	require.NoError(t, err, out)
	assert.NotContains(t, out, "reach-step", "uninstalled step still listed")

	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"local","version":"1","steps":[]}`))
	}))
	t.Cleanup(registry.Close)
	out, err = run("pipeline", "step", "registry", "add", "local", registry.URL)
	require.NoError(t, err, out)
	out, err = run("pipeline", "step", "registry", "list")
	require.NoError(t, err, out)
	assert.True(t, strings.Contains(out, registry.URL) || strings.Contains(out, "local"), "registry listed: %s", out)
	// The registry URL rides in one path segment: its slashes are
	// escaped, or the route never matches.
	out, err = run("pipeline", "step", "registry", "update", registry.URL)
	require.NoError(t, err, out)
}
