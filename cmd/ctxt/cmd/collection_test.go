package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func startMockCollectionServer(t *testing.T) *httptest.Server {
	t.Helper()
	col := &storage.Collection{
		ID:       "col_001",
		Kind:     storage.CollectionKindSelection,
		Name:     "Picks",
		Medium:   storage.MediumPodcast,
		Settings: storage.CollectionSettings{Pipeline: "text.short", Language: "en"},
	}
	items := []*storage.CollectionItem{
		{CollectionID: "col_001", ObjectID: "obj_1", ItemKey: "ep:1", Home: true, Position: 1},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/collections":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(col)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/collections":
			_ = json.NewEncoder(w).Encode(map[string]any{"collections": []*storage.Collection{col}, "total": 1})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/collections/col_001":
			_ = json.NewEncoder(w).Encode(dpkmsclient.CollectionDetail{Collection: col, Items: items})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/collections/col_001/items":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(dpkmsclient.CollectionItemAddResult{Item: items[0], Added: true})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/collections/col_001/items/ep:1":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/collections/col_001":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestCollectionSubcommands(t *testing.T) {
	srv := startMockCollectionServer(t)

	out, err := executeCommand("collection", "create", "Picks", "--medium", "podcast", "--language", "en", "--server", srv.URL)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !strings.Contains(out, "col_001") {
		t.Errorf("create out = %q", out)
	}

	out, err = executeCommand("collection", "list", "--kind", "selection", "--server", srv.URL)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if !strings.Contains(out, "col_001") || !strings.Contains(out, "Picks") {
		t.Errorf("list out = %q", out)
	}

	out, err = executeCommand("collection", "show", "col_001", "--server", srv.URL)
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	if !strings.Contains(out, "ep:1") || !strings.Contains(out, "obj_1") {
		t.Errorf("show out = %q", out)
	}

	out, err = executeCommand("collection", "add", "col_001", "obj_1", "--key", "ep:1", "--home", "--server", srv.URL)
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if !strings.Contains(out, "Added obj_1") {
		t.Errorf("add out = %q", out)
	}

	out, err = executeCommand("collection", "remove", "col_001", "ep:1", "--server", srv.URL)
	if err != nil {
		t.Fatalf("remove: %v", err)
	}
	if !strings.Contains(out, "Removed ep:1") {
		t.Errorf("remove out = %q", out)
	}

	out, err = executeCommand("collection", "delete", "col_001", "--server", srv.URL)
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if !strings.Contains(out, "deleted") {
		t.Errorf("delete out = %q", out)
	}
}
