package cmd

import (
	"flag"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
)

var updatePageNoteGolden = flag.Bool("update-page-note-golden", false, "rewrite the page set note golden file")

const hlSetNote = "HL-SET-NOTE-CANARY why these two matter"

func storedSetNote(t *testing.T, db *testDB) string {
	t.Helper()
	row, err := db.Driver.PageNotes().Get(t.Context(), hlPage)
	if err != nil {
		return ""
	}
	return row.Note
}

// The page set note through the CLI, as the owner sees it: edit --page
// sets it, capture highlights prints it above the highlights, --clear-note
// removes it and capture highlights prints none.
func TestEditCmd_PageSetNoteGolden(t *testing.T) {
	db := setupTestDB(t)
	seedHighlights(t, db)
	var got strings.Builder
	for _, args := range [][]string{
		{"edit", "--page", hlPage, "--note", hlSetNote},
		{"capture", "highlights", hlPage},
		{"edit", "--page", hlPage, "--clear-note"},
		{"capture", "highlights", hlPage},
	} {
		out, err := db.exec(args...)
		require.NoError(t, err, "%v: %s", args, out)
		// Colour depends on the terminal the tests run in: the golden
		// holds the plain text.
		got.WriteString("$ ctxt " + strings.Join(args, " ") + "\n" + stripANSI(out))
	}
	golden := filepath.Join("testdata", "page_set_note.golden")
	if *updatePageNoteGolden {
		require.NoError(t, os.WriteFile(golden, []byte(got.String()), 0o600))
	}
	want, err := os.ReadFile(golden)
	require.NoError(t, err, "run with -update-page-note-golden")
	assert.Equal(t, string(want), got.String())
}

// --page-file reads the page from a file (- for stdin), keeping the URL
// out of shell history; edit --page --format json is the served answer.
func TestEditCmd_PageSetNoteFromFileAndJSON(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedHighlights(t, db)
	out, stderr, err := db.execIO(t, hlPage+"\n", "edit", "--page-file", "-", "--note", "from stdin")
	require.NoError(t, err, out+stderr)
	assert.Equal(t, "from stdin", storedSetNote(t, db))

	out, err = db.exec("edit", "--page", hlPage, "--note", "as json", "--format", "json")
	require.NoError(t, err, out)
	assert.JSONEq(t, `{"source":"`+hlPage+`","note":"as json","version":2}`, out)

	js, err := db.exec("capture", "highlights", hlPage, "--format", "json")
	require.NoError(t, err, js)
	assert.Contains(t, js, `"set_note": "as json"`)
	all, err := db.exec("capture", "highlights", hlPage, "--all", "--format", "json")
	require.NoError(t, err, all)
	assert.Contains(t, all, `"set_note": "as json"`, "--all keeps the owner's set note")
}

// Refused before any request: --page with an id, with a field that is
// not the note, without --note or --clear-note, with both, with an
// empty --note, --page and --page-file together, an --if-version below 1.
// Refused by the instance: a page with no highlight (exit 3). Nothing is
// written.
func TestEditCmd_PageSetNoteRefusals(t *testing.T) {
	db := setupTestDB(t)
	seedHighlights(t, db)
	_, err := db.exec("edit", "--page", hlPage, "--note", "kept")
	require.NoError(t, err)
	for name, args := range map[string][]string{
		"page and id":       {"hl-first", "--page", hlPage, "--note", "x"},
		"page and title":    {"--page", hlPage, "--note", "x", "--title", "t"},
		"page and colour":   {"--page", hlPage, "--color", "pink"},
		"page and stance":   {"--page", hlPage, "--note", "x", "--stance", "agree"},
		"if-version 0":      {"--page", hlPage, "--note", "x", "--if-version", "0"},
		"page without note": {"--page", hlPage},
		"note and clear":    {"--page", hlPage, "--note", "x", "--clear-note"},
		"empty note":        {"--page", hlPage, "--note", ""},
		"empty page":        {"--page", "", "--note", "x"},
		"no id and no page": {"--note", "x"},
	} {
		_, err := db.exec(append([]string{"edit"}, args...)...)
		assert.Equal(t, output.ExitUsage, exitOf(err), "%s: %v", name, err)
	}
	_, err = db.exec("edit", "--page", "https://example.com/bare", "--note", "x")
	assert.Equal(t, output.ExitNotFound, exitOf(err), "%v", err)
	assert.Equal(t, "kept", storedSetNote(t, db))
}

// The set note is the owner's: a restricted writer's --note and
// --clear-note are refused (403 OWNER_ONLY_FIELD, exit 5) and the
// owner's note stays; a reader is refused for want of write:objects. A
// restricted principal's capture highlights prints no set note.
func TestEditCmd_PageSetNoteOwnerOnly(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedHighlights(t, db)
	_, err := db.exec("edit", "--page", hlPage, "--note", hlSetNote)
	require.NoError(t, err)

	db.useRole(t, dpkmstest.RoleWriter)
	for _, args := range [][]string{{"--note", "writer's"}, {"--clear-note"}} {
		_, err := db.exec(append([]string{"edit", "--page", hlPage}, args...)...)
		assert.Equal(t, output.ExitUnauthorized, exitOf(err), "%v: %v", args, err)
		assert.Contains(t, errCode(t, err), "OWNER_ONLY_FIELD")
	}
	db.useRole(t, dpkmstest.RoleReader)
	_, err = db.exec("edit", "--page", hlPage, "--note", "reader's")
	assert.Equal(t, output.ExitUnauthorized, exitOf(err), "%v", err)
	for _, args := range [][]string{{"capture", "highlights", hlPage}, {"capture", "highlights", hlPage, "--format", "json"}} {
		out, err := db.exec(args...)
		require.NoError(t, err, out)
		assert.NotContains(t, out, "HL-SET-NOTE-CANARY")
		assert.NotContains(t, out, "set_note")
		assert.NotContains(t, out, "Set note")
	}
	assert.Equal(t, hlSetNote, storedSetNote(t, db))

	db.useRole(t, dpkmstest.RoleAdmin)
	_, rest := restAnswer(t, db, http.MethodGet, "/api/v1/captures?kind=selection&source="+hlPage, dpkmstest.RoleAdmin)
	assert.Contains(t, string(rest), "HL-SET-NOTE-CANARY")
}

// The owner's edit --page --format json is recorded as a fixture of the
// set note contract, so make eva checks the CLI's output too.
func TestPageNoteCLIEvaFixture(t *testing.T) {
	db := setupTestDB(t)
	seedHighlights(t, db)
	out, stderr, err := db.execIO(t, "", "edit", "--page", hlPage, "--note", "the page's point", "--format", "json")
	require.NoError(t, err, out+stderr)
	checkCLIFixture(t, "page-note.cli-owner.json", out)
}

// On a private instance (no auth: every caller is the owner, the
// instance attaches the unrestricted viewer) edit --page writes the
// set note. --if-version takes the version capture highlights prints:
// a stale one exits 4 and writes nothing.
func TestEditCmd_PageSetNoteIfVersion(t *testing.T) {
	db := setupTestDB(t)
	require.Empty(t, db.Server.Token(dpkmstest.RoleAdmin), "fixture: a private instance issues no key")
	seedHighlights(t, db)
	out, err := db.exec("edit", "--page", hlPage, "--note", "first")
	require.NoError(t, err, out)
	assert.Contains(t, out, "version: 1")
	out, err = db.exec("capture", "highlights", hlPage)
	require.NoError(t, err, out)
	assert.Contains(t, out, "Set note (version 1): first")

	out, err = db.exec("edit", "--page", hlPage, "--note", "second", "--if-version", "1")
	require.NoError(t, err, out)
	assert.Contains(t, out, "version: 2")
	for _, args := range [][]string{{"--note", "lost update"}, {"--clear-note"}} {
		_, err = db.exec(append([]string{"edit", "--page", hlPage, "--if-version", "1"}, args...)...)
		assert.Equal(t, 4, exitOf(err), "%v: %v", args, err)
		assert.Contains(t, errCode(t, err), "PRECONDITION_FAILED")
	}
	assert.Equal(t, "second", storedSetNote(t, db))
}

// While a capture of the page is under an active hold, edit --page
// --note and --clear-note are refused: exit 4 (the instance's 409
// hold_in_force), a fix naming the hold commands, and the note stays.
// Once the hold is released the edit goes through.
func TestEditCmd_PageSetNoteUnderHold(t *testing.T) {
	db := setupTestDB(t)
	seedHighlights(t, db)
	_, err := db.exec("edit", "--page", hlPage, "--note", "kept")
	require.NoError(t, err)
	_, err = db.exec("hold", "place", "--object", "hl-second", "--hold-id", "lh-note", "--reason", "litigation")
	require.NoError(t, err)
	for _, args := range [][]string{{"--note", "x"}, {"--clear-note"}} {
		_, err := db.exec(append([]string{"edit", "--page", hlPage}, args...)...)
		require.Error(t, err)
		assert.Equal(t, output.ExitConflict, exitOf(err), "%v: %v", args, err)
		var e *output.Error
		require.ErrorAs(t, err, &e)
		assert.Contains(t, e.SuggestedFix, "ctxt hold list")
		assert.Contains(t, e.SuggestedFix, "ctxt hold release")
		assert.Equal(t, "kept", storedSetNote(t, db))
	}
	_, err = db.exec("hold", "release", "--object", "hl-second", "--hold-id", "lh-note", "--reason", "settled")
	require.NoError(t, err)
	_, err = db.exec("edit", "--page", hlPage, "--note", "after release")
	require.NoError(t, err)
	assert.Equal(t, "after release", storedSetNote(t, db))
}
