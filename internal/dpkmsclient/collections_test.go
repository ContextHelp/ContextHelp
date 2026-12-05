package dpkmsclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func newCollectionsTestServer(t *testing.T, seen *[]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = append(*seen, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case http.MethodPost + " /api/v1/collections":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(&storage.Collection{ID: "col_1", Kind: storage.CollectionKindSelection, Name: "Picks", Medium: storage.MediumPodcast})
		case http.MethodGet + " /api/v1/collections":
			_ = json.NewEncoder(w).Encode(map[string]any{"collections": []*storage.Collection{{ID: "col_1", Name: "Picks"}}, "total": 1})
		case http.MethodGet + " /api/v1/collections/col_1":
			_ = json.NewEncoder(w).Encode(CollectionDetail{
				Collection: &storage.Collection{ID: "col_1", Name: "Picks"},
				Items:      []*storage.CollectionItem{{CollectionID: "col_1", ObjectID: "obj_1", ItemKey: "ep:1", Position: 1}},
			})
		case http.MethodPatch + " /api/v1/collections/col_1/settings":
			_ = json.NewEncoder(w).Encode(&storage.Collection{ID: "col_1", Settings: storage.CollectionSettings{Language: "fr"}})
		case http.MethodPost + " /api/v1/collections/col_1/items":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(CollectionItemAddResult{
				Item:  &storage.CollectionItem{CollectionID: "col_1", ObjectID: "obj_1", ItemKey: "ep:1", Position: 1},
				Added: true,
			})
		case http.MethodGet + " /api/v1/collections/col_1/items":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []*storage.CollectionItem{{CollectionID: "col_1", ObjectID: "obj_1", ItemKey: "ep:1"}}})
		case http.MethodDelete + " /api/v1/collections/col_1/items/ep:1":
			w.WriteHeader(http.StatusNoContent)
		case http.MethodDelete + " /api/v1/collections/col_1":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func assertCollectionCRUD(t *testing.T, c *Client) {
	t.Helper()
	ctx := context.Background()
	col, err := c.CreateCollection(ctx, CollectionCreate{Name: "Picks", Medium: storage.MediumPodcast})
	if err != nil || col.ID != "col_1" {
		t.Fatalf("CreateCollection: %v %v", col, err)
	}
	list, err := c.ListCollections(ctx, CollectionQuery{Profile: "work", Kind: storage.CollectionKindSelection})
	if err != nil || len(list) != 1 {
		t.Fatalf("ListCollections: %v %v", list, err)
	}
	detail, err := c.GetCollection(ctx, "col_1")
	if err != nil || len(detail.Items) != 1 {
		t.Fatalf("GetCollection: %v %v", detail, err)
	}
	upd, err := c.UpdateCollectionSettings(ctx, "col_1", map[string]any{"language": "fr"})
	if err != nil || upd.Settings.Language != "fr" {
		t.Fatalf("UpdateCollectionSettings: %v %v", upd, err)
	}
}

func assertCollectionItems(t *testing.T, c *Client) {
	t.Helper()
	ctx := context.Background()
	res, err := c.AddCollectionItem(ctx, "col_1", CollectionItemAdd{ObjectID: "obj_1", ItemKey: "ep:1"})
	if err != nil || !res.Added {
		t.Fatalf("AddCollectionItem: %v %v", res, err)
	}
	items, err := c.ListCollectionItems(ctx, "col_1", 10, 0)
	if err != nil || len(items) != 1 {
		t.Fatalf("ListCollectionItems: %v %v", items, err)
	}
	if err := c.RemoveCollectionItem(ctx, "col_1", "ep:1"); err != nil {
		t.Fatalf("RemoveCollectionItem: %v", err)
	}
}

func TestClientCollectionsRoundTrip(t *testing.T) {
	var seen []string
	srv := newCollectionsTestServer(t, &seen)

	c, err := New(Endpoint{URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}

	assertCollectionCRUD(t, c)
	assertCollectionItems(t, c)
	if err := c.DeleteCollection(context.Background(), "col_1"); err != nil {
		t.Fatalf("DeleteCollection: %v", err)
	}
	if len(seen) != 8 {
		t.Errorf("seen %d requests: %v", len(seen), seen)
	}
}
