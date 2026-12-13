package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/graph"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const (
	itemListURL = "https://papers.example.com/search?q=otters"
	itemQuery   = "otters"
)

// newBundleOn serves the router dpkms serve builds over driver.
func newBundleOn(t *testing.T, driver storage.StorageDriver) *testServerBundle {
	t.Helper()
	svc := service.New(driver, jobs.NewQueue(driver.Jobs()), builtins.Registry(), search.NewEngine(driver), "", nil)
	return &testServerBundle{Server: httptest.NewServer(NewRouter(svc, false, nil)), svc: svc}
}

// newKeyedBundleOn is newBundleOn with a key provider the service and
// the test worker seal with.
func newKeyedBundleOn(t *testing.T, driver storage.StorageDriver) *testServerBundle {
	t.Helper()
	kp, err := keys.NewMemory("k1")
	require.NoError(t, err)
	svc := service.NewWithOptions(driver, jobs.NewQueue(driver.Jobs()), builtins.Registry(), search.NewEngine(driver), "", nil,
		[]service.Option{service.WithKeyProvider(kp)})
	return &testServerBundle{Server: httptest.NewServer(NewRouter(svc, false, nil)), svc: svc, keys: kp}
}

// runItemListSuite runs the item capture and list items cases over the
// driver newDriver opens (SQLite here, Postgres under the integration tag).
func runItemListSuite(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	for name, fn := range map[string]func(*testing.T, func(*testing.T) storage.StorageDriver){
		"FirstItemCreatesListAndEdge":           testCaptureItemFirstItemCreatesListAndEdge,
		"SecondItemReusesList":                  testCaptureItemSecondItemReusesList,
		"DuplicateReturnsExisting":              testCaptureItemDuplicateReturnsExisting,
		"LookupBySourceAndPages":                testListItemsLookupBySourceAndPages,
		"NotAListIs404":                         testListItemsNotAListIs404,
		"HiddenListIsIndistinguishableFromNone": testListItemsHiddenListIsIndistinguishableFromNone,
		"IdempotentReplay":                      testCaptureItemIdempotentReplay,
		"EncryptedItemKeepsNoPlaintext":         testCaptureItemEncryptedKeepsNoPlaintext,
		"ListOutlivesItsLastItem":               testListOutlivesItsLastItem,
		"DuplicateAppliesOnlyTheListLink":       testCaptureItemDuplicateAppliesOnlyTheListLink,
	} {
		t.Run(name, func(t *testing.T) { fn(t, newDriver) })
	}
}

func TestItemList_SQLite(t *testing.T) {
	runItemListSuite(t, func(t *testing.T) storage.StorageDriver { return storageutil.NewTestDriver(t) })
}

// itemBody is an item capture of the otter search list with link.
func itemBody(link, content string) map[string]any {
	return map[string]any{
		"content":  content,
		"source":   link,
		"pipeline": "text.short",
		"fields": map[string]any{
			"title": "Paper " + link, "link": link, "authors": "A. Lutra", "date": "2026-03-01", "summary": "about otters",
		},
		"list": map[string]any{"url": itemListURL, "query": itemQuery, "pages": []string{itemListURL}},
	}
}

// itemDone posts an item capture, expects 202 with a list_id and runs the
// worker until the job completed; it returns the job and the list ID.
func itemDone(t *testing.T, ts *testServerBundle, body map[string]any) (*storage.Job, string) {
	t.Helper()
	code, resp := postCapture(t, ts, "/api/v1/capture/item", body)
	require.Equal(t, http.StatusAccepted, code, "%v", resp)
	require.NotEmpty(t, resp["list_id"], "%v", resp)
	job := runWorkerUntilDone(t, ts, resp["job_id"])
	require.Equal(t, storage.JobCompleted, job.Status, "job error: %s", job.Error)
	return job, resp["list_id"]
}

// containedIn reports the lists item is in (contained-in edges leaving
// it) and the lists naming it (contains edges reaching it).
func containedIn(t *testing.T, ts *testServerBundle, item string) (lists, inverse []string) {
	t.Helper()
	st := ts.svc.Store(ownerCtx()).Edges()
	out, err := st.ListFrom(ownerCtx(), storage.EdgeEndpointObject, item)
	require.NoError(t, err)
	for _, e := range out {
		if e.EdgeType == string(graph.LinkContainedIn) {
			lists = append(lists, e.ToID)
		}
	}
	in, err := st.ListTo(ownerCtx(), storage.EdgeEndpointObject, item)
	require.NoError(t, err)
	for _, e := range in {
		if e.EdgeType == string(graph.LinkContains) {
			inverse = append(inverse, e.FromID)
		}
	}
	return lists, inverse
}

type listItemsPage struct {
	Data       []service.ListItem `json:"data"`
	NextCursor *string            `json:"next_cursor"`
}

func getListItems(t *testing.T, ts *testServerBundle, listID string, query url.Values) (int, listItemsPage, []byte) {
	t.Helper()
	u := ts.URL + "/api/v1/lists/" + url.PathEscape(listID) + "/items"
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	resp, err := http.Get(u)
	require.NoError(t, err)
	defer resp.Body.Close()
	var raw json.RawMessage
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&raw))
	var page listItemsPage
	if resp.StatusCode == http.StatusOK {
		require.NoError(t, json.Unmarshal(raw, &page))
	}
	return resp.StatusCode, page, raw
}

func itemIDs(items []service.ListItem) []string {
	out := []string{}
	for _, it := range items {
		out = append(out, it.ObjectID)
	}
	return out
}

// The first item of a list creates the list object (type list, the list
// in its metadata) and the item's own object, linked list contains item
// (contained-in back); the item keeps its link as source and source key
// and its fields in metadata.data.item.
func testCaptureItemFirstItemCreatesListAndEdge(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	ts := newBundleOn(t, newDriver(t))
	defer ts.Close()
	const link = "https://papers.example.com/p/1"
	job, listID := itemDone(t, ts, itemBody(link, "Otters use tools to open shellfish."))

	list, err := ts.svc.GetObject(ownerCtx(), listID)
	require.NoError(t, err)
	assert.Equal(t, "list", list.Type)
	assert.Equal(t, itemListURL, list.Source)
	assert.Equal(t, service.ListSourceKey(itemListURL, itemQuery, ""), list.SourceKey)
	meta, _ := list.Metadata[service.MetadataList].(map[string]any)
	assert.Equal(t, itemListURL, meta["url"])
	assert.Equal(t, itemQuery, meta["query"])
	assert.Equal(t, []any{itemListURL}, meta["pages"])

	item, err := ts.svc.GetObject(ownerCtx(), job.ResultID)
	require.NoError(t, err)
	assert.Equal(t, link, item.Source)
	assert.Equal(t, link, item.SourceKey)
	data, _ := item.Metadata["data"].(map[string]any)
	fields, _ := data["item"].(map[string]any)
	assert.Equal(t, "A. Lutra", fields["authors"])
	assert.Equal(t, "2026-03-01", fields["date"])
	assert.Equal(t, link, fields["link"])

	lists, inverse := containedIn(t, ts, job.ResultID)
	assert.Equal(t, []string{listID}, lists)
	assert.Equal(t, []string{listID}, inverse)
	parents, _ := partOf(t, ts, job.ResultID)
	assert.Empty(t, parents, "an item is linked to its list, not part-of a page")
}

// A second item of the same (list URL, query) reuses the list object and
// adds its pages; another query is another list.
func testCaptureItemSecondItemReusesList(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	ts := newBundleOn(t, newDriver(t))
	defer ts.Close()
	_, first := itemDone(t, ts, itemBody("https://papers.example.com/p/1", "Otters hold hands while sleeping."))
	second := itemBody("https://papers.example.com/p/2", "Sea otters have the densest fur.")
	second["list"].(map[string]any)["pages"] = []string{itemListURL, itemListURL + "&page=2"}
	job, again := itemDone(t, ts, second)
	assert.Equal(t, first, again, "the second item made another list")
	lists, _ := containedIn(t, ts, job.ResultID)
	assert.Equal(t, []string{first}, lists)
	list, err := ts.svc.GetObject(ownerCtx(), first)
	require.NoError(t, err)
	meta, _ := list.Metadata[service.MetadataList].(map[string]any)
	assert.Equal(t, []any{itemListURL, itemListURL + "&page=2"}, meta["pages"])

	other := itemBody("https://papers.example.com/p/3", "River otters live in burrows.")
	other["list"].(map[string]any)["query"] = "river otters"
	_, otherList := itemDone(t, ts, other)
	assert.NotEqual(t, first, otherList, "another query reused the list")
}

// Collecting an item again (same source) stores nothing new: 200 with the
// stored item's ID and the list, no job. An item without a link is keyed
// on the list URL and its content, so the same content is the same item.
// The same item collected from another list is linked into that list too.
func testCaptureItemDuplicateReturnsExisting(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	ts := newBundleOn(t, newDriver(t))
	defer ts.Close()
	const link = "https://papers.example.com/p/1"
	job, listID := itemDone(t, ts, itemBody(link, "Otters use tools to open shellfish."))
	jobsBefore := countJobs(t, ts)

	code, resp := postCapture(t, ts, "/api/v1/capture/item", itemBody(link, "Otters use tools to open shellfish, revised."))
	require.Equal(t, http.StatusOK, code, "%v", resp)
	assert.Equal(t, job.ResultID, resp["object_id"])
	assert.Equal(t, listID, resp["list_id"])
	assert.Empty(t, resp["job_id"])
	assert.Equal(t, jobsBefore, countJobs(t, ts), "a duplicate item enqueued a job")

	noLink := itemBody("", "An item with no link, about otter dens.")
	delete(noLink, "source")
	delete(noLink["fields"].(map[string]any), "link")
	plain, _ := itemDone(t, ts, noLink)
	item, err := ts.svc.GetObject(ownerCtx(), plain.ResultID)
	require.NoError(t, err)
	assert.Equal(t, service.ItemSource("", itemListURL, "An item with no link, about otter dens."), item.SourceKey)
	code, resp = postCapture(t, ts, "/api/v1/capture/item", noLink)
	require.Equal(t, http.StatusOK, code, "%v", resp)
	assert.Equal(t, plain.ResultID, resp["object_id"])

	elsewhere := itemBody(link, "Otters use tools to open shellfish.")
	elsewhere["list"] = map[string]any{"url": "https://reading.example.com/list"}
	code, resp = postCapture(t, ts, "/api/v1/capture/item", elsewhere)
	require.Equal(t, http.StatusOK, code, "%v", resp)
	assert.Equal(t, job.ResultID, resp["object_id"])
	require.NotEqual(t, listID, resp["list_id"])
	lists, inverse := containedIn(t, ts, job.ResultID)
	assert.ElementsMatch(t, []string{listID, resp["list_id"]}, lists)
	assert.ElementsMatch(t, []string{listID, resp["list_id"]}, inverse)
}

func countJobs(t *testing.T, ts *testServerBundle) int {
	t.Helper()
	jobs, _, err := ts.svc.ListJobs(ownerCtx(), storage.JobFilter{Limit: 100})
	require.NoError(t, err)
	return len(jobs)
}

// GET /lists/{id}/items lists the list's items oldest first; source keeps
// the one item under it (none for a source not captured); limit and
// cursor page through them.
func testListItemsLookupBySourceAndPages(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	ts := newBundleOn(t, newDriver(t))
	defer ts.Close()
	const one, two = "https://papers.example.com/p/1", "https://papers.example.com/p/2"
	first, listID := itemDone(t, ts, itemBody(one, "Otters use tools to open shellfish."))
	second, _ := itemDone(t, ts, itemBody(two, "Sea otters have the densest fur."))

	code, page, raw := getListItems(t, ts, listID, nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.ElementsMatch(t, []string{first.ResultID, second.ResultID}, itemIDs(page.Data))
	assert.Nil(t, page.NextCursor)

	code, page, raw = getListItems(t, ts, listID, url.Values{"source": {two}})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	require.Len(t, page.Data, 1)
	assert.Equal(t, second.ResultID, page.Data[0].ObjectID)
	assert.Equal(t, two, page.Data[0].Source)
	assert.False(t, page.Data[0].CreatedAt.IsZero())
	assert.NotContains(t, string(raw), "stance", "an item row carries no stance")

	code, page, raw = getListItems(t, ts, listID, url.Values{"source": {"https://papers.example.com/p/9"}})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.Empty(t, page.Data)
	assert.JSONEq(t, `{"data":[],"next_cursor":null}`, string(raw))

	code, page, raw = getListItems(t, ts, listID, url.Values{"limit": {"1"}})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	require.Len(t, page.Data, 1)
	require.NotNil(t, page.NextCursor)
	seen := page.Data[0].ObjectID
	code, page, raw = getListItems(t, ts, listID, url.Values{"limit": {"1"}, "cursor": {*page.NextCursor}})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	require.Len(t, page.Data, 1)
	assert.NotEqual(t, seen, page.Data[0].ObjectID)
	assert.Nil(t, page.NextCursor)
}

// Refused item bodies and lookups.
func TestCaptureItem_Refusals(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	base := func() map[string]any { return itemBody("https://papers.example.com/p/1", "otters") }
	for name, c := range map[string]struct {
		mutate func(map[string]any)
		code   string
	}{
		"no content":  {func(b map[string]any) { delete(b, "content") }, "MISSING_CONTENT"},
		"no list":     {func(b map[string]any) { delete(b, "list") }, "MISSING_LIST"},
		"no list url": {func(b map[string]any) { b["list"] = map[string]any{"query": "q"} }, "MISSING_LIST"},
		"source_key":  {func(b map[string]any) { b["source_key"] = "k" }, "INVALID_REQUEST"},
		"attach_to":   {func(b map[string]any) { b["attach_to"] = "obj" }, "INVALID_REQUEST"},
		"bad stance":  {func(b map[string]any) { b["stance"] = "maybe" }, "INVALID_REQUEST"},
		"long list": {func(b map[string]any) {
			b["list"] = map[string]any{"url": "https://x.example/" + string(make([]byte, 600))}
		}, "INVALID_REQUEST"},
		"authors list": {func(b map[string]any) { b["fields"] = map[string]any{"authors": []string{"a"}} }, "BAD_REQUEST"},
	} {
		t.Run(name, func(t *testing.T) {
			b := base()
			c.mutate(b)
			code, resp := postCapture(t, ts, "/api/v1/capture/item", b)
			assert.Equal(t, http.StatusBadRequest, code, "%v", resp)
			var e ErrorEnvelope
			require.NoError(t, json.Unmarshal([]byte(resp["raw"]), &e), "%v", resp)
			assert.Equal(t, c.code, e.Error.Code)
			assert.Equal(t, 0, countJobs(t, ts), "a refused item enqueued a job")
		})
	}
	lists, _, err := ts.svc.Store(ownerCtx()).Objects().List(ownerCtx(), storage.ObjectFilter{Type: "list"})
	require.NoError(t, err)
	assert.Empty(t, lists, "a refused item created a list")

	_, listID := itemDone(t, ts, base())
	for name, q := range map[string]url.Values{
		"bad cursor": {"cursor": {"not-a-cursor"}},
		"limit 0":    {"limit": {"0"}},
		"limit big":  {"limit": {"501"}},
	} {
		t.Run(name, func(t *testing.T) {
			code, _, raw := getListItems(t, ts, listID, q)
			assert.Equal(t, http.StatusBadRequest, code, "%s", raw)
			assert.Contains(t, string(raw), CodeInvalidParam)
		})
	}
}

// An unknown id, or an object that is not a list, is 404 NOT_FOUND.
func testListItemsNotAListIs404(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	ts := newBundleOn(t, newDriver(t))
	defer ts.Close()
	job, _ := itemDone(t, ts, itemBody("https://papers.example.com/p/1", "otters"))
	for _, id := range []string{"no-such-list", job.ResultID} {
		code, _, raw := getListItems(t, ts, id, url.Values{"source": {"https://papers.example.com/p/1"}})
		assert.Equal(t, http.StatusNotFound, code, "%s", raw)
		assert.JSONEq(t, `{"error":{"code":"NOT_FOUND","message":"list not found","details":{}}}`, string(raw))
	}
}

// serveListItemsAs runs GET /lists/{id}/items?query as viewer.
func serveListItemsAs(t *testing.T, v sharing.Viewer, svc *service.Service, id, query string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(sharing.WithViewer(context.Background(), v), http.MethodGet,
		"/api/v1/lists/"+id+"/items?"+query, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", id)
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	rr := httptest.NewRecorder()
	ListItems(svc).ServeHTTP(rr, req)
	return rr
}

// A viewer that cannot see the owner's list cannot learn it, or an item
// in it, exists: its answer, source lookup included, is the 404 an
// unknown id gets, byte for byte.
func testListItemsHiddenListIsIndistinguishableFromNone(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	ts := newBundleOn(t, newDriver(t))
	defer ts.Close()
	const link = "https://papers.example.com/p/1"
	_, listID := itemDone(t, ts, itemBody(link, "Otters use tools to open shellfish."))
	alice := principalViewer(t, "prn_alice")

	missing := serveListItemsAs(t, alice, ts.svc, "no-such-list", "source="+url.QueryEscape(link))
	require.Equal(t, http.StatusNotFound, missing.Code, "%s", missing.Body)
	for _, q := range []string{"", "source=" + url.QueryEscape(link), "source=" + url.QueryEscape("https://papers.example.com/p/9")} {
		hidden := serveListItemsAs(t, alice, ts.svc, listID, q)
		assert.Equal(t, http.StatusNotFound, hidden.Code, "%q: %s", q, hidden.Body)
		assert.Equal(t, missing.Body.String(), hidden.Body.String(), "%q", q)
	}

	owner := serveListItemsAs(t, sharing.Unrestricted, ts.svc, listID, "source="+url.QueryEscape(link))
	assert.Equal(t, http.StatusOK, owner.Code, "%s", owner.Body)
}

// A restricted principal sending a stance on an item is refused 403
// OWNER_ONLY_FIELD before anything is stored: no list, no job.
func TestCaptureItem_RestrictedStanceIsForbidden(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	body := itemBody("https://papers.example.com/p/1", "otters")
	body["stance"] = "agree"
	rr := serveCaptureAs(t, principalViewer(t, "prn_alice"), CaptureItem(ts.svc), "/api/v1/capture/item", body)
	var e ErrorEnvelope
	_ = json.Unmarshal(rr.Body.Bytes(), &e)
	assert.Equal(t, http.StatusForbidden, rr.Code, "%s", rr.Body)
	assert.Equal(t, "OWNER_ONLY_FIELD", e.Error.Code)
	assert.Equal(t, 0, countJobs(t, ts))
	lists, _, err := ts.svc.Store(ownerCtx()).Objects().List(ownerCtx(), storage.ObjectFilter{Type: "list"})
	require.NoError(t, err)
	assert.Empty(t, lists)
}

// A restricted caller with no principal is refused 403
// PRINCIPAL_REQUIRED: it has no list of its own. Nothing is stored: no
// list, no job.
func TestCaptureItem_UnresolvedPrincipalIsForbidden(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	rr := serveCaptureAs(t, sharing.Viewer{}, CaptureItem(ts.svc), "/api/v1/capture/item", itemBody("https://papers.example.com/p/1", "otters"))
	var e ErrorEnvelope
	_ = json.Unmarshal(rr.Body.Bytes(), &e)
	assert.Equal(t, http.StatusForbidden, rr.Code, "%s", rr.Body)
	assert.Equal(t, CodePrincipalRequired, e.Error.Code)
	assert.Equal(t, 0, countJobs(t, ts))
	lists, _, err := ts.svc.Store(ownerCtx()).Objects().List(ownerCtx(), storage.ObjectFilter{Type: "list"})
	require.NoError(t, err)
	assert.Empty(t, lists)
}

// An item replayed with its idempotency key before its job ran resolves
// to the first job.
func testCaptureItemIdempotentReplay(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	ts := newBundleOn(t, newDriver(t))
	defer ts.Close()
	body := itemBody("https://papers.example.com/p/1", "otters")
	body["idempotency_key"] = "item-retry-1"
	code, first := postCapture(t, ts, "/api/v1/capture/item", body)
	require.Equal(t, http.StatusAccepted, code, "%v", first)
	code, again := postCapture(t, ts, "/api/v1/capture/item", body)
	require.Equal(t, http.StatusAccepted, code, "%v", again)
	assert.Equal(t, first["job_id"], again["job_id"])
	assert.Equal(t, first["list_id"], again["list_id"])
	assert.Equal(t, 1, countJobs(t, ts))
}

// An item sent with encrypt keeps nothing of its content or its fields
// in clear: the stored row, read straight from the store, holds none of
// them (fields are dropped: metadata is not sealed), and the content
// reads back sealed and whole through the service.
func testCaptureItemEncryptedKeepsNoPlaintext(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	driver := newDriver(t)
	ts := newKeyedBundleOn(t, driver)
	defer ts.Close()
	const content = "Quokkas forage at dusk near Rottnest wells."
	fields := map[string]any{
		"title": "Nocturnal quokka foraging", "link": "https://papers.example.com/p/quokka-77",
		"authors": "B. Setonix", "date": "2025-11-30", "summary": "Field notes on quokka dusk foraging.",
	}
	body := map[string]any{
		"content": content, "pipeline": "text.short", "encrypt": true, "fields": fields,
		"list": map[string]any{"url": itemListURL, "query": itemQuery},
	}
	job, _ := itemDone(t, ts, body)

	row, err := driver.Objects().Get(ownerCtx(), job.ResultID)
	require.NoError(t, err)
	require.True(t, row.Encrypted)
	raw, err := json.Marshal(row)
	require.NoError(t, err)
	for _, plain := range []string{content, "Quokkas forage", "quokka-77"} {
		assert.NotContains(t, string(raw), plain)
	}
	for k, v := range fields {
		assert.NotContains(t, string(raw), v.(string), "fields.%s stored in clear", k)
	}
	assert.Nil(t, row.Metadata["data"], "an encrypted item kept its fields")
	assert.Equal(t, itemListURL, row.Source, "an encrypted item's source is the list URL, not its link")

	stored, err := ts.svc.Store(ownerCtx()).Jobs().Get(ownerCtx(), job.ID)
	require.NoError(t, err)
	assert.Empty(t, stored.UserData, "the job kept the encrypted item's fields")

	got, err := ts.svc.GetObject(ownerCtx(), job.ResultID)
	require.NoError(t, err)
	require.NoError(t, ts.svc.DecryptObject(ownerCtx(), got))
	assert.Equal(t, content, got.RawContent)
}

// The list object is not covered by its items' expiry or erasure: when
// its only item is erased the list stays, its items read [], and the
// normal object delete removes it.
func testListOutlivesItsLastItem(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	ts := newBundleOn(t, newDriver(t))
	defer ts.Close()
	const link = "https://papers.example.com/p/1"
	_, listID := itemDone(t, ts, itemBody(link, "Otters use tools to open shellfish."))

	resp := do(t, http.MethodDelete, ts.URL+"/api/v1/objects/by-source?source_key="+url.QueryEscape(link))
	require.Equal(t, http.StatusOK, resp, "erase the item")
	code, _, raw := getListItems(t, ts, listID, nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.JSONEq(t, `{"data":[],"next_cursor":null}`, string(raw))

	require.Equal(t, http.StatusNoContent, do(t, http.MethodDelete, ts.URL+"/api/v1/objects/"+listID))
	assert.Equal(t, http.StatusNotFound, do(t, http.MethodGet, ts.URL+"/api/v1/objects/"+listID))
	code, _, raw = getListItems(t, ts, listID, nil)
	assert.Equal(t, http.StatusNotFound, code, "%s", raw)
}

// do sends method to u with no body and returns the status.
func do(t *testing.T, method, u string) int {
	t.Helper()
	req, err := http.NewRequest(method, u, nil)
	require.NoError(t, err)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	return resp.StatusCode
}

// A duplicate item (same source) sent with other content, stance, hints
// and note applies none of them and does not reinforce the stored item:
// the only change is its link into the new list.
func testCaptureItemDuplicateAppliesOnlyTheListLink(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	ts := newBundleOn(t, newDriver(t))
	defer ts.Close()
	const link = "https://papers.example.com/p/1"
	first := itemBody(link, "Otters use tools to open shellfish.")
	first["stance"], first["hints"], first["note"] = "agree", []string{"otters"}, "first note"
	job, listID := itemDone(t, ts, first)
	before, err := ts.svc.GetObject(ownerCtx(), job.ResultID)
	require.NoError(t, err)

	dup := itemBody(link, "A different body about beavers.")
	dup["stance"], dup["hints"], dup["note"] = "disagree", []string{"beavers"}, "second note"
	dup["fields"] = map[string]any{"title": "Beavers", "link": link, "authors": "C. Castor", "summary": "about beavers"}
	dup["list"] = map[string]any{"url": "https://reading.example.com/list"}
	code, resp := postCapture(t, ts, "/api/v1/capture/item", dup)
	require.Equal(t, http.StatusOK, code, "%v", resp)
	require.Equal(t, job.ResultID, resp["object_id"])
	other := resp["list_id"]
	require.NotEmpty(t, other)
	require.NotEqual(t, listID, other)

	after, err := ts.svc.GetObject(ownerCtx(), job.ResultID)
	require.NoError(t, err)
	assert.Equal(t, before.RawContent, after.RawContent)
	assert.Equal(t, before.TextContent, after.TextContent)
	assert.Equal(t, before.Stance, after.Stance)
	assert.Equal(t, before.StanceHistory, after.StanceHistory)
	assert.Equal(t, before.Tags, after.Tags)
	assert.Equal(t, before.InboxNote, after.InboxNote)
	assert.Equal(t, before.Metadata, after.Metadata)
	assert.Equal(t, before.ReinforcementCount, after.ReinforcementCount)
	assert.Equal(t, before.LastReinforcedAt, after.LastReinforcedAt)
	assert.Equal(t, before.ChangeSeq, after.ChangeSeq)
	lists, inverse := containedIn(t, ts, job.ResultID)
	assert.ElementsMatch(t, []string{listID, other}, lists)
	assert.ElementsMatch(t, []string{listID, other}, inverse)
}

// POST /capture/item reads at most the analyze body limit, as /analyze
// does: over it on a protected instance is 413 PAYLOAD_TOO_LARGE and
// nothing is stored; a private instance has no limit.
func TestCaptureItem_BodyLimit(t *testing.T) {
	const capBytes = 1 << 20
	big := itemBody("https://papers.example.com/p/1", strings.Repeat("a", capBytes+(4<<20)))
	for _, tc := range []struct {
		access string
		want   int
	}{
		{config.AccessProtected, http.StatusRequestEntityTooLarge},
		{config.AccessPrivate, http.StatusAccepted},
	} {
		t.Run(tc.access, func(t *testing.T) {
			ts := newTestServerBundle(t)
			defer ts.Close()
			ts.svc.Cfg.Server.Access = tc.access
			ts.svc.Cfg.Server.MaxAnalyzeBytes = capBytes
			code, resp := postCapture(t, ts, "/api/v1/capture/item", big)
			require.Equal(t, tc.want, code, "%v", resp)
			if tc.want != http.StatusRequestEntityTooLarge {
				return
			}
			var e ErrorEnvelope
			require.NoError(t, json.Unmarshal([]byte(resp["raw"]), &e), "%v", resp)
			assert.Equal(t, "PAYLOAD_TOO_LARGE", e.Error.Code)
			assert.Equal(t, 0, countJobs(t, ts))
			lists, _, err := ts.svc.Store(ownerCtx()).Objects().List(ownerCtx(), storage.ObjectFilter{Type: "list"})
			require.NoError(t, err)
			assert.Empty(t, lists)
		})
	}
}
