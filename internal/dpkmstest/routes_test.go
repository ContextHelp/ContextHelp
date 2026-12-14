package dpkmstest_test

import (
	"net/http"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// The instance records the matched route pattern and the status of each
// request that arrives while a command runs, against that command; a
// request outside a command is not recorded.
func TestRouteRecorderAttributesRequestsToTheRunningCommand(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	srv := dpkmstest.Start(t, driver)
	seed(t, driver, "obj_recorded")

	if code, _ := get(t, srv, "/api/v1/objects/obj_recorded", ""); code != http.StatusOK {
		t.Fatalf("GET outside a command: %d", code)
	}
	done := dpkmstest.RunningCommand("recorder test show")
	code, _ := get(t, srv, "/api/v1/objects/obj_recorded", "")
	missing, _ := get(t, srv, "/api/v1/objects/obj_missing", "")
	done()
	if code != http.StatusOK || missing != http.StatusNotFound {
		t.Fatalf("GETs inside the command: %d, %d", code, missing)
	}
	get(t, srv, "/api/v1/objects/obj_recorded", "")

	var mine []dpkmstest.RouteHit
	for _, h := range dpkmstest.RouteHits() {
		if h.Command == "recorder test show" {
			mine = append(mine, h)
		}
	}
	want := []dpkmstest.RouteHit{
		{Command: "recorder test show", Method: http.MethodGet, Pattern: "/api/v1/objects/{id}", Status: http.StatusOK},
		{Command: "recorder test show", Method: http.MethodGet, Pattern: "/api/v1/objects/{id}", Status: http.StatusNotFound},
	}
	if len(mine) != len(want) {
		t.Fatalf("recorded %+v, want %+v", mine, want)
	}
	seen := map[dpkmstest.RouteHit]bool{}
	for _, h := range mine {
		seen[h] = true
	}
	for _, w := range want {
		if !seen[w] {
			t.Errorf("missing %+v in %+v", w, mine)
		}
	}
}
