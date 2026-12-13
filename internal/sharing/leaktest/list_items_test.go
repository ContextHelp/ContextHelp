package leaktest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/graph"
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

// An item capture's list tells a restricted principal nothing: posting an
// item into the hidden list's key answers exactly as posting into a list
// never seen, and neither enqueues a job, creates a list or links anything
// to the hidden list. (The fixture's viewers hold no write scope, so both
// answer the scope refusal; a writer whose list key is held by a hidden
// object gets no link and no list_id, pinned in the service.)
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

	body := func(listURL string) map[string]any {
		return map[string]any{
			"content": "an item", "source": "https://leak.example/item/posted",
			"fields": map[string]any{"title": "An item", "link": "https://leak.example/item/posted"},
			"list":   map[string]any{"url": listURL, "pages": []string{listURL}},
		}
	}
	for _, p := range f.Restricted() {
		answers := map[string]Result{}
		for _, listURL := range []string{"https://leak.example/" + listHidden, "https://leak.example/never-listed"} {
			r, err := f.HTTP(ctx, p, http.MethodPost, "/capture/item", body(listURL))
			require.NoError(t, err)
			answers[listURL] = r
		}
		hidden, fresh := answers["https://leak.example/"+listHidden], answers["https://leak.example/never-listed"]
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
	out, err := driver.Edges().ListFrom(ctx, storage.EdgeEndpointObject, listHidden)
	require.NoError(t, err)
	assert.Len(t, out, len(listMembers[listHidden]), "a restricted item capture linked into the hidden list")
}
