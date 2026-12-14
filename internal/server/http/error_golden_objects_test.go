package http

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// gPatch seeds object o-g and patches it with body (and If-Match, when
// set) through the router.
func gPatch(body any, ifMatch string, prep func(*testing.T, *gEnv)) func(*testing.T, *gEnv) *httptest.ResponseRecorder {
	return func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
		seedGoldenObject(t, e, "o-g")
		if prep != nil {
			prep(t, e)
		}
		var hdr []string
		if ifMatch != "" {
			hdr = []string{"If-Match", ifMatch}
		}
		return e.do(http.MethodPatch, "/api/v1/objects/o-g", body, hdr...)
	}
}

func goldenObjectRows() []gRow {
	get := http.MethodGet
	title := map[string]any{"title": "golden title"}
	return []gRow{
		// GET /objects/{id}
		{"O1", 404, CodeNotFound, gReq(get, "/api/v1/objects/no-such-object", nil)},
		{"O2", 500, "INTERNAL_ERROR", gFail(errGoldenInternal, []string{"Objects.Get"}, get, "/api/v1/objects/o-g", nil)},

		// PATCH /objects/{id}
		{"PA1", 400, "INVALID_REQUEST", gPatch(title, "abc", nil)},
		{"PA2", 400, "INVALID_REQUEST", gPatch(map[string]any{"hints": "x"}, "", nil)},
		{"PA3", 400, "INVALID_REQUEST", gPatch(`{"title":"a"} {}`, "", nil)},
		{"PA4", 412, "PRECONDITION_FAILED", gPatch(title, `"99"`, nil)},
		{"PA5", 403, CodeOwnerOnlyField, func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			seedGoldenObject(t, e, "o-g")
			return gAs(principalViewer(t, "prn_alice"), gRouted(UpdateObject(e.svc), "/api/v1/objects/{id}"),
				http.MethodPatch, "/api/v1/objects/o-g", map[string]any{"stance": "agree"})
		}},
		{"PA6", 400, "INVALID_MENTION", gPatch(map[string]any{"mentions": []string{"@"}}, "", nil)},
		{"PA7", 400, "INVALID_REQUEST", gPatch(map[string]any{}, "", nil)},
		{"PA8", 404, CodeNotFound, gReq(http.MethodPatch, "/api/v1/objects/no-such-object", title)},
		{"PA9", 409, "hold_in_force", gPatch(title, "", func(t *testing.T, e *gEnv) {
			if err := e.svc.Store(ownerCtx()).Holds().Place(ownerCtx(), &storage.ObjectHold{
				ObjectID: "o-g", HoldID: "h1", Source: "bos", Reason: "litigation", PlacedBy: "bos", PlacedAt: time.Now(),
			}); err != nil {
				t.Fatal(err)
			}
		})},
		// A concurrent write without If-Match is stubbed: the store
		// reports the object changed under the patch.
		{"PA10", 500, "INTERNAL_ERROR", gPatch(title, "", func(t *testing.T, e *gEnv) {
			e.drv.fail(storage.ErrObjectChanged, "Objects.Update", "Objects.UpdateUnchanged")
		})},
		{"PA11", 500, "INTERNAL_ERROR", gPatch(title, "", func(t *testing.T, e *gEnv) {
			e.drv.fail(errGoldenInternal, "Objects.Update", "Objects.UpdateUnchanged")
		})},

		// GET /objects
		{"LO1", 400, "INVALID_PARAM", gReq(get, "/api/v1/objects?tagged=%zz", nil)},
		{"LO2", 400, "INVALID_PARAM", gReq(get, "/api/v1/objects?nope=1", nil)},
		{"LO3", 400, "INVALID_PARAM", gReq(get, "/api/v1/objects?status=nope", nil)},
		{"LO4", 400, "INVALID_PARAM", gReq(get, "/api/v1/objects?limit=abc", nil)},
		{"LO5", 400, "INVALID_PARAM", gReq(get, "/api/v1/objects?changed_after=0&tagged=ux,api", nil)},
		{"LO6", 400, CodeOwnerOnlySort, func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gAs(principalViewer(t, "prn_alice"), ListObjects(e.svc), get, "/api/v1/objects?sort=stance", nil)
		}},
		{"LO7", 500, "INTERNAL_ERROR", gFail(errGoldenInternal, []string{"Objects.List", "Objects.ListBySQL"}, get, "/api/v1/objects", nil)},

		// GET /objects/facets
		{"F1", 400, "INVALID_PARAM", gReq(get, "/api/v1/objects/facets?tagged=%zz", nil)},
		{"F2", 400, "INVALID_PARAM", gReq(get, "/api/v1/objects/facets?limit=1", nil)},
		{"F3", 400, "INVALID_PARAM", gReq(get, "/api/v1/objects/facets?status=nope", nil)},
		{"F4", 500, "INTERNAL_ERROR", gFail(errGoldenInternal, []string{"Objects.List"}, get, "/api/v1/objects/facets", nil)},
		{"F5", 500, "INTERNAL_ERROR", gFail(errGoldenInternal, []string{"Objects.StanceCounts", "Objects.StanceCountsBySQL"}, get, "/api/v1/objects/facets", nil)},

		// GET /tags
		{"TG1", 400, "INVALID_PARAM", gReq(get, "/api/v1/tags?nope=1", nil)},
		{"TG2", 400, "INVALID_PARAM", gReq(get, "/api/v1/tags?limit=0", nil)},
		{"TG3", 500, "INTERNAL_ERROR", gFail(errGoldenInternal, []string{"Objects.TagCounts"}, get, "/api/v1/tags", nil)},
	}
}
