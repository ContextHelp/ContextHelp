package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// execIO runs a command against db with stdin fed from stdin ("" leaves
// it alone) and returns stdout and stderr apart.
func (db *testDB) execIO(t *testing.T, stdin string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	pipeStdin(t, stdin)
	r, w, perr := os.Pipe()
	require.NoError(t, perr)
	orig := os.Stderr
	os.Stderr = w
	done := make(chan []byte, 1)
	go func() { b, _ := io.ReadAll(r); done <- b }()
	stdout, err = db.exec(args...)
	_ = w.Close()
	os.Stderr = orig
	return stdout, string(<-done), err
}

// tempText writes body to name in a fresh temp dir and returns its path.
func tempText(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
	return p
}

// jobIDIn is the job id a capture printed ("Job ID: <id>").
func jobIDIn(t *testing.T, out string) string {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if v, ok := strings.CutPrefix(line, "Job ID: "); ok {
			return strings.TrimSpace(v)
		}
	}
	t.Fatalf("no job id in output: %s", out)
	return ""
}

func jobOf(t *testing.T, db *testDB, id string) *storage.Job {
	t.Helper()
	job, err := db.Driver.Jobs().Get(context.Background(), id)
	require.NoError(t, err)
	require.NotNil(t, job)
	return job
}

// capture page with content from stdin and every text from a file: each
// reaches the job, the URL is the source.
func TestCapturePageCmd_SuppliedContent(t *testing.T) {
	db := setupTestDB(t)
	title := tempText(t, "title.txt", "Otters at play\n")
	note := tempText(t, "note.txt", "seen on the river walk\n")
	out, stderr, err := db.execIO(t, "Otters hold hands while they sleep.",
		"capture", "page", "https://example.com/otters", "--stdin", "--title-file", title, "--note-file", note,
		"--hint", "nature", "--mention", "@project.alpha", "--stance", "agree", "--idempotency-key", "page-key-1",
		"--sitting", "sit-1", "--pipeline", "text.short")
	require.NoError(t, err, out+stderr)
	job := jobOf(t, db, jobIDIn(t, out))
	assert.Equal(t, "ingest:text", job.Type, "supplied text, never fetched")
	assert.Equal(t, "https://example.com/otters", job.Source)
	assert.Equal(t, "Otters hold hands while they sleep.", job.Payload)
	assert.Equal(t, "seen on the river walk", job.UserNote)
	assert.Equal(t, []string{"nature"}, job.UserHints)
	assert.Equal(t, []string{"@project.alpha"}, job.UserMentions)
	assert.Equal(t, storage.Stance("agree"), job.UserStance)
	assert.Equal(t, "sit-1", job.UserSittingID)
	assert.Contains(t, job.IdempotencyKey, "page-key-1")
}

// capture page without content: the server fetches the URL; --format
// json prints the served body.
func TestCapturePageCmd_ServerFetchJSON(t *testing.T) {
	db := setupTestDB(t)
	out, err := db.exec("capture", "page", "https://example.com/fetch-me", "--format", "json")
	require.NoError(t, err, out)
	var body map[string]string
	require.NoError(t, json.Unmarshal([]byte(out), &body), out)
	require.Len(t, body, 1, "the served body: {job_id}")
	job := jobOf(t, db, body["job_id"])
	assert.Equal(t, "ingest:url", job.Type)
	assert.Equal(t, "https://example.com/fetch-me", job.Payload)
}

// A URL read from a file reaches the request unchanged; it and the
// positional form are exclusive, and one of them is required.
func TestCapturePageCmd_URLFile(t *testing.T) {
	db := setupTestDB(t)
	u := tempText(t, "url.txt", "https://example.com/private?token=abc123\n")
	out, err := db.exec("capture", "page", "--url-file", u)
	require.NoError(t, err, out)
	assert.Equal(t, "https://example.com/private?token=abc123", jobOf(t, db, jobIDIn(t, out)).Source)

	_, err = db.exec("capture", "page", "https://example.com/a", "--url-file", u)
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "positional and --url-file: %v", err)
	_, err = db.exec("capture", "page")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "no url: %v", err)
}

// capture selection: text and anchor from files, linked to its page.
func TestCaptureSelectionCmd(t *testing.T) {
	db := setupTestDB(t)
	text := tempText(t, "sel.txt", "the selected passage")
	anchor := tempText(t, "anchor.json", `{"exact":"the selected passage","prefix":"before ","suffix":" after"}`)
	out, err := db.exec("capture", "selection", "https://example.com/doc", "--text-file", text, "--anchor-file", anchor,
		"--pipeline", "text.short")
	require.NoError(t, err, out)
	job := jobOf(t, db, jobIDIn(t, out))
	assert.Equal(t, "the selected passage", job.Payload)
	assert.Equal(t, "https://example.com/doc", job.Source)
	assert.Equal(t, storage.QuoteAnchor{Exact: "the selected passage", Prefix: "before ", Suffix: " after"}, job.UserAnchor)
	assert.NotEmpty(t, job.UserPartOf, "part of the page object of its URL")

	_, err = db.exec("capture", "selection", "https://example.com/doc", "--anchor-file", anchor)
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "no selection text: %v", err)
}

// capture element: selector on argv, content from a file; one element's
// text is the payload exactly.
func TestCaptureElementCmd(t *testing.T) {
	db := setupTestDB(t)
	content := tempText(t, "el.txt", "element text")
	out, err := db.exec("capture", "element", "https://example.com/doc", "--selector", "#main", "--content-file", content,
		"--pipeline", "text.short")
	require.NoError(t, err, out)
	job := jobOf(t, db, jobIDIn(t, out))
	assert.Equal(t, "element text", job.Payload)
	assert.Equal(t, "https://example.com/doc", job.Source)
	assert.Equal(t, storage.ElementRefs{{Selector: "#main"}}, job.UserElements)
}

// capture item: a new item answers its job and list; the same item
// already stored answers the object, nothing enqueued.
func TestCaptureItemCmd(t *testing.T) {
	db := setupTestDB(t)
	fields := tempText(t, "fields.json", `{"title":"Paper 1","link":"https://papers.example.com/p/1","authors":"A. Lutra"}`)
	query := tempText(t, "q.txt", "otters\n")
	out, stderr, err := db.execIO(t, "an item about otters", "capture", "item", "--list-url", "https://papers.example.com/search",
		"--list-query-file", query, "--source", "https://papers.example.com/p/1", "--fields-file", fields, "--stdin",
		"--pipeline", "text.short", "--format", "json")
	require.NoError(t, err, out+stderr)
	var body map[string]string
	require.NoError(t, json.Unmarshal([]byte(out), &body), out)
	require.NotEmpty(t, body["job_id"])
	require.NotEmpty(t, body["list_id"])
	job := jobOf(t, db, body["job_id"])
	assert.Equal(t, body["list_id"], job.UserListOf)
	assert.Equal(t, "https://papers.example.com/p/1", job.Source)
	assert.Equal(t, "Paper 1", job.UserData["item"].(map[string]any)["title"])
}

// The flags an item route refuses are not registered: an unknown flag
// (a flag-parse failure, which the binary's kit root classifies as
// usage, exit 2), and nothing is sent.
func TestCaptureItemCmd_RefusedFlagsUnknown(t *testing.T) {
	db := setupTestDB(t)
	for _, name := range []string{"source-key", "attach-to"} {
		assert.Nil(t, captureItemCmd.Flags().Lookup(name), name)
		_, _, err := db.execIO(t, "x", "capture", "item", "--list-url", "https://papers.example.com/search", "--stdin", "--"+name, "v")
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), "unknown flag: --"+name)
	}
	assert.Empty(t, listJobs(t, db), "nothing sent")
}

// Text flags take no value on argv: an inline value is refused with the
// file/stdin hint before anything is sent.
func TestCaptureSubcommands_SensitiveFlagsRefuseInline(t *testing.T) {
	db := setupTestDB(t)
	cases := [][]string{
		{"capture", "page", "https://example.com/a", "--note", "secret note"},
		{"capture", "page", "https://example.com/a", "--auth-state", "secret-token"},
		{"capture", "page", "https://example.com/a", "--title", "secret title"},
		{"capture", "page", "https://example.com/a", "--content", "secret content"},
		{"capture", "selection", "https://example.com/a", "--text", "secret selection"},
		{"capture", "element", "https://example.com/a", "--content", "secret content"},
		{"capture", "element", "https://example.com/a", "--elements", `[{"selector":"#a","content":"secret content"}]`},
		{"capture", "item", "--list-url", "https://example.com/l", "--fields", `{"title":"secret"}`},
		{"capture", "item", "--list-url", "https://example.com/l", "--list-query", "secret query"},
	}
	before := len(listJobs(t, db))
	for _, args := range cases {
		out, err := db.exec(args...)
		require.Error(t, err, "%v", args)
		assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v: %v", args, err)
		assert.Contains(t, err.Error(), "-file", "%v: names the file form", args)
		assert.NotContains(t, out, "secret", "%v", args)
	}
	assert.Equal(t, before, len(listJobs(t, db)), "nothing sent")
}

func listJobs(t *testing.T, db *testDB) []*storage.Job {
	t.Helper()
	jobs, _, err := db.Driver.Jobs().List(context.Background(), storage.JobFilter{Limit: 100})
	require.NoError(t, err)
	return jobs
}

// A marker sent through stdin and a file reaches the request body and
// never the output of a failed call.
func TestCaptureSubcommands_MarkerNeverPrinted(t *testing.T) {
	db := setupTestDB(t)
	const marker = "MARKER-c0ffee-private"
	note := tempText(t, "note.txt", marker+" note")
	out, stderr, err := db.execIO(t, marker+" body", "capture", "page", "https://example.com/m", "--stdin", "--note-file", note,
		"--pipeline", "no-such-pipeline")
	require.Error(t, err)
	assert.NotContains(t, out, marker)
	assert.NotContains(t, stderr, marker)
	assert.NotContains(t, err.Error(), marker)

	out, stderr, err = db.execIO(t, marker+" body", "capture", "page", "https://example.com/m", "--stdin", "--note-file", note,
		"--pipeline", "text.short")
	require.NoError(t, err, out+stderr)
	job := jobOf(t, db, jobIDIn(t, out))
	assert.Equal(t, marker+" body", job.Payload)
	assert.Equal(t, marker+" note", job.UserNote)
	assert.NotContains(t, out+stderr, marker)
}

// stdin feeds one input only: two inputs asking for it is a usage error.
func TestCaptureSubcommands_OneStdinReader(t *testing.T) {
	db := setupTestDB(t)
	_, _, err := db.execIO(t, "x", "capture", "page", "https://example.com/a", "--stdin", "--note", "-")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)

	// The note from stdin when content comes from a file.
	content := tempText(t, "c.txt", "page body")
	out, stderr, err := db.execIO(t, "note from stdin\n", "capture", "page", "https://example.com/a", "--content-file", content,
		"--note", "-", "--auth-state", "-", "--pipeline", "text.short")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "note and auth state both on stdin: %v %s", err, out+stderr)

	out, stderr, err = db.execIO(t, "note from stdin\n", "capture", "page", "https://example.com/a", "--content-file", content,
		"--note", "-", "--pipeline", "text.short")
	require.NoError(t, err, out+stderr)
	assert.Equal(t, "note from stdin", jobOf(t, db, jobIDIn(t, out)).UserNote)
}

// --feedback carries kind:value=accept|dismiss; a bad one is a usage
// error, an accepted one rides with the capture.
func TestCaptureSubcommands_Feedback(t *testing.T) {
	db := setupTestDB(t)
	_, err := db.exec("capture", "page", "https://example.com/a", "--feedback", "tag-otters")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
	_, err = db.exec("capture", "page", "https://example.com/a", "--feedback", "tag:otters=maybe")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
	out, err := db.exec("capture", "page", "https://example.com/a", "--feedback", "tag:otters=accept",
		"--feedback", "mention:@project.alpha=dismiss")
	require.NoError(t, err, out)
}

// --stance from a principal other than the owner is refused (exit 5),
// on a subcommand and on capture --inbox.
func TestCaptureSubcommands_StanceNonOwner(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	db.useRole(t, dpkmstest.RoleWriter)
	_, err := db.exec("capture", "page", "https://example.com/a", "--stance", "agree")
	assert.Equal(t, output.ExitUnauthorized, ExitCodeFor(err), "%v", err)
	_, err = db.exec("capture", "an idea", "--inbox", "--stance", "agree")
	assert.Equal(t, output.ExitUnauthorized, ExitCodeFor(err), "%v", err)
	_, err = db.exec("capture", "page", "https://example.com/a", "--stance", "sideways")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
}

// capture --inbox with the same key twice answers the same object.
func TestCaptureInbox_IdempotencyKey(t *testing.T) {
	db := setupTestDB(t)
	inboxID := func(out string) string {
		t.Helper()
		_, rest, ok := strings.Cut(out, "Inbox object: ")
		require.True(t, ok, out)
		return strings.TrimSpace(strings.SplitN(rest, "\n", 2)[0])
	}
	first, err := db.exec("capture", "an idea to triage", "--inbox", "--idempotency-key", "inbox-key-1", "--stance", "lean-agree")
	require.NoError(t, err, first)
	again, err := db.exec("capture", "an idea to triage", "--inbox", "--idempotency-key", "inbox-key-1", "--stance", "lean-agree")
	require.NoError(t, err, again)
	assert.Equal(t, inboxID(first), inboxID(again))
	obj, err := db.Driver.Objects().Get(context.Background(), inboxID(first))
	require.NoError(t, err)
	require.NotNil(t, obj.Stance)
	assert.Equal(t, storage.Stance("lean-agree"), *obj.Stance)
}

// capture <source> --idempotency-key and --stance reach /analyze.
func TestCaptureAnalyze_KeyAndStance(t *testing.T) {
	db := setupTestDB(t)
	out, err := db.exec("capture", "a thought worth keeping", "--idempotency-key", "analyze-key-1", "--stance", "neutral")
	require.NoError(t, err, out)
	job := jobOf(t, db, jobIDIn(t, out))
	assert.Contains(t, job.IdempotencyKey, "analyze-key-1")
	assert.Equal(t, storage.Stance("neutral"), job.UserStance)
	again, err := db.exec("capture", "a thought worth keeping", "--idempotency-key", "analyze-key-1", "--stance", "neutral")
	require.NoError(t, err, again)
	assert.Equal(t, job.ID, jobIDIn(t, again), "a replay answers the first job")

	out, err = db.exec("analyze", "another thought", "--stance", "disagree")
	require.NoError(t, err, out)
	assert.Equal(t, storage.Stance("disagree"), jobOf(t, db, jobIDIn(t, out)).UserStance)
}

// capture recent lists the URL-sourced jobs; JSON is the served body,
// byte for byte (canonical), for the owner. A restricted principal is
// refused (exit 5), as the route answers it 403.
func TestCaptureRecentCmd_Parity(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	out, err := db.exec("capture", "page", "https://example.com/r1", "--pipeline", "text.short")
	require.NoError(t, err, out)

	cli, err := db.exec("capture", "recent", "--format", "json")
	require.NoError(t, err, cli)
	resp := db.Server.Request(t, http.MethodGet, "/api/v1/capture/recent", dpkmstest.RoleAdmin, nil)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	rest, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, canonicalJSON(t, rest), canonicalJSON(t, []byte(cli)))

	text, err := db.exec("capture", "recent")
	require.NoError(t, err, text)
	assert.Contains(t, text, "https://example.com/r1")

	db.useRole(t, dpkmstest.RoleWriter)
	_, err = db.exec("capture", "recent")
	assert.Equal(t, output.ExitUnauthorized, ExitCodeFor(err), "%v", err)
	resp = db.Server.Request(t, http.MethodGet, "/api/v1/capture/recent", dpkmstest.RoleWriter, nil)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
}

// capture preview fetches a local fixture page on the server: the CLI's
// JSON is the served body; text names the pipeline and strategy.
func TestCapturePreviewCmd_Parity(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<html><head><title>Otters</title></head><body><p>Otters hold hands while they sleep.</p></body></html>")
	}))
	defer page.Close()
	db := setupTestDB(t, dpkmstest.WithKeys(), dpkmstest.WithPrivateFetch())
	target := page.URL + "/otters"

	urlFile := tempText(t, "u.txt", target+"\n")
	cli, err := db.exec("capture", "preview", "--url-file", urlFile, "--format", "json")
	require.NoError(t, err, cli)
	body, _ := json.Marshal(map[string]string{"url": target})
	resp := db.Server.Request(t, http.MethodPost, "/api/v1/capture/preview", dpkmstest.RoleAdmin, bytes.NewReader(body))
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	rest, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, canonicalJSON(t, rest), canonicalJSON(t, []byte(cli)))

	text, err := db.exec("capture", "preview", target)
	require.NoError(t, err, text)
	assert.Contains(t, text, "Pipeline:")
	assert.Contains(t, text, "Strategy:")
	assert.Equal(t, 0, len(listJobs(t, db)), "a preview stores no job")
}

// canonicalJSON re-encodes b with sorted keys and no spacing.
func canonicalJSON(t *testing.T, b []byte) string {
	t.Helper()
	var v any
	require.NoError(t, json.Unmarshal(b, &v), string(b))
	out, err := json.Marshal(v)
	require.NoError(t, err)
	return string(out)
}

// The new verbs do not shadow a capture source: a file literally named
// page is captured as ./page or after --, as the help says; the bare
// word selects the subcommand.
func TestCaptureSubcommands_NoShadowing(t *testing.T) {
	for _, verb := range []string{"page", "selection", "element", "item", "preview", "recent", "highlights"} {
		assert.Equal(t, "capture "+verb, commandPath([]string{"capture", verb}), verb)
		assert.Equal(t, "capture", commandPath([]string{"capture", "./" + verb}), verb)
		assert.Equal(t, "capture", commandPath([]string{"capture", "--", verb}), verb)
	}
	assert.Contains(t, captureCmd.Long, "./page")
	assert.Contains(t, captureCmd.Long, "-- page")

	db := setupTestDB(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "page"), []byte("a file named page"), 0o600))
	t.Chdir(dir)
	for _, args := range [][]string{{"capture", "./page"}, {"capture", "--", "page"}} {
		out, err := db.exec(args...)
		require.NoError(t, err, "%v: %s", args, out)
		job := jobOf(t, db, jobIDIn(t, out))
		assert.Equal(t, "a file named page", job.Payload, "%v", args)
	}
	// A literal source that is not a verb still captures as before.
	out, err := db.exec("capture", "pages of notes")
	require.NoError(t, err, out)
	assert.Equal(t, "pages of notes", jobOf(t, db, jobIDIn(t, out)).Payload)
}
