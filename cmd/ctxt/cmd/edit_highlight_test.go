package cmd

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// seedHighlightObjects stores hl-1, a highlight carrying the owner's
// note, and plain-1, an object without an anchor.
func seedHighlightObjects(t *testing.T, db *testDB) {
	t.Helper()
	hl := &storage.KnowledgeObject{
		ID: "hl-1", Type: "note", RawContent: "quoted words", TextContent: "quoted words",
		Source: "https://example.com/a", ContentHash: "sha256:hl-1", InboxNote: "owner's note",
		Status: storage.ObjectStatusActive,
	}
	storage.QuoteAnchor{Exact: "quoted words"}.SetOn(&hl.Metadata)
	seedObj(t, db, hl)
	seedObj(t, db, &storage.KnowledgeObject{ID: "plain-1", Type: "note", RawContent: "plain", ContentHash: "sha256:plain-1", Status: storage.ObjectStatusActive})
}

// edit --note and --color set a highlight's note and colour,
// --clear-note and --clear-color clear them; the text names each field
// and the new version.
func TestEditCmd_NoteAndColor(t *testing.T) {
	db := setupTestDB(t)
	seedHighlightObjects(t, db)

	out, err := db.exec("edit", "hl-1", "--note", "a sharper note", "--color", "cyan")
	require.NoError(t, err, out)
	assert.Contains(t, out, "Updated hl-1")
	assert.Contains(t, out, "note: a sharper note")
	assert.Contains(t, out, "color: cyan")
	obj := storedObj(t, db, "hl-1")
	assert.Equal(t, "a sharper note", obj.InboxNote)
	require.NotNil(t, obj.HighlightColor)
	assert.Equal(t, storage.HighlightCyan, *obj.HighlightColor)
	assert.Contains(t, out, "version: "+vstr(obj.Version))
	shown, err := db.exec("show", "hl-1")
	require.NoError(t, err, shown)
	assert.Contains(t, shown, "Color:     cyan")

	out, err = db.exec("edit", "hl-1", "--clear-note", "--clear-color")
	require.NoError(t, err, out)
	assert.Contains(t, out, "note: (cleared)")
	assert.Contains(t, out, "color: (cleared)")
	obj = storedObj(t, db, "hl-1")
	assert.Empty(t, obj.InboxNote)
	assert.Nil(t, obj.HighlightColor)
}

// --note sets the note on any object, highlight or not.
func TestEditCmd_NoteOnAnyObject(t *testing.T) {
	db := setupTestDB(t)
	seedHighlightObjects(t, db)
	out, err := db.exec("edit", "plain-1", "--note", "kept for later")
	require.NoError(t, err, out)
	assert.Equal(t, "kept for later", storedObj(t, db, "plain-1").InboxNote)
}

// Refused before any request: a colour outside the set, a flag with its
// clear, an empty --note. Refused by the instance: a colour on an object
// that is not a highlight. Nothing is written.
func TestEditCmd_NoteAndColorRefusals(t *testing.T) {
	db := setupTestDB(t)
	seedHighlightObjects(t, db)
	before := storedObj(t, db, "hl-1").Version
	for name, args := range map[string][]string{
		"unknown colour":   {"hl-1", "--color", "red"},
		"colour in caps":   {"hl-1", "--color", "Pink"},
		"colour and clear": {"hl-1", "--color", "pink", "--clear-color"},
		"note and clear":   {"hl-1", "--note", "x", "--clear-note"},
		"empty note":       {"hl-1", "--note", ""},
		"not a highlight":  {"plain-1", "--color", "pink"},
	} {
		_, err := db.exec(append([]string{"edit"}, args...)...)
		assert.Equal(t, output.ExitUsage, exitOf(err), "%s: %v", name, err)
	}
	// A colour outside the set is refused here, before any request.
	_, err := db.exec("edit", "hl-1", "--color", "red")
	assert.Contains(t, errCode(t, err), "--color: invalid highlight colour")
	obj := storedObj(t, db, "hl-1")
	assert.Equal(t, before, obj.Version, "a refused edit wrote")
	assert.Equal(t, "owner's note", obj.InboxNote)
	assert.Nil(t, storedObj(t, db, "plain-1").HighlightColor)
}

// The note and the colour are the owner's: a restricted writer's
// --note, --clear-note, --color and --clear-color are refused (403
// OWNER_ONLY_FIELD, exit 5) and nothing is written; a reader is refused
// for want of write:objects.
func TestEditCmd_NoteAndColorOwnerOnly(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedHighlightObjects(t, db)
	db.useRole(t, dpkmstest.RoleWriter)
	for _, args := range [][]string{{"--note", "writer's"}, {"--clear-note"}, {"--color", "pink"}, {"--clear-color"}, {"--title", "x", "--note", "writer's"}} {
		_, err := db.exec(append([]string{"edit", "hl-1"}, args...)...)
		assert.Equal(t, output.ExitUnauthorized, exitOf(err), "%v: %v", args, err)
		assert.Contains(t, errCode(t, err), "OWNER_ONLY_FIELD")
	}
	db.useRole(t, dpkmstest.RoleReader)
	_, err := db.exec("edit", "hl-1", "--note", "reader's")
	assert.Equal(t, output.ExitUnauthorized, exitOf(err), "%v", err)

	obj := storedObj(t, db, "hl-1")
	assert.Equal(t, "owner's note", obj.InboxNote)
	assert.Nil(t, obj.HighlightColor)
	assert.Equal(t, int64(1), obj.Version)

	db.useRole(t, dpkmstest.RoleAdmin)
	out, err := db.exec("edit", "hl-1", "--color", "yellow", "--format", "json")
	require.NoError(t, err, out)
	_, rest := restAnswer(t, db, http.MethodGet, "/api/v1/objects/hl-1", dpkmstest.RoleAdmin)
	assert.Equal(t, canonicalJSON(t, rest), canonicalJSON(t, []byte(out)), "edit --format json is the served object")
	assert.Contains(t, out, `"highlight_color": "yellow"`)
}

// --if-version is the owner's: the version is owner-private, so a
// restricted writer's conditional edit is refused (403 OWNER_ONLY_FIELD,
// exit 5) whatever version it names, the refusal naming none, and
// nothing is written; the owner's goes through at the current version.
func TestEditCmd_IfVersionOwnerOnly(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedHighlightObjects(t, db)
	v := storedObj(t, db, "hl-1").Version
	db.useRole(t, dpkmstest.RoleWriter)
	for _, want := range []int64{v, v + 4} {
		_, err := db.exec("edit", "hl-1", "--subtype", "quote", "--if-version", vstr(want))
		assert.Equal(t, output.ExitUnauthorized, exitOf(err), "%v", err)
		assert.Contains(t, errCode(t, err), "OWNER_ONLY_FIELD")
		_, msg, _ := strings.Cut(err.Error(), "OWNER_ONLY_FIELD")
		assert.NotContains(t, msg, vstr(want))
		assert.NotContains(t, msg, vstr(v))
	}
	assert.Equal(t, v, storedObj(t, db, "hl-1").Version, "a refused edit wrote")

	db.useRole(t, dpkmstest.RoleAdmin)
	out, err := db.exec("edit", "hl-1", "--subtype", "quote", "--if-version", vstr(v))
	require.NoError(t, err, out)
	assert.Equal(t, "quote", storedObj(t, db, "hl-1").Subtype)
}

// The owner's edit --note --color JSON is recorded as an extra fixture
// of the PATCH contract, so make eva checks the CLI's output too.
func TestHighlightEditCLIEvaFixture(t *testing.T) {
	db := setupTestDB(t)
	seedHighlightObjects(t, db)
	out, stderr, err := db.execIO(t, "", "edit", "hl-1", "--note", "the key claim", "--color", "pink", "--format", "json")
	require.NoError(t, err, out+stderr)
	checkCLIFixture(t, "objects-patch.cli-owner-highlight.json", out)
}
