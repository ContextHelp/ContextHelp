package http

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// goldenObjectRelatedRows pins GET /objects/{id}/related, whose two
// store failures answer through the error table: the object read
// (OR1-OR3) and the related ids read (OR4-OR6). Unclassified is 500
// INTERNAL_ERROR, a scoped refusal 403 NOT_SHARED, no viewer 500.
func goldenObjectRelatedRows() []gRow {
	get := http.MethodGet
	related := func(err error, key string, seed bool) func(*testing.T, *gEnv) *httptest.ResponseRecorder {
		return func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			id := "obj-related-golden"
			if seed {
				seedGoldenObject(t, e, id)
			}
			e.drv.fail(err, key)
			return e.do(get, "/api/v1/objects/"+id+"/related", nil)
		}
	}
	return []gRow{
		{"OR1", 500, "INTERNAL_ERROR", related(errGoldenInternal, "Objects.Get", false)},
		{"OR2", 403, CodeNotShared, related(errGoldenRestricted, "Objects.Get", false)},
		{"OR3", 500, "INTERNAL_ERROR", related(errGoldenNoViewer, "Objects.Get", false)},
		{"OR4", 500, "INTERNAL_ERROR", related(errGoldenInternal, "Edges.RelatedObjectIDs", true)},
		{"OR5", 403, CodeNotShared, related(errGoldenRestricted, "Edges.RelatedObjectIDs", true)},
		{"OR6", 500, "INTERNAL_ERROR", related(errGoldenNoViewer, "Edges.RelatedObjectIDs", true)},
	}
}

// Its 500s carry the generic message naming the request id, never the
// store's text.
func TestObjectRelatedAnswersGeneric500(t *testing.T) {
	for _, key := range []string{"Objects.Get", "Edges.RelatedObjectIDs"} {
		t.Run(key, func(t *testing.T) {
			e := newGEnv(t)
			seedGoldenObject(t, e, "obj-related-generic")
			e.drv.fail(errUserContent, key)
			rr := e.do(http.MethodGet, "/api/v1/objects/obj-related-generic/related", nil, "X-Request-ID", "rel-1")
			if strings.Contains(rr.Body.String(), userMarker) {
				t.Fatalf("body echoes the error: %s", rr.Body.String())
			}
			body := errorBody(t, rr)
			if rr.Code != http.StatusInternalServerError || body.Code != "INTERNAL_ERROR" || body.Message != internalErrorMessage("rel-1") {
				t.Errorf("got %d %s %q, want 500 INTERNAL_ERROR %q", rr.Code, body.Code, body.Message, internalErrorMessage("rel-1"))
			}
		})
	}
}
