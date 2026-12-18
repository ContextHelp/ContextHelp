package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/graph"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const (
	hlPage        = "https://example.com/articles/burns"
	hlNoteCanary  = "HL-OWNER-NOTE-CANARY"
	hlByCanary    = "HL-STANCE-BY-CANARY"
	hlQuoteFirst  = "the burn is short"
	hlQuoteSecond = "coast for months"
)

var hlClock = time.Date(2026, 1, 2, 15, 0, 0, 0, time.UTC)

// seedHighlights stores two highlights of hlPage: the first with the
// owner's note, a stance changed once and the colour pink, the second
// with none of them.
func seedHighlights(t *testing.T, db *testDB) {
	t.Helper()
	ctx := context.Background()
	objs := db.Driver.Objects()
	for i, s := range []struct {
		id, exact, note string
	}{
		{"hl-first", hlQuoteFirst, hlNoteCanary},
		{"hl-second", hlQuoteSecond, ""},
	} {
		at := hlClock.Add(time.Duration(i) * time.Hour)
		o := &storage.KnowledgeObject{
			ID: s.id, Type: "note", RawContent: "seed " + s.id, ContentHash: "sha256:" + s.id,
			Source: hlPage, Status: storage.ObjectStatusActive, InboxNote: s.note, CreatedAt: at, UpdatedAt: at,
		}
		storage.QuoteAnchor{Exact: s.exact, Prefix: "In practice ", Suffix: " and precise."}.SetOn(&o.Metadata)
		require.NoError(t, objs.Create(ctx, o))
	}
	_, err := objs.SetStance(ctx, "hl-first", storage.StanceUpdate{
		Next: storage.StancePtr(storage.StanceAgree), By: hlByCanary, At: hlClock.Add(6 * time.Hour),
	})
	require.NoError(t, err)
	pink := storage.HighlightPink
	_, err = objs.SetHighlightColor(ctx, "hl-first", storage.HighlightColorUpdate{Next: &pink, At: hlClock.Add(7 * time.Hour)})
	require.NoError(t, err)
}

// restBody issues method path as role and returns the 200 body.
func restBody(t *testing.T, db *testDB, path, role string) []byte {
	t.Helper()
	resp := db.Server.Request(t, http.MethodGet, path, role, nil)
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, "%s", b)
	return b
}

// capture highlights --format json is the body GET /captures serves the
// same principal, byte for byte (canonical): the owner's rows with note,
// stance and history, a restricted principal's without.
func TestCaptureHighlightsCmd_Parity(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedHighlights(t, db)
	path := "/api/v1/captures?kind=selection&source=" + url.QueryEscape(hlPage)

	for _, role := range []string{dpkmstest.RoleAdmin, dpkmstest.RoleReader} {
		db.useRole(t, role)
		cli, err := db.exec("capture", "highlights", hlPage, "--format", "json")
		require.NoError(t, err, cli)
		assert.Equal(t, canonicalJSON(t, restBody(t, db, path, role)), canonicalJSON(t, []byte(cli)), role)
	}
}

// Through the CLI a restricted principal gets the highlights its grant
// shows and nothing of the owner's: no note, stance or history key in
// JSON, no owner value in JSON or text. The owner gets all three.
func TestCaptureHighlightsCmd_OwnerFieldsNeverLeak(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedHighlights(t, db)

	db.useRole(t, dpkmstest.RoleReader)
	js, err := db.exec("capture", "highlights", hlPage, "--format", "json")
	require.NoError(t, err, js)
	var got struct {
		Data []map[string]json.RawMessage `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(js), &got), js)
	require.Len(t, got.Data, 2)
	for _, row := range got.Data {
		for _, key := range []string{"note", "stance", "stance_history", "highlight_color"} {
			assert.NotContains(t, row, key)
		}
	}
	text, err := db.exec("capture", "highlights", hlPage)
	require.NoError(t, err, text)
	assert.Contains(t, text, hlQuoteFirst)
	for _, out := range []string{js, text} {
		assert.NotContains(t, out, hlNoteCanary)
		assert.NotContains(t, out, hlByCanary)
		assert.NotContains(t, out, "agree")
		assert.NotContains(t, out, "pink")
	}
	assert.NotContains(t, text, "Stance")
	assert.NotContains(t, text, "Note")
	assert.NotContains(t, text, "Color")

	db.useRole(t, dpkmstest.RoleAdmin)
	js, err = db.exec("capture", "highlights", hlPage, "--format", "json")
	require.NoError(t, err, js)
	assert.Contains(t, js, hlNoteCanary)
	assert.Contains(t, js, hlByCanary)
	text, err = db.exec("capture", "highlights", hlPage)
	require.NoError(t, err, text)
	assert.Contains(t, text, "Stance")
	assert.Contains(t, text, "agree")
	assert.Contains(t, text, hlNoteCanary)
	assert.Contains(t, text, "Color")
	assert.Contains(t, text, "pink")
}

// The URL comes from the argument or --url-file, never both; none is a
// usage error. A page with no highlight says so.
func TestCaptureHighlightsCmd_URL(t *testing.T) {
	db := setupTestDB(t)
	seedHighlights(t, db)
	f := tempText(t, "u.txt", hlPage+"\n")
	out, err := db.exec("capture", "highlights", "--url-file", f, "--format", "json")
	require.NoError(t, err, out)
	assert.Contains(t, out, hlQuoteSecond)

	_, err = db.exec("capture", "highlights", hlPage, "--url-file", f)
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
	_, err = db.exec("capture", "highlights")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)

	out, err = db.exec("capture", "highlights", "https://example.com/unseen")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No highlights")
}

// A cursor the server did not hand out is a usage error (400).
func TestCaptureHighlightsCmd_BadCursor(t *testing.T) {
	db := setupTestDB(t)
	_, err := db.exec("capture", "highlights", hlPage, "--cursor", "not-a-cursor")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
}

// Past one page, --cursor resumes where next_cursor says and --all reads
// every page into one answer.
func TestCaptureHighlightsCmd_Pages(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	n := service.MaxPageHighlights + 2
	for i := range n {
		id := fmt.Sprintf("hl-%04d", i)
		at := hlClock.Add(time.Duration(i) * time.Second)
		o := &storage.KnowledgeObject{
			ID: id, Type: "note", RawContent: id, ContentHash: "sha256:" + id,
			Source: hlPage, Status: storage.ObjectStatusActive, CreatedAt: at, UpdatedAt: at,
		}
		storage.QuoteAnchor{Exact: "quote " + id}.SetOn(&o.Metadata)
		require.NoError(t, db.Driver.Objects().Create(ctx, o))
	}
	var first service.PageHighlightsResult
	out, err := db.exec("capture", "highlights", hlPage, "--format", "json")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal([]byte(out), &first))
	require.Len(t, first.Data, service.MaxPageHighlights)
	require.NotNil(t, first.NextCursor)

	text, err := db.exec("capture", "highlights", hlPage)
	require.NoError(t, err)
	assert.Contains(t, text, "Next cursor: "+*first.NextCursor)

	var rest service.PageHighlightsResult
	out, err = db.exec("capture", "highlights", hlPage, "--cursor", *first.NextCursor, "--format", "json")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal([]byte(out), &rest))
	require.Len(t, rest.Data, 2)
	assert.Nil(t, rest.NextCursor)

	var all service.PageHighlightsResult
	out, err = db.exec("capture", "highlights", hlPage, "--all", "--format", "json")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal([]byte(out), &all))
	assert.Equal(t, n, all.Total)
	require.Len(t, all.Data, n)
	assert.Nil(t, all.NextCursor)
	assert.Equal(t, "hl-0000", all.Data[0].ObjectID)
	assert.Equal(t, fmt.Sprintf("hl-%04d", n-1), all.Data[n-1].ObjectID)
}

// seedItemList stores one item per source and the owner's list holding
// them; returns the list's ID.
func seedItemList(t *testing.T, db *testDB, sources ...string) string {
	t.Helper()
	ctx := context.Background()
	const listID = "list-joints"
	listURL := "https://example.com/joints"
	key := service.ListSourceKey(listURL, "", "")
	require.NoError(t, db.Driver.Objects().Create(ctx, &storage.KnowledgeObject{
		ID: listID, Type: "list", Source: listURL, SourceKey: key, Status: storage.ObjectStatusActive,
		ContentHash: storageutil.ContentHash("", key), CreatedAt: hlClock, UpdatedAt: hlClock,
		Metadata: map[string]any{service.MetadataList: map[string]any{"url": listURL, "pages": []any{}}},
	}))
	for i, src := range sources {
		id := fmt.Sprintf("item-%02d", i)
		at := hlClock.Add(time.Duration(i+1) * time.Minute)
		require.NoError(t, db.Driver.Objects().Create(ctx, &storage.KnowledgeObject{
			ID: id, Type: "note", RawContent: "item " + src, Source: src, SourceKey: src,
			Status: storage.ObjectStatusActive, ContentHash: "sha256:" + id, CreatedAt: at, UpdatedAt: at,
		}))
		require.NoError(t, db.Driver.Edges().Create(ctx, &storage.Edge{
			ID: listID + "->" + id, FromType: storage.EdgeEndpointObject, FromID: listID,
			ToType: storage.EdgeEndpointObject, ToID: id, EdgeType: string(graph.LinkContains), Weight: 1, CreatedAt: at,
		}))
	}
	return listID
}

var itemSources = []string{"https://example.com/joints/dovetail", "https://example.com/joints/mortise", "https://example.com/joints/finger"}

// items --format json is the body GET /lists/{id}/items serves the same
// principal (canonical), owner and restricted, with and without
// --source and --limit.
func TestItemsCmd_Parity(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	listID := seedItemList(t, db, itemSources...)
	base := "/api/v1/lists/" + listID + "/items"
	for _, role := range []string{dpkmstest.RoleAdmin, dpkmstest.RoleReader} {
		db.useRole(t, role)
		for _, c := range []struct {
			args  []string
			query string
		}{
			{nil, ""},
			{[]string{"--source", itemSources[1]}, "?source=" + url.QueryEscape(itemSources[1])},
			{[]string{"--limit", "2"}, "?limit=2"},
		} {
			cli, err := db.exec(append([]string{"items", listID, "--format", "json"}, c.args...)...)
			require.NoError(t, err, cli)
			assert.Equal(t, canonicalJSON(t, restBody(t, db, base+c.query, role)), canonicalJSON(t, []byte(cli)), "%s %v", role, c.args)
		}
	}
}

// items prints a table, the next cursor while more follow; --cursor
// resumes, --all reads every page; --source-file keeps the link off
// argv.
func TestItemsCmd_PagesAndText(t *testing.T) {
	db := setupTestDB(t)
	listID := seedItemList(t, db, itemSources...)

	var first service.ListItemsResult
	out, err := db.exec("items", listID, "--limit", "1", "--format", "json")
	require.NoError(t, err, out)
	require.NoError(t, json.Unmarshal([]byte(out), &first))
	require.Len(t, first.Data, 1)
	require.NotNil(t, first.NextCursor)

	text, err := db.exec("items", listID, "--limit", "1")
	require.NoError(t, err, text)
	assert.Contains(t, text, itemSources[0])
	assert.Contains(t, text, "Next cursor: "+*first.NextCursor)

	text, err = db.exec("items", listID, "--limit", "1", "--cursor", *first.NextCursor)
	require.NoError(t, err, text)
	assert.Contains(t, text, itemSources[1])
	assert.NotContains(t, text, itemSources[0])

	var all service.ListItemsResult
	out, err = db.exec("items", listID, "--limit", "1", "--all", "--format", "json")
	require.NoError(t, err, out)
	require.NoError(t, json.Unmarshal([]byte(out), &all))
	require.Len(t, all.Data, 3)
	assert.Nil(t, all.NextCursor)
	assert.Equal(t, itemSources[2], all.Data[2].Source)

	f := tempText(t, "src.txt", itemSources[2]+"\n")
	out, err = db.exec("items", listID, "--source-file", f, "--format", "json")
	require.NoError(t, err, out)
	var one service.ListItemsResult
	require.NoError(t, json.Unmarshal([]byte(out), &one))
	require.Len(t, one.Data, 1)
	assert.Equal(t, itemSources[2], one.Data[0].Source)
	_, err = db.exec("items", listID, "--source-file", f, "--source", itemSources[0])
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)

	text, err = db.exec("items", listID, "--source", "https://example.com/never")
	require.NoError(t, err, text)
	assert.Contains(t, text, "No items")
}

// An unknown list is not found (exit 3); a bad limit or cursor is a
// usage error (exit 2); the list id is required.
func TestItemsCmd_Refusals(t *testing.T) {
	db := setupTestDB(t)
	listID := seedItemList(t, db, itemSources[0])
	_, err := db.exec("items", "no-such-list")
	assert.Equal(t, output.ExitNotFound, ExitCodeFor(err), "%v", err)
	_, err = db.exec("items", listID, "--limit", "0")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
	_, err = db.exec("items", listID, "--cursor", "%%%")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
	_, err = db.exec("items")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
	_, err = db.exec("items", listID, "--source", strings.Repeat("s", service.MaxPageSourceBytes+1))
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
}

// The highlights and items answers, owner and restricted, are recorded
// as extra fixtures of their route contracts (<contract>.cli-*.json), so
// make eva checks the CLI's output too.
func TestHighlightsItemsCLIEvaFixtures(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedHighlights(t, db)
	listID := seedItemList(t, db, itemSources[:2]...)
	for role, suffix := range map[string]string{dpkmstest.RoleAdmin: "cli-owner", dpkmstest.RoleReader: "cli-restricted"} {
		db.useRole(t, role)
		out, stderr, err := db.execIO(t, "", "capture", "highlights", hlPage, "--format", "json")
		require.NoError(t, err, out+stderr)
		checkCLIFixture(t, "page-captures."+suffix+".json", out)
		out, stderr, err = db.execIO(t, "", "items", listID, "--format", "json")
		require.NoError(t, err, out+stderr)
		checkCLIFixture(t, "list-items."+suffix+".json", out)
	}
}
