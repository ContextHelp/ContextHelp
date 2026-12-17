package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
)

// cliEvaFixturesDir is the eva fixture tree, relative to this package.
var cliEvaFixturesDir = filepath.Join("..", "..", "..", "test", "integration", "testdata", "eva-fixtures")

var (
	cliEvaUUID = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	cliEvaTime = regexp.MustCompile(`"\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})"`)
	cliEvaHost = regexp.MustCompile(`http://127\.0\.0\.1:\d+`)
)

// normalizeCLIFixture makes a CLI answer stable: UUIDs numbered in order
// of appearance, every timestamp one fixed instant, a loopback fixture
// server on port 0; indented as the other fixtures are.
func normalizeCLIFixture(t *testing.T, raw string) []byte {
	t.Helper()
	ids := map[string]string{}
	s := cliEvaUUID.ReplaceAllStringFunc(raw, func(u string) string {
		if v, ok := ids[u]; ok {
			return v
		}
		ids[u] = fmt.Sprintf("00000000-0000-4000-8000-%012d", len(ids)+1)
		return ids[u]
	})
	s = cliEvaTime.ReplaceAllString(s, `"2026-01-01T09:00:00Z"`)
	s = cliEvaHost.ReplaceAllString(s, "http://127.0.0.1:0")
	var v any
	require.NoError(t, json.Unmarshal([]byte(s), &v), s)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	require.NoError(t, enc.Encode(v))
	return buf.Bytes()
}

// checkCLIFixture compares the CLI's answer with the committed fixture
// name, or rewrites it under EVA_RECORD=1. make eva then checks the
// CLI's output against the route's contract too.
func checkCLIFixture(t *testing.T, name, raw string) {
	t.Helper()
	got := normalizeCLIFixture(t, raw)
	path := filepath.Join(cliEvaFixturesDir, name)
	if os.Getenv("EVA_RECORD") == "1" {
		require.NoError(t, os.WriteFile(path, got, 0o600))
		return
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err, "record with EVA_RECORD=1 go test -tags fts5 ./cmd/ctxt/cmd/ -run TestCaptureCLIEvaFixtures")
	require.Equal(t, string(want), string(got), "%s: the CLI's answer changed; re-record with EVA_RECORD=1", name)
}

// The capture subcommands' JSON, as the owner gets it, is recorded as
// one extra fixture per route contract (<contract>.cli-owner.json).
func TestCaptureCLIEvaFixtures(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<html><head><title>Otters</title></head><body><p>Otters hold hands while they sleep.</p></body></html>")
	}))
	defer page.Close()

	run := func(db *testDB, stdin string, args ...string) string {
		t.Helper()
		out, stderr, err := db.execIO(t, stdin, append(args, "--format", "json")...)
		require.NoError(t, err, out+stderr)
		return out
	}

	db := setupTestDB(t, dpkmstest.WithPrivateFetch())
	checkCLIFixture(t, "capture-page.cli-owner.json",
		run(db, "Otters hold hands.", "capture", "page", "https://example.com/otters", "--stdin", "--pipeline", "text.short"))
	checkCLIFixture(t, "capture-selection.cli-owner.json",
		run(db, "a passage", "capture", "selection", "https://example.com/otters", "--stdin", "--pipeline", "text.short"))
	checkCLIFixture(t, "capture-element.cli-owner.json",
		run(db, `[{"selector":"#main","content":"element text","heading":"Otters"},{"selector":"#more","content":"more text"}]`,
			"capture", "element", "https://example.com/otters", "--elements-file", "-", "--pipeline", "text.short"))
	checkCLIFixture(t, "capture-item.cli-owner.json",
		run(db, "an item", "capture", "item", "--list-url", "https://papers.example.com/search",
			"--source", "https://papers.example.com/p/1", "--stdin", "--pipeline", "text.short"))
	checkCLIFixture(t, "capture-preview.cli-owner.json", run(db, "", "capture", "preview", page.URL+"/otters"))

	// A fresh instance holding one capture: its jobs list in one order.
	one := setupTestDB(t)
	run(one, "", "capture", "page", "https://example.com/recent", "--pipeline", "text.short")
	checkCLIFixture(t, "capture-recent.cli-owner.json", run(one, "", "capture", "recent"))
}
