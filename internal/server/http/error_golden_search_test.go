package http

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// gNoFlush is a ResponseWriter that cannot flush.
type gNoFlush struct{ rr *httptest.ResponseRecorder }

func (w gNoFlush) Header() http.Header         { return w.rr.Header() }
func (w gNoFlush) Write(b []byte) (int, error) { return w.rr.Write(b) }
func (w gNoFlush) WriteHeader(code int)        { w.rr.WriteHeader(code) }

// gFindFaults are the store reads a full-text find makes.
var gFindFaults = []string{"Objects.FTSSearch", "Objects.FTSSearchNodeAware", "Objects.List", "Objects.ListBySQL"}

func goldenSearchRows() []gRow {
	get, post, del := http.MethodGet, http.MethodPost, http.MethodDelete
	return []gRow{
		// GET /search
		{"SE1", 400, "INVALID_REQUEST", gReq(get, "/api/v1/search", nil)},
		{"SE2", 400, "INVALID_REQUEST", gReq(get, "/api/v1/search?q=type==note&history=maybe", nil)},
		{"SE3", 400, "INVALID_REQUEST", gReq(get, "/api/v1/search?q=%28%28%28", nil)},

		// POST /find
		{"FI1", 400, "INVALID_REQUEST", gReq(post, "/api/v1/find", `{"query":"`+strings.Repeat("a", maxFindBody)+`"}`)},
		{"FI2", 400, "INVALID_REQUEST", gReq(post, "/api/v1/find", `{"query":"a","trace":true}`)},
		{"FI3", 400, "INVALID_REQUEST", gReq(post, "/api/v1/find", `{"query":"a","history":"maybe"}`)},
		{"FI4", 400, "INVALID_REQUEST", gReq(post, "/api/v1/find", `{"query":"a","filter":{"tagged":" "}}`)},
		{"FI5", 400, "INVALID_REQUEST", gReq(post, "/api/v1/find", `{"query":"a","mode":"nope"}`)},
		{"FI6", 422, "SEMANTIC_UNAVAILABLE", gReq(post, "/api/v1/find", `{"query":"anything","search":{"fallback_to_fts":false}}`)},
		{"FI7", 500, "INTERNAL_ERROR", gFail(errGoldenInternal, gFindFaults, post, "/api/v1/find", `{"query":"anything","mode":"fts"}`)},

		// GET /events
		{"EV1", 500, "STREAMING_UNSUPPORTED", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			rr := httptest.NewRecorder()
			req := httptest.NewRequestWithContext(sharing.WithViewer(t.Context(), sharing.Unrestricted), get, "/api/v1/events", nil)
			HandleSSE(e.svc, SSEConfig{}).ServeHTTP(gNoFlush{rr}, req)
			return rr
		}},
		{"EV2", 400, CodeInvalidEventID, gReq(get, "/api/v1/events?last_event_id=abc", nil)},
		{"EV3", 410, CodeEventIDExpired, gReq(get, "/api/v1/events?last_event_id=100", nil)},
		{"EV4", 500, "INTERNAL_ERROR", gFail(errGoldenInternal, []string{"Outbox.Head"}, get, "/api/v1/events?last_event_id=1", nil)},

		// GET and DELETE /search-history
		{"SH1", 501, "NOT_IMPLEMENTED", gFail(storage.ErrNotImplemented, []string{"SearchHistory.List"}, get, "/api/v1/search-history", nil)},
		{"SH2", 500, "INTERNAL_ERROR", gFail(errGoldenInternal, []string{"SearchHistory.List"}, get, "/api/v1/search-history", nil)},
		{"SD1", 501, "NOT_IMPLEMENTED", gFail(storage.ErrNotImplemented, []string{"SearchHistory.Clear"}, del, "/api/v1/search-history", nil)},
		{"SD2", 500, "INTERNAL_ERROR", gFail(errGoldenInternal, []string{"SearchHistory.Clear"}, del, "/api/v1/search-history", nil)},
	}
}
