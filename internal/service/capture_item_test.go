package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/graph"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// seedList stores an owner's list object under the list key of url and
// links it to items (contains).
func seedList(t *testing.T, driver storage.StorageDriver, id, url string, items ...string) {
	t.Helper()
	key := ListSourceKey(url, "", "")
	require.NoError(t, driver.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
		ID: id, Type: "list", Source: url, SourceKey: key, Status: storage.ObjectStatusActive,
		ContentHash: storageutil.ContentHash("", key), CreatedAt: regrNow, UpdatedAt: regrNow,
		Metadata: map[string]any{MetadataList: map[string]any{"url": url, "pages": []any{}}},
	}))
	for _, it := range items {
		require.NoError(t, driver.Edges().Create(ownerCtx(), &storage.Edge{
			ID: id + "->" + it, FromType: storage.EdgeEndpointObject, FromID: id,
			ToType: storage.EdgeEndpointObject, ToID: it, EdgeType: string(graph.LinkContains), Weight: 1, CreatedAt: time.Now().UTC(),
		}))
	}
}

func itemIDsOf(items []ListItem) []string {
	out := []string{}
	for _, it := range items {
		out = append(out, it.ObjectID)
	}
	return out
}

// A list the restricted writer cannot see is not found, whatever source
// it asks for.
func TestListItems_HiddenListNotFound(t *testing.T) {
	svc, driver := jpEnv(t)
	seedList(t, driver, "jp-list", "https://example.com/list", "jp-vis", "jp-hid")
	ctx := writerCtx(t, driver)
	for _, src := range []string{"", "doc:vis", "doc:hid"} {
		_, _, err := svc.listItems(ctx, "jp-list", ListItemsQuery{Source: src})
		require.ErrorIs(t, err, ErrListNotFound, "source %q", src)
		require.ErrorIs(t, err, storage.ErrNotFound)
	}
}

// A writer that sees the list but not every item is listed only the
// items it sees: a source lookup of a hidden item answers as for an item
// never captured.
func TestListItems_HiddenItemsNotListed(t *testing.T) {
	svc, driver := jpEnv(t)
	seedList(t, driver, "jp-list", "https://example.com/list", "jp-vis", "jp-hid")
	sharingtest.Grant(t, driver, sharing.Policy{Name: "jp-lists", Data: "type==list"}, jpWriter)
	ctx := writerCtx(t, driver)

	items, next, err := svc.listItems(ctx, "jp-list", ListItemsQuery{})
	require.NoError(t, err)
	assert.Equal(t, []string{"jp-vis"}, itemIDsOf(items))
	assert.Empty(t, next)

	items, _, err = svc.listItems(ctx, "jp-list", ListItemsQuery{Source: "doc:hid"})
	require.NoError(t, err)
	assert.Empty(t, items)
	never, _, err := svc.listItems(ctx, "jp-list", ListItemsQuery{Source: "doc:never"})
	require.NoError(t, err)
	assert.Equal(t, never, items)

	owner, _, err := svc.listItems(ownerCtx(), "jp-list", ListItemsQuery{})
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"jp-vis", "jp-hid"}, itemIDsOf(owner))
}

// An object that is not a list is not found as a list.
func TestListItems_NotAList(t *testing.T) {
	svc, _ := jpEnv(t)
	_, _, err := svc.listItems(ownerCtx(), "jp-vis", ListItemsQuery{})
	require.ErrorIs(t, err, ErrListNotFound)
}

// The cursor pages through items in (created_at, id) order; one this
// server did not hand out is refused.
func TestListItems_Cursor(t *testing.T) {
	svc, driver := jpEnv(t)
	seedList(t, driver, "jp-list", "https://example.com/list", "jp-vis", "jp-hid")
	first, next, err := svc.listItems(ownerCtx(), "jp-list", ListItemsQuery{Limit: 1})
	require.NoError(t, err)
	require.Len(t, first, 1)
	require.NotEmpty(t, next)
	second, last, err := svc.listItems(ownerCtx(), "jp-list", ListItemsQuery{Limit: 1, Cursor: next})
	require.NoError(t, err)
	require.Len(t, second, 1)
	assert.Empty(t, last)
	assert.Equal(t, []string{"jp-hid", "jp-vis"}, []string{first[0].ObjectID, second[0].ObjectID}, "same created_at: by id")

	for _, c := range []string{"%%%", "bm8tc2VwYXJhdG9y", "eHx5"} {
		_, _, err := svc.listItems(ownerCtx(), "jp-list", ListItemsQuery{Cursor: c})
		require.ErrorIs(t, err, ErrInvalidCursor, "cursor %q", c)
	}
}

// A restricted writer's list is its own: its key carries the writer's
// principal, so it never meets the owner's list under the plain key,
// hidden or shared. The writer gets a list of its own and the job links
// the item into it; the owner's list keeps its pages and gains no item.
func TestCaptureItem_RestrictedWriterGetsItsOwnList(t *testing.T) {
	for name, shared := range map[string]bool{"hidden owner list": false, "shared owner list": true} {
		t.Run(name, func(t *testing.T) {
			svc, driver := jpEnv(t)
			const url = "https://example.com/list"
			seedList(t, driver, "jp-list", url)
			if shared {
				sharingtest.Grant(t, driver, sharing.Policy{Name: "jp-lists", Data: "type==list"}, jpWriter)
			}
			ctx := writerCtx(t, driver)
			res, err := svc.captureItemAdmitted(ctx, AnalyzeRequest{Content: "an item", Type: "text", Pipeline: "regr", Source: url, SuppliedContent: true},
				ItemCapture{List: ItemList{URL: url, Pages: []string{url + "?page=2"}}})
			require.NoError(t, err)
			require.NotEmpty(t, res.ListID)
			assert.NotEqual(t, "jp-list", res.ListID)
			job, err := svc.Queue.Get(context.Background(), res.JobID)
			require.NoError(t, err)
			assert.Equal(t, res.ListID, job.UserListOf, "an item job names its list")
			assert.Empty(t, job.UserPartOf, "an item job is not attached")

			own, err := driver.Objects().Get(ownerCtx(), res.ListID)
			require.NoError(t, err)
			assert.Equal(t, ListSourceKey(url, "", jpWriter), own.SourceKey)
			owner, err := driver.Objects().Get(ownerCtx(), "jp-list")
			require.NoError(t, err)
			assert.Empty(t, listPages(owner), "the writer's pages reached the owner's list")
			out, err := driver.Edges().ListFrom(ownerCtx(), storage.EdgeEndpointObject, "jp-list")
			require.NoError(t, err)
			assert.Empty(t, out, "the writer linked into the owner's list")
		})
	}
}

// An item whose source names an object the writer cannot see is not
// answered as that object: the capture is enqueued as a new item.
func TestCaptureItem_HiddenSourceIsNotExisting(t *testing.T) {
	svc, driver := jpEnv(t)
	sharingtest.Grant(t, driver, sharing.Policy{Name: "jp-lists", Data: "type==list"}, jpWriter)
	ctx := writerCtx(t, driver)
	res, err := svc.captureItemAdmitted(ctx, AnalyzeRequest{Content: "an item", Type: "text", Pipeline: "regr", Source: "doc:hid", SuppliedContent: true},
		ItemCapture{Source: "doc:hid", List: ItemList{URL: "https://example.com/other"}})
	require.NoError(t, err)
	assert.False(t, res.Existing)
	assert.Empty(t, res.ObjectID)
	assert.NotEmpty(t, res.JobID)
	assert.NotEmpty(t, res.ListID)
}

func TestItemKeys(t *testing.T) {
	assert.Equal(t, "https://e.com/l#list", ListSourceKey("https://e.com/l", "", ""))
	assert.Equal(t, "https://e.com/l#list:"+shortHash("q"), ListSourceKey("https://e.com/l", "q", ""))
	assert.Equal(t, "https://e.com/l#list@prn_a", ListSourceKey("https://e.com/l", "", "prn_a"))
	assert.Equal(t, "https://e.com/l#list:"+shortHash("q")+"@prn_a", ListSourceKey("https://e.com/l", "q", "prn_a"))
	assert.Len(t, shortHash("q"), 16)
	assert.Equal(t, "https://e.com/p/1", ItemSource("https://e.com/p/1", "https://e.com/l", "c"))
	assert.Equal(t, "https://e.com/l#item:"+shortHash("c"), ItemSource("", "https://e.com/l", "c"))
}

// A restricted caller with no principal has no list of its own to land
// in: every such caller would share one key. Its item capture is
// ErrItemNoPrincipal and stores nothing: no job, no list.
func TestCaptureItem_UnresolvedPrincipalRefused(t *testing.T) {
	svc, driver := jpEnv(t)
	ctx := sharing.WithViewer(context.Background(), sharing.Viewer{})
	_, err := svc.captureItemAdmitted(ctx, AnalyzeRequest{Content: "an item", Type: "text", Pipeline: "regr", Source: "https://example.com/l", SuppliedContent: true},
		ItemCapture{List: ItemList{URL: "https://example.com/l"}})
	require.ErrorIs(t, err, ErrItemNoPrincipal)
	jobs, _, err := driver.Jobs().List(ownerCtx(), storage.JobFilter{Limit: 10})
	require.NoError(t, err)
	assert.Empty(t, jobs, "a refused item capture enqueued a job")
	lists, _, err := driver.Objects().List(ownerCtx(), storage.ObjectFilter{Type: "list", Limit: 10})
	require.NoError(t, err)
	assert.Empty(t, lists, "a refused item capture created a list")
}

// The principal part of a list key is escaped: a principal id holding
// "@" or "#" cannot make its key another principal's or the owner's.
func TestItemKeys_PrincipalEscaped(t *testing.T) {
	const u = "https://e.com/l"
	assert.Equal(t, u+"#list@a%40b%23list", ListSourceKey(u, "", "a@b#list"))
	assert.NotEqual(t, ListSourceKey(u+"#list@p", "", "q"), ListSourceKey(u, "", "p#list@q"))
	assert.NotContains(t, strings.TrimPrefix(ListSourceKey(u, "", "x@y"), u+"#list@"), "@")
}
