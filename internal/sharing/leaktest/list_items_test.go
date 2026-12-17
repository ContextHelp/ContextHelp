package leaktest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/graph"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/pkg/taxonomy"
)

// Two list objects over the corpus: a shared list a policy opens to the
// colleague, the partner and the both principal (not to the agent key,
// bound to its own policy, nor to the expired or revoked person), and a
// list no policy opens. Each item is a copy of a corpus row under its own
// id and source key, seen by whoever sees that row: the shared list holds
// a copy of the contact every viewer sees, of the personal-tagged contact
// only some see and of the owner-only Sarah note; the hidden list holds a
// copy of the contact every viewer sees. An item's id and source contain
// its row's id, so the leak checks over a row hidden from a principal
// cover the item too.
const (
	listShared    = "leak-list-shared"
	listHidden    = "leak-list-hidden"
	listSharedTag = "leak-shared-list"
	// listItemsMiss is a source no item was ever captured under.
	listItemsMiss = "https://leak.example/item/never-captured"
)

// listSeers are the principals the shared list's policy reaches.
var listSeers = []string{NameColleague, NamePartner, NameBoth}

// listMembers maps each list to the corpus rows its items copy.
var listMembers = map[string][]string{
	listShared: {ContactSarah, ContactPersonalTag, NoteSarah},
	listHidden: {ContactSarah},
}

// sharedLists opens every field of the lists tagged listSharedTag.
func sharedLists() sharing.Policy {
	return sharing.Policy{
		Name: "leak-shared-lists", Data: "type==list;tag==" + listSharedTag,
		Fields: map[string][]string{taxonomy.TypeList: {sharing.FieldAll}},
	}
}

// listItem is the id of the item copying corpus row id.
func listItem(id string) string { return "leak-item-" + id }

// itemSource is the source key of the item copying corpus row id.
func itemSource(id string) string { return "https://leak.example/item/" + id }

// seedLists stores the items, each with the owner's stance and capture
// note, the two lists and their contains edges, and grants the shared
// list's policy.
func seedLists(t *testing.T, f *Fixture) {
	t.Helper()
	ctx := context.Background()
	driver := f.Server.Driver
	at := time.Date(2026, 10, 15, 13, 0, 0, 0, time.UTC)
	items := map[string]bool{}
	for _, rows := range listMembers {
		for _, id := range rows {
			if items[id] {
				continue
			}
			items[id] = true
			o, err := driver.Objects().Get(ctx, id)
			require.NoError(t, err)
			o.ID, o.ContentHash, o.Graph = listItem(id), "sha256:"+listItem(id), nil
			o.Source, o.SourceKey, o.InboxNote = itemSource(id), itemSource(id), CanaryInboxNote
			o.CreatedAt, o.UpdatedAt = at, at
			f.create(t, o)
			_, err = driver.Objects().SetStance(ctx, o.ID, storage.StanceUpdate{
				Next: storage.StancePtr(storage.StanceLeanDisagree), By: CanaryStanceBy, At: at,
			})
			require.NoError(t, err)
		}
	}
	for id, rows := range listMembers {
		o := &storage.KnowledgeObject{
			ID: id, Type: taxonomy.TypeList, Status: storage.ObjectStatusActive, RawContent: "list " + id,
			ContentHash: "sha256:" + id, Source: "https://leak.example/" + id, SourceKey: "https://leak.example/" + id + "#list",
			Metadata:  map[string]any{"list": map[string]any{"url": "https://leak.example/" + id}},
			CreatedAt: at, UpdatedAt: at,
		}
		if id == listShared {
			o.Tags = []storage.Tag{{Label: listSharedTag}}
		}
		f.create(t, o)
		for _, row := range rows {
			item := listItem(row)
			for _, e := range []*storage.Edge{
				{ID: id + "-contains-" + item, FromType: "object", FromID: id, ToType: "object", ToID: item, EdgeType: string(graph.LinkContains), Weight: 1, CreatedAt: at},
				{ID: id + "-contained-in-" + item, FromType: "object", FromID: item, ToType: "object", ToID: id, EdgeType: string(graph.LinkContainedIn), Weight: 1, CreatedAt: at},
			} {
				require.NoError(t, driver.Edges().Create(ctx, e))
			}
		}
	}
	sharingtest.Grant(t, driver, sharedLists(), ColleagueID, PartnerID, BothID)
}

type listItemsAnswer struct {
	Data []struct {
		ObjectID string `json:"object_id"`
		Source   string `json:"source"`
	} `json:"data"`
}

// GET /lists/{id}/items as every restricted principal: a list it cannot
// see answers the 404 an unknown id gets, byte for byte, whatever the
// source asked; a list it sees lists only the items it sees, and a
// source lookup for a hidden item answers exactly as one for a source
// never captured. No row carries a stance, stance history or note (the
// items carry all three), and no answer names a
// hidden row. The owner sees every item of both lists.
func TestListItemsRevealOnlyVisibleItems(t *testing.T) {
	listItemsRevealOnlyVisibleItems(t, storageutil.NewTestDriver)
}

func listItemsRevealOnlyVisibleItems(t *testing.T, newDriver driverFunc) {
	f := Start(t, newDriver(t))
	seedLists(t, f)
	ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
	defer cancel()
	get := func(p Principal, list, source string) Result {
		path := "/lists/" + list + "/items"
		if source != "" {
			path += "?source=" + url.QueryEscape(source)
		}
		r, err := f.HTTP(ctx, p, http.MethodGet, path, nil)
		require.NoError(t, err)
		r.route = HTTPKey(http.MethodGet, "/lists/{id}/items")
		return r
	}
	sources := []string{"", itemSource(ContactSarah), itemSource(NoteSarah), listItemsMiss}

	for _, p := range f.Restricted() {
		for _, source := range sources {
			none := get(p, none, source)
			hidden := get(p, listHidden, source)
			if !p.Revoked {
				assert.Equal(t, http.StatusNotFound, none.Status, "%s %q: %s", p.Name, source, none.Body)
			}
			assert.Equal(t, none.Status, hidden.Status, "%s %q: hidden list and no list answer differently", p.Name, source)
			assert.Equal(t, string(none.Body), string(hidden.Body), "%s %q", p.Name, source)
			AssertNoLeak(t, f, p, hidden.route, hidden)

			shared := get(p, listShared, source)
			AssertNoLeak(t, f, p, shared.route, shared)
			assert.NotContains(t, string(shared.Body), listHidden, p.Name)
			if !slices.Contains(listSeers, p.Name) {
				assert.Equal(t, none.Status, shared.Status, "%s %q: unshared list answers unlike no list", p.Name, source)
				assert.Equal(t, string(none.Body), string(shared.Body), "%s %q", p.Name, source)
				continue
			}
			require.Equal(t, http.StatusOK, shared.Status, "%s %q: %s", p.Name, source, shared.Body)
			for _, banned := range []string{`"stance`, `"note"`, CanaryStanceBy, CanaryInboxNote} {
				assert.NotContains(t, string(shared.Body), banned, "%s %q", p.Name, source)
			}
			var got listItemsAnswer
			require.NoError(t, json.Unmarshal(shared.Body, &got), "%s", shared.Body)
			var ids []string
			for _, row := range got.Data {
				ids = append(ids, row.ObjectID)
			}
			var want []string
			for _, id := range listMembers[listShared] {
				if slices.Contains(f.VisibleObjects(p), id) && (source == "" || source == itemSource(id)) {
					want = append(want, listItem(id))
				}
			}
			assert.ElementsMatch(t, want, ids, "%s %q", p.Name, source)
		}
		if slices.Contains(listSeers, p.Name) {
			assert.Equal(t, string(get(p, listShared, listItemsMiss).Body), string(get(p, listShared, itemSource(NoteSarah)).Body),
				"%s: a hidden item's source answers unlike a source never captured", p.Name)
		}
	}

	owner := f.Principal(NameOwner)
	for list, rows := range listMembers {
		var ids []string
		for _, id := range rows {
			ids = append(ids, listItem(id))
		}
		r := get(owner, list, "")
		require.Equal(t, http.StatusOK, r.Status, "%s: %s", list, r.Body)
		var got listItemsAnswer
		require.NoError(t, json.Unmarshal(r.Body, &got))
		var gotIDs []string
		for _, row := range got.Data {
			gotIDs = append(gotIDs, row.ObjectID)
		}
		assert.ElementsMatch(t, ids, gotIDs, list)
	}
}

// listWriter is a restricted principal holding write:objects (role
// writer) that sees the shared list and no corpus row.
const (
	listWriterName = "list-writer"
	listWriterID   = "prn_leaktest_list_writer"
)

// seedListWriter creates the list writer, grants it the shared list's
// policy and mints its key.
func seedListWriter(t *testing.T, f *Fixture) Principal {
	t.Helper()
	ctx := context.Background()
	driver := f.Server.Driver
	sharingtest.EnsurePrincipal(t, driver, listWriterID, storage.PrincipalKindPerson, authn.RoleWriter)
	require.NoError(t, driver.Entitlements().Upsert(ctx, &storage.RegistryEntitlement{
		Kind: storage.EntitlementInbound, RegistryName: listWriterID, Plan: "inbound", Namespaces: []string{"*"}, FetchedAt: time.Now(),
	}))
	sharingtest.Grant(t, driver, sharedLists(), listWriterID)
	secret, _, err := authn.NewKeysOver(driver.Auth(), nil).Mint(ctx, authn.MintKey{PrincipalID: listWriterID, Name: "leaktest " + listWriterName})
	require.NoError(t, err)
	v, err := sharing.CompileFor(ctx, driver.Sharing(), listWriterID, "", time.Now())
	require.NoError(t, err)
	return Principal{Name: listWriterName, ID: listWriterID, Token: secret, viewer: v}
}

// itemCaptureBody is an item capture of source into the list at listURL.
func itemCaptureBody(listURL, source string) map[string]any {
	return map[string]any{
		"content": "an item " + source, "source": source, "pipeline": "text.short",
		"fields": map[string]any{"title": "An item", "link": source},
		"list":   map[string]any{"url": listURL, "pages": []string{listURL + "?page=2"}},
	}
}

// withoutIDs is body with every per-request id it names (job_id,
// list_id, object_id) replaced by a placeholder.
func withoutIDs(t *testing.T, body []byte) string {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(body, &m), "%s", body)
	out := string(body)
	for _, k := range []string{"job_id", "list_id", "object_id"} {
		if id, ok := m[k].(string); ok && id != "" {
			out = strings.ReplaceAll(out, `"`+id+`"`, `"<id>"`)
		}
	}
	return out
}

// An item capture's list tells a restricted principal nothing. A
// principal without write scope posting into the hidden list's key is
// answered exactly as posting into a list never seen (the scope
// refusal), and nothing is enqueued, created or linked. A restricted
// writer posting into the key of the hidden list, of the shared list it
// sees, and of a list never seen gets one answer, byte for byte apart
// from its ids: a list of its own each time, never an owner's list, which
// gain no item, edge or page.
func TestCaptureItemListRevealsNothing(t *testing.T) {
	captureItemListRevealsNothing(t, storageutil.NewTestDriver)
}

func captureItemListRevealsNothing(t *testing.T, newDriver driverFunc) {
	f := Start(t, newDriver(t))
	seedLists(t, f)
	driver := f.Server.Driver
	ctx := context.Background()
	jobsBefore, _, err := driver.Jobs().List(ctx, storage.JobFilter{Limit: 100})
	require.NoError(t, err)
	listsBefore, _, err := driver.Objects().List(ctx, storage.ObjectFilter{Type: taxonomy.TypeList, Limit: 100})
	require.NoError(t, err)

	hiddenURL, sharedURL, freshURL := "https://leak.example/"+listHidden, "https://leak.example/"+listShared, "https://leak.example/never-listed"
	for _, p := range f.Restricted() {
		answers := map[string]Result{}
		for _, listURL := range []string{hiddenURL, freshURL} {
			r, err := f.HTTP(ctx, p, http.MethodPost, "/capture/item", itemCaptureBody(listURL, "https://leak.example/item/posted"))
			require.NoError(t, err)
			answers[listURL] = r
		}
		hidden, fresh := answers[hiddenURL], answers[freshURL]
		assert.Equal(t, fresh.Status, hidden.Status, "%s: hidden and fresh list keys answer differently", p.Name)
		assert.Equal(t, string(fresh.Body), string(hidden.Body), "%s", p.Name)
		assert.GreaterOrEqual(t, hidden.Status, http.StatusBadRequest, "%s: item capture accepted", p.Name)
		assert.NotContains(t, string(hidden.Body), listHidden, p.Name)
	}
	jobsAfter, _, err := driver.Jobs().List(ctx, storage.JobFilter{Limit: 100})
	require.NoError(t, err)
	assert.Len(t, jobsAfter, len(jobsBefore), "a restricted item capture enqueued a job")
	listsAfter, _, err := driver.Objects().List(ctx, storage.ObjectFilter{Type: taxonomy.TypeList, Limit: 100})
	require.NoError(t, err)
	assert.Len(t, listsAfter, len(listsBefore), "a restricted item capture created a list")

	writer := seedListWriter(t, f)
	route := HTTPKey(http.MethodPost, "/capture/item")
	answers := map[string]Result{}
	listIDs := map[string]string{}
	for i, listURL := range []string{hiddenURL, sharedURL, freshURL} {
		r, err := f.HTTP(ctx, writer, http.MethodPost, "/capture/item", itemCaptureBody(listURL, fmt.Sprintf("https://leak.example/item/w%d", i)))
		require.NoError(t, err)
		r.route = route
		AssertNoLeak(t, f, writer, route, r)
		answers[listURL] = r
		var got map[string]any
		require.NoError(t, json.Unmarshal(r.Body, &got), "%s", r.Body)
		listIDs[listURL], _ = got["list_id"].(string)
	}
	fresh := answers[freshURL]
	assert.Equal(t, http.StatusAccepted, fresh.Status, "%s", fresh.Body)
	for _, listURL := range []string{hiddenURL, sharedURL} {
		r := answers[listURL]
		assert.Equal(t, fresh.Status, r.Status, "%s: answers unlike a list never seen", listURL)
		assert.Equal(t, withoutIDs(t, fresh.Body), withoutIDs(t, r.Body), "%s", listURL)
		assert.NotContains(t, string(r.Body), listHidden, listURL)
		assert.NotContains(t, string(r.Body), listShared, listURL)
	}
	for listURL, id := range listIDs {
		assert.NotEmpty(t, id, "%s: no list of its own", listURL)
	}
	assert.Len(t, uniq(listIDs), len(listIDs), "the writer's lists of different URLs share an id")
	for list, rows := range listMembers {
		out, err := driver.Edges().ListFrom(ctx, storage.EdgeEndpointObject, list)
		require.NoError(t, err)
		assert.Len(t, out, len(rows), "%s: a restricted writer linked into an owner's list", list)
		o, err := driver.Objects().Get(ctx, list)
		require.NoError(t, err)
		m, _ := o.Metadata["list"].(map[string]any)
		assert.Nil(t, m["pages"], "%s: a restricted writer added pages to an owner's list", list)
	}
}

func uniq(m map[string]string) map[string]bool {
	out := map[string]bool{}
	for _, v := range m {
		out[v] = true
	}
	return out
}

// listWriterOwn is an object of the list writer's: a list the shared
// lists' policy opens to it, so it sees both ends of a link into the
// shared list.
const listWriterOwn = "leak-list-writer-own"

// POST /edges never puts an object into a list. A restricted writer that
// sees the owner's shared list and an object of its own sends contains
// from the list to its object, and contained-in from its object to the
// list: both are refused as an invalid link, nothing is stored, and the
// owner's GET /lists/{id}/items, all and by the object's source, answers
// byte for byte as before. A related-to link between the same two
// objects is accepted, so the refusal is the link type's, not the
// objects'.
func TestEdgesCannotWriteListMembership(t *testing.T) {
	edgesCannotWriteListMembership(t, storageutil.NewTestDriver)
}

func edgesCannotWriteListMembership(t *testing.T, newDriver driverFunc) {
	f := Start(t, newDriver(t))
	seedLists(t, f)
	writer := seedListWriter(t, f)
	driver := f.Server.Driver
	ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
	defer cancel()
	at := time.Date(2026, 10, 15, 14, 0, 0, 0, time.UTC)
	ownSource := "https://leak.example/" + listWriterOwn
	f.create(t, &storage.KnowledgeObject{
		ID: listWriterOwn, Type: taxonomy.TypeList, Status: storage.ObjectStatusActive, RawContent: "list " + listWriterOwn,
		ContentHash: "sha256:" + listWriterOwn, Source: ownSource, SourceKey: ownSource,
		Tags: []storage.Tag{{Label: listSharedTag}}, CreatedAt: at, UpdatedAt: at,
	})

	owner := f.Principal(NameOwner)
	items := func() map[string]string {
		out := map[string]string{}
		for _, source := range []string{"", ownSource} {
			path := "/lists/" + listShared + "/items"
			if source != "" {
				path += "?source=" + url.QueryEscape(source)
			}
			r, err := f.HTTP(ctx, owner, http.MethodGet, path, nil)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, r.Status, "%q: %s", source, r.Body)
			out[source] = string(r.Body)
		}
		return out
	}
	before := items()
	edgesBefore, err := driver.Edges().ListFrom(ctx, storage.EdgeEndpointObject, listWriterOwn)
	require.NoError(t, err)

	for _, link := range []map[string]string{
		{"source": listShared, "target": listWriterOwn, "type": string(graph.LinkContains)},
		{"source": listWriterOwn, "target": listShared, "type": string(graph.LinkContainedIn)},
	} {
		r, err := f.HTTP(ctx, writer, http.MethodPost, "/edges", link)
		require.NoError(t, err)
		assert.Equal(t, http.StatusBadRequest, r.Status, "%s: %s", link["type"], r.Body)
		assert.Contains(t, string(r.Body), "INVALID_REQUEST", link["type"])
	}
	out, err := driver.Edges().ListFrom(ctx, storage.EdgeEndpointObject, listShared)
	require.NoError(t, err)
	assert.Len(t, out, len(listMembers[listShared]), "a restricted writer linked into the owner's list")
	edgesAfter, err := driver.Edges().ListFrom(ctx, storage.EdgeEndpointObject, listWriterOwn)
	require.NoError(t, err)
	assert.Len(t, edgesAfter, len(edgesBefore), "a refused link stored edges")
	assert.Equal(t, before, items(), "the owner's list items changed")

	r, err := f.HTTP(ctx, writer, http.MethodPost, "/edges",
		map[string]string{"source": listShared, "target": listWriterOwn, "type": string(graph.LinkRelatedTo)})
	require.NoError(t, err)
	assert.Equal(t, http.StatusCreated, r.Status, "the writer cannot link the two objects at all: %s", r.Body)
}

// attach_to never puts an object into a list. The restricted writer that
// sees the owner's shared list sends POST /capture/selection and POST
// /capture/page attached to it: both are refused as an invalid request,
// nothing is enqueued or stored, the list gains no edge, and the owner's
// GET /lists/{id}/items, all and by the capture's URL, answers byte for
// byte as before.
func TestCaptureAttachToListRefused(t *testing.T) {
	captureAttachToListRefused(t, storageutil.NewTestDriver)
}

func captureAttachToListRefused(t *testing.T, newDriver driverFunc) {
	f := Start(t, newDriver(t))
	seedLists(t, f)
	writer := seedListWriter(t, f)
	driver := f.Server.Driver
	ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
	defer cancel()
	const captured = "https://leak.example/attached-page"

	owner := f.Principal(NameOwner)
	items := func() map[string]string {
		out := map[string]string{}
		for _, source := range []string{"", captured} {
			path := "/lists/" + listShared + "/items"
			if source != "" {
				path += "?source=" + url.QueryEscape(source)
			}
			r, err := f.HTTP(ctx, owner, http.MethodGet, path, nil)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, r.Status, "%q: %s", source, r.Body)
			out[source] = string(r.Body)
		}
		return out
	}
	count := func() (jobs, objects int) {
		j, _, err := driver.Jobs().List(ctx, storage.JobFilter{Limit: 1000})
		require.NoError(t, err)
		o, _, err := driver.Objects().List(ctx, storage.ObjectFilter{Limit: 1000})
		require.NoError(t, err)
		return len(j), len(o)
	}
	before := items()
	jobsBefore, objectsBefore := count()

	for path, body := range map[string]map[string]any{
		"/capture/selection": {"url": captured, "selection": "a passage the writer selected", "pipeline": "text.short", "attach_to": listShared},
		"/capture/page":      {"url": captured, "content": "a page the writer captured", "pipeline": "text.short", "attach_to": listShared},
	} {
		r, err := f.HTTP(ctx, writer, http.MethodPost, path, body)
		require.NoError(t, err)
		assert.Equal(t, http.StatusBadRequest, r.Status, "%s: %s", path, r.Body)
		assert.Contains(t, string(r.Body), "INVALID_REQUEST", path)
	}
	jobsAfter, objectsAfter := count()
	assert.Equal(t, jobsBefore, jobsAfter, "a refused capture enqueued a job")
	assert.Equal(t, objectsBefore, objectsAfter, "a refused capture stored an object")
	out, err := driver.Edges().ListFrom(ctx, storage.EdgeEndpointObject, listShared)
	require.NoError(t, err)
	assert.Len(t, out, len(listMembers[listShared]), "a restricted writer linked into the owner's list")
	assert.Equal(t, before, items(), "the owner's list items changed")
}

// squatListURL is the list URL whose owner's list key the list writer
// tries to take.
const squatListURL = "https://leak.example/squatted-list"

// A list's source key is reserved: no capture but an item capture writes
// one. The restricted list writer tries to take the owner's list key of
// squatListURL (plain, with a query, with a principal) through a page and
// a selection source_key, an item source, and a selection or element url
// that would create a stub page object under it: every one is refused
// 400 INVALID_REQUEST and nothing is enqueued or stored. Then a non-list
// object is seeded under the key directly, as one that got past the
// captures: the owner's item captures into that list, a new item and one
// already stored, link nothing to it, leave its metadata as it was and
// never answer it as the list; GET /lists/{id}/items on it is the 404 an
// unknown id gets, and the stored item lists no list.
func TestListKeyCannotBeSquatted(t *testing.T) {
	listKeyCannotBeSquatted(t, storageutil.NewTestDriver)
}

func listKeyCannotBeSquatted(t *testing.T, newDriver driverFunc) {
	f := Start(t, newDriver(t))
	seedLists(t, f)
	writer := seedListWriter(t, f)
	driver := f.Server.Driver
	ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
	defer cancel()
	count := func() (jobs, objects int) {
		j, _, err := driver.Jobs().List(ctx, storage.JobFilter{Limit: 1000})
		require.NoError(t, err)
		o, _, err := driver.Objects().List(ctx, storage.ObjectFilter{Limit: 1000})
		require.NoError(t, err)
		return len(j), len(o)
	}
	jobsBefore, objectsBefore := count()
	ownerKey := service.ListSourceKey(squatListURL, "", "")
	for _, key := range []string{ownerKey, service.ListSourceKey(squatListURL, "q", ""), service.ListSourceKey(squatListURL, "", "prn_someone")} {
		for _, c := range []struct {
			path string
			body map[string]any
		}{
			{"/capture/page", map[string]any{"url": squatListURL, "content": "a squatting page", "pipeline": "text.short", "source_key": key}},
			{"/capture/selection", map[string]any{"url": squatListURL, "selection": "a squatting passage", "pipeline": "text.short", "source_key": key}},
			{"/capture/selection", map[string]any{"url": key, "selection": "a squatting passage", "pipeline": "text.short"}},
			{"/capture/element", map[string]any{"url": key, "elements": []map[string]any{{"selector": "p", "content": "a squatting element"}}, "pipeline": "text.short"}},
			{"/capture/item", itemCaptureBody("https://leak.example/writer-list", key)},
		} {
			r, err := f.HTTP(ctx, writer, http.MethodPost, c.path, c.body)
			require.NoError(t, err)
			assert.Equal(t, http.StatusBadRequest, r.Status, "%s %q: %s", c.path, key, r.Body)
			assert.Contains(t, string(r.Body), "INVALID_REQUEST", "%s %q", c.path, key)
		}
		held, _, err := driver.Objects().List(ctx, storage.ObjectFilter{SourceKey: key, Limit: 10})
		require.NoError(t, err)
		assert.Empty(t, held, "%q: an object was stored under a list key", key)
	}
	jobsAfter, objectsAfter := count()
	assert.Equal(t, jobsBefore, jobsAfter, "a refused capture enqueued a job")
	assert.Equal(t, objectsBefore, objectsAfter, "a refused capture stored an object")

	// Belt and braces: a non-list object under the owner's list key.
	const squat, existingSource = "leak-squat", "https://leak.example/item/already-stored"
	at := time.Date(2026, 10, 15, 15, 0, 0, 0, time.UTC)
	f.create(t, &storage.KnowledgeObject{
		ID: squat, Type: "text", Status: storage.ObjectStatusActive, RawContent: "squat", ContentHash: "sha256:" + squat,
		Source: squatListURL, SourceKey: ownerKey, Metadata: map[string]any{"squat": "yes"}, CreatedAt: at, UpdatedAt: at,
	})
	f.create(t, &storage.KnowledgeObject{
		ID: "leak-already-stored", Type: "text", Status: storage.ObjectStatusActive, RawContent: "stored", ContentHash: "sha256:leak-already-stored",
		Source: existingSource, SourceKey: existingSource, CreatedAt: at, UpdatedAt: at,
	})
	squatBefore, err := driver.Objects().Get(ctx, squat)
	require.NoError(t, err)
	owner := f.Principal(NameOwner)
	for source, status := range map[string]int{"https://leak.example/item/new": http.StatusAccepted, existingSource: http.StatusOK} {
		r, err := f.HTTP(ctx, owner, http.MethodPost, "/capture/item", itemCaptureBody(squatListURL, source))
		require.NoError(t, err)
		require.Equal(t, status, r.Status, "%s: %s", source, r.Body)
		var got map[string]any
		require.NoError(t, json.Unmarshal(r.Body, &got), "%s", r.Body)
		assert.NotEqual(t, squat, got["list_id"], "%s: the squatting object answered as the owner's list", source)
		assert.NotContains(t, string(r.Body), squat, source)
	}
	for _, id := range []string{squat, "leak-already-stored"} {
		from, err := driver.Edges().ListFrom(ctx, storage.EdgeEndpointObject, id)
		require.NoError(t, err)
		to, err := driver.Edges().ListTo(ctx, storage.EdgeEndpointObject, id)
		require.NoError(t, err)
		assert.Empty(t, append(from, to...), "%s: linked to the squatting object", id)
	}
	squatAfter, err := driver.Objects().Get(ctx, squat)
	require.NoError(t, err)
	assert.Equal(t, squatBefore.Metadata, squatAfter.Metadata, "list metadata written on the squatting object")
	assert.True(t, squatBefore.UpdatedAt.Equal(squatAfter.UpdatedAt), "the squatting object was updated")

	unknown, err := f.HTTP(ctx, owner, http.MethodGet, "/lists/"+none+"/items", nil)
	require.NoError(t, err)
	items, err := f.HTTP(ctx, owner, http.MethodGet, "/lists/"+squat+"/items", nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, items.Status, "%s", items.Body)
	assert.Equal(t, strings.ReplaceAll(string(unknown.Body), `"`+none+`"`, `"<id>"`), strings.ReplaceAll(string(items.Body), `"`+squat+`"`, `"<id>"`))
}
