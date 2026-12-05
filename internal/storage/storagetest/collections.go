package storagetest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// CollectionConformance pins the CollectionStore contract every driver
// implements: collections with their settings, profile/kind filtering,
// feed-collection integrity, items with uniqueness and cascade behavior.
func CollectionConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	if drv.Collections() == nil {
		t.Fatal("Collections() returned nil")
	}
	for _, c := range []struct {
		name string
		fn   func(*testing.T, storage.StorageDriver)
	}{
		{"collection round trip and uniqueness", colConfRoundTrip},
		{"list filters by profile and kind", colConfList},
		{"settings update", colConfSettings},
		{"concurrent settings patches", colConfPatchSettings},
		{"a feed collection needs its feed", colConfFeedCollection},
		{"items", colConfItems},
		{"concurrent adds of one item", colConfAddItemConcurrent},
		{"an object leaves its collections when deleted", colConfObjectDelete},
		{"collection delete cascades items", colConfCollectionDelete},
	} {
		t.Run(c.name, func(t *testing.T) { c.fn(t, drv) })
	}
}

func colConfNew(t *testing.T, drv storage.StorageDriver, id, kind, feedID, profile string) *storage.Collection {
	t.Helper()
	c := &storage.Collection{ID: id, ProfileID: profile, Kind: kind, Name: id, Medium: "podcast", FeedID: feedID}
	if err := drv.Collections().Create(context.Background(), c); err != nil {
		t.Fatalf("Create %s: %v", id, err)
	}
	return c
}

func colConfObject(t *testing.T, drv storage.StorageDriver, id string) {
	t.Helper()
	if err := drv.Objects().Create(context.Background(), searchFixtureObject(id, "note", "x")); err != nil {
		t.Fatalf("create object %s: %v", id, err)
	}
}

func colConfRoundTrip(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	st := drv.Collections()
	c := &storage.Collection{
		ID: "col-rt", ProfileID: "p1", Kind: storage.CollectionKindFeed, Name: "Show", Medium: "podcast",
		FeedID:   "feed-rt",
		Settings: storage.CollectionSettings{Pipeline: "text.long", Language: "en-US"},
	}
	if err := st.Create(ctx, c); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if c.CreatedAt.IsZero() || c.UpdatedAt.IsZero() {
		t.Error("Create did not stamp the timestamps")
	}
	got, err := st.Get(ctx, "col-rt")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.ProfileID != "p1" || got.Kind != "feed" || got.Name != "Show" || got.Medium != "podcast" ||
		got.FeedID != "feed-rt" || got.Settings != c.Settings {
		t.Errorf("Get = %+v, want what Create stored", got)
	}
	byFeed, err := st.GetByFeed(ctx, "feed-rt")
	if err != nil || byFeed.ID != "col-rt" {
		t.Errorf("GetByFeed = %v, %v", byFeed, err)
	}
	if _, err := st.Get(ctx, "nope"); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("Get(missing) = %v, want ErrNotFound", err)
	}
	if _, err := st.GetByFeed(ctx, "nope"); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("GetByFeed(missing) = %v, want ErrNotFound", err)
	}
	colConfRoundTripValidation(t, st)
}

func colConfRoundTripValidation(t *testing.T, st storage.CollectionStore) {
	t.Helper()
	ctx := context.Background()
	dup := &storage.Collection{ID: "col-rt-2", Kind: storage.CollectionKindFeed, FeedID: "feed-rt", Medium: "podcast"}
	if err := st.Create(ctx, dup); !errors.Is(err, storage.ErrAlreadyExists) {
		t.Errorf("second collection for one feed = %v, want ErrAlreadyExists", err)
	}
	if err := st.Create(ctx, &storage.Collection{ID: "col-rt", Kind: storage.CollectionKindSelection}); !errors.Is(err, storage.ErrAlreadyExists) {
		t.Errorf("reused id = %v, want ErrAlreadyExists", err)
	}
	for _, bad := range []*storage.Collection{
		{ID: "col-bad1", Kind: "folder"},
		{ID: "col-bad2", Kind: storage.CollectionKindFeed},
		{ID: "col-bad3", Kind: storage.CollectionKindSelection, FeedID: "f"},
		{ID: "col-bad4", Kind: storage.CollectionKindSelection, Medium: "radio"},
	} {
		if err := st.Create(ctx, bad); !errors.Is(err, storage.ErrInvalidCollection) {
			t.Errorf("Create(%+v) = %v, want ErrInvalidCollection", bad, err)
		}
	}
	sel := &storage.Collection{ID: "col-sel-a", Kind: storage.CollectionKindSelection}
	if err := st.Create(ctx, sel); err != nil {
		t.Fatalf("Create selection: %v", err)
	}
	if sel.Medium != storage.DefaultCollectionMedium {
		t.Errorf("empty medium stored as %q, want %q", sel.Medium, storage.DefaultCollectionMedium)
	}
}

func colConfList(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	st := drv.Collections()
	colConfNew(t, drv, "col-l1", storage.CollectionKindFeed, "feed-l1", "pl")
	colConfNew(t, drv, "col-l2", storage.CollectionKindSelection, "", "pl")
	colConfNew(t, drv, "col-l3", storage.CollectionKindFeed, "feed-l3", "other")
	ids := func(f storage.CollectionFilter) []string {
		got, err := st.List(ctx, f)
		if err != nil {
			t.Fatalf("List(%+v): %v", f, err)
		}
		out := make([]string, 0, len(got))
		for _, c := range got {
			out = append(out, c.ID)
		}
		slices.Sort(out)
		return out
	}
	if got := ids(storage.CollectionFilter{ProfileID: "pl"}); !slices.Equal(got, []string{"col-l1", "col-l2"}) {
		t.Errorf("profile filter = %v", got)
	}
	if got := ids(storage.CollectionFilter{ProfileID: "pl", Kind: storage.CollectionKindFeed}); !slices.Equal(got, []string{"col-l1"}) {
		t.Errorf("profile+kind filter = %v", got)
	}
	if got := ids(storage.CollectionFilter{ProfileID: "pl", Limit: 1}); len(got) != 1 {
		t.Errorf("limit 1 returned %v", got)
	}
}

func colConfSettings(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	st := drv.Collections()
	c := colConfNew(t, drv, "col-s1", storage.CollectionKindFeed, "feed-s1", "")
	want := storage.CollectionSettings{Pipeline: "p.x", Language: "fr"}
	if err := st.UpdateSettings(ctx, c.ID, want); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	got, _ := st.Get(ctx, c.ID)
	if got.Settings != want {
		t.Errorf("settings = %+v, want %+v", got.Settings, want)
	}
	if err := st.UpdateSettings(ctx, c.ID, storage.CollectionSettings{}); err != nil {
		t.Fatalf("clear: %v", err)
	}
	got, _ = st.Get(ctx, c.ID)
	if got.Settings != (storage.CollectionSettings{}) {
		t.Errorf("cleared settings = %+v", got.Settings)
	}
	if err := st.UpdateSettings(ctx, "nope", want); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("UpdateSettings(missing) = %v, want ErrNotFound", err)
	}
}

func colConfRunTogether(n int, fn func(i int)) {
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		ready.Add(1)
		done.Add(1)
		go func(idx int) {
			defer done.Done()
			ready.Done()
			<-start
			fn(idx)
		}(i)
	}
	ready.Wait()
	close(start)
	done.Wait()
}

func colConfPatchSettings(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	st := drv.Collections()
	c := colConfNew(t, drv, "col-ps", storage.CollectionKindFeed, "feed-ps", "")
	str := func(s string) *string { return &s }
	patches := []storage.CollectionSettingsPatch{
		{Pipeline: str("p.x")},
		{Language: str("fr-CA")},
	}
	want := storage.CollectionSettings{Pipeline: "p.x", Language: "fr-CA"}
	for round := 0; round < 15; round++ {
		if err := st.UpdateSettings(ctx, c.ID, storage.CollectionSettings{}); err != nil {
			t.Fatal(err)
		}
		colConfRunTogether(len(patches), func(i int) {
			if _, err := st.PatchSettings(ctx, c.ID, patches[i]); err != nil {
				t.Errorf("PatchSettings: %v", err)
			}
		})
		got, _ := st.Get(ctx, c.ID)
		if got.Settings != want {
			t.Fatalf("round %d: settings = %+v, want both patches to land: %+v", round, got.Settings, want)
		}
	}
	merged, err := st.PatchSettings(ctx, c.ID, storage.CollectionSettingsPatch{Pipeline: str("")})
	if err != nil || merged.Pipeline != "" || merged.Language != "fr-CA" {
		t.Errorf("clearing one key = %+v, %v; the other stays", merged, err)
	}
	if _, err := st.PatchSettings(ctx, "nope", patches[0]); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("PatchSettings(missing) = %v, want ErrNotFound", err)
	}
}

func colConfFeedCollection(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	st := drv.Collections()
	if err := st.CreateFeedCollection(ctx, &storage.Collection{ID: "col-fc0", Kind: storage.CollectionKindFeed, FeedID: "feed-fc-missing"}); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("CreateFeedCollection(no such feed) = %v, want ErrNotFound", err)
	}
	if _, err := st.GetByFeed(ctx, "feed-fc-missing"); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("a collection was left for the missing feed: %v", err)
	}
	if err := drv.Feeds().Create(ctx, &storage.Feed{ID: "feed-fc", URL: "https://fc.example/rss", Format: "rss", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateFeedCollection(ctx, &storage.Collection{ID: "col-fc1", Kind: storage.CollectionKindFeed, FeedID: "feed-fc", Medium: "podcast"}); err != nil {
		t.Fatalf("CreateFeedCollection: %v", err)
	}
	if err := st.CreateFeedCollection(ctx, &storage.Collection{ID: "col-fc2", Kind: storage.CollectionKindFeed, FeedID: "feed-fc"}); !errors.Is(err, storage.ErrAlreadyExists) {
		t.Errorf("second CreateFeedCollection = %v, want ErrAlreadyExists", err)
	}
	if err := st.CreateFeedCollection(ctx, &storage.Collection{ID: "col-fc3", Kind: storage.CollectionKindSelection}); !errors.Is(err, storage.ErrInvalidCollection) {
		t.Errorf("CreateFeedCollection(selection) = %v, want ErrInvalidCollection", err)
	}
}

const (
	colConfObj1 = "obj-i1"
	colConfObj2 = "obj-i2"
)

func colConfItems(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	st := drv.Collections()
	a := colConfNew(t, drv, "col-i1", storage.CollectionKindFeed, "feed-i1", "")
	b := colConfNew(t, drv, "col-i2", storage.CollectionKindSelection, "", "")
	for _, id := range []string{colConfObj1, colConfObj2} {
		colConfObject(t, drv, id)
	}
	added, err := st.AddItem(ctx, &storage.CollectionItem{CollectionID: a.ID, ObjectID: colConfObj1, ItemKey: "rss:aa", Home: true})
	if err != nil || !added {
		t.Fatalf("AddItem = %v, %v", added, err)
	}
	if added, err = st.AddItem(ctx, &storage.CollectionItem{CollectionID: a.ID, ObjectID: colConfObj1, ItemKey: "rss:aa"}); err != nil || added {
		t.Errorf("repeat AddItem = %v, %v; want false, nil (idempotent)", added, err)
	}
	if _, err = st.AddItem(ctx, &storage.CollectionItem{CollectionID: a.ID, ObjectID: colConfObj2, ItemKey: "rss:aa"}); !errors.Is(err, storage.ErrAlreadyExists) {
		t.Errorf("another object under a taken key = %v, want ErrAlreadyExists", err)
	}
	if _, err = st.AddItem(ctx, &storage.CollectionItem{CollectionID: a.ID, ObjectID: colConfObj2, ItemKey: "rss:bb"}); err != nil {
		t.Fatalf("second item: %v", err)
	}
	// One object, several collections: a row each.
	if added, err = st.AddItem(ctx, &storage.CollectionItem{CollectionID: b.ID, ObjectID: colConfObj1, ItemKey: "rss:aa"}); err != nil || !added {
		t.Errorf("same object in a second collection = %v, %v", added, err)
	}
	if _, err = st.AddItem(ctx, &storage.CollectionItem{CollectionID: a.ID, ObjectID: "no-such-object", ItemKey: "rss:cc"}); err == nil {
		t.Error("AddItem accepted an object that does not exist")
	}
	if _, err = st.AddItem(ctx, &storage.CollectionItem{CollectionID: "no-such-collection", ObjectID: colConfObj1, ItemKey: "rss:dd"}); err == nil {
		t.Error("AddItem accepted a collection that does not exist")
	}
	colConfItemsListAndRemove(t, st, a.ID)
}

func colConfItemsListAndRemove(t *testing.T, st storage.CollectionStore, collectionID string) {
	t.Helper()
	ctx := context.Background()
	items, err := st.ListItems(ctx, collectionID, 0, 0)
	if err != nil || len(items) != 2 {
		t.Fatalf("ListItems = %d, %v; want 2", len(items), err)
	}
	if items[0].ObjectID != colConfObj1 || !items[0].Home || items[1].ObjectID != colConfObj2 || items[1].Home {
		t.Errorf("items = %+v %+v; want %s (home) then %s", items[0], items[1], colConfObj1, colConfObj2)
	}
	if items[0].Position >= items[1].Position || items[0].Position < 1 || items[0].AddedAt.IsZero() {
		t.Errorf("positions %d, %d; added_at %v", items[0].Position, items[1].Position, items[0].AddedAt)
	}
	if page, _ := st.ListItems(ctx, collectionID, 1, 1); len(page) != 1 || page[0].ObjectID != colConfObj2 {
		t.Errorf("page 2 of size 1 = %+v", page)
	}
	if gone, err := st.RemoveItem(ctx, collectionID, "rss:bb"); err != nil || gone != colConfObj2 {
		t.Fatalf("RemoveItem = %q, %v; want the removed object %s", gone, err, colConfObj2)
	}
	if _, err := st.RemoveItem(ctx, collectionID, "rss:bb"); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("RemoveItem(again) = %v, want ErrNotFound", err)
	}
}

func colConfAddItemConcurrent(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	st := drv.Collections()
	c := colConfNew(t, drv, "col-ac", storage.CollectionKindFeed, "feed-ac", "")
	for _, id := range []string{"obj-ac1", "obj-ac2"} {
		colConfObject(t, drv, id)
	}
	for round := 0; round < 25; round++ {
		key := fmt.Sprintf("rss:ac%d", round)
		const callers = 8
		objs := make([]string, callers)
		added := make([]bool, callers)
		errs := make([]error, callers)
		colConfRunTogether(callers, func(i int) {
			objs[i] = "obj-ac1"
			if i%4 == 3 {
				objs[i] = "obj-ac2"
			}
			added[i], errs[i] = st.AddItem(ctx, &storage.CollectionItem{CollectionID: c.ID, ObjectID: objs[i], ItemKey: key})
		})
		var adds int
		var winner string
		for i := 0; i < callers; i++ {
			if added[i] {
				adds++
				winner = objs[i]
			}
		}
		if adds != 1 {
			t.Fatalf("round %d: %d callers added %s, want 1 (errs: %v)", round, adds, key, errs)
		}
		for i := 0; i < callers; i++ {
			if objs[i] == winner {
				if errs[i] != nil {
					t.Errorf("round %d caller %d (winner %s): err = %v", round, i, winner, errs[i])
				}
			} else if !errors.Is(errs[i], storage.ErrAlreadyExists) {
				t.Errorf("round %d caller %d (loser %s): err = %v, want ErrAlreadyExists", round, i, objs[i], errs[i])
			}
		}
		_, _ = st.RemoveItem(ctx, c.ID, key)
	}
}

func colConfObjectDelete(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	st := drv.Collections()
	c := colConfNew(t, drv, "col-od", storage.CollectionKindFeed, "feed-od", "")
	colConfObject(t, drv, "obj-od")
	if _, err := st.AddItem(ctx, &storage.CollectionItem{CollectionID: c.ID, ObjectID: "obj-od", ItemKey: "rss:od"}); err != nil {
		t.Fatal(err)
	}
	if err := drv.Objects().Delete(ctx, "obj-od"); err != nil {
		t.Fatalf("delete object: %v", err)
	}
	if items, _ := st.ListItems(ctx, c.ID, 0, 0); len(items) != 0 {
		t.Errorf("the deleted object is still in the collection: %+v", items)
	}
}

func colConfCollectionDelete(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	st := drv.Collections()
	c := colConfNew(t, drv, "col-cd", storage.CollectionKindSelection, "", "")
	colConfObject(t, drv, "obj-cd")
	if _, err := st.AddItem(ctx, &storage.CollectionItem{CollectionID: c.ID, ObjectID: "obj-cd", ItemKey: "rss:cd"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Delete(ctx, c.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := st.Get(ctx, c.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("Get after delete = %v, want ErrNotFound", err)
	}
	if items, _ := st.ListItems(ctx, c.ID, 0, 0); len(items) != 0 {
		t.Errorf("items remained after collection delete: %+v", items)
	}
	// The object itself stays when its collection is deleted.
	if _, err := drv.Objects().Get(ctx, "obj-cd"); err != nil {
		t.Errorf("deleting collection removed object: %v", err)
	}
	if err := st.Delete(ctx, c.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("Delete(again) = %v, want ErrNotFound", err)
	}
}
