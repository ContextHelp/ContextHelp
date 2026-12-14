package http

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// gGet serves GET path through e's router as the owner.
func gGet(e *gEnv, path string) *httptest.ResponseRecorder {
	return e.do(http.MethodGet, path, nil)
}

// gFail returns a row runner that makes keys fail with err and then
// serves method path with body.
func gFail(err error, keys []string, method, path string, body any) func(*testing.T, *gEnv) *httptest.ResponseRecorder {
	return func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
		e.drv.fail(err, keys...)
		return e.do(method, path, body)
	}
}

// gReq returns a row runner that serves method path with body.
func gReq(method, path string, body any) func(*testing.T, *gEnv) *httptest.ResponseRecorder {
	return func(t *testing.T, e *gEnv) *httptest.ResponseRecorder { return e.do(method, path, body) }
}

var gLongSource = strings.Repeat("s", service.MaxPageSourceBytes+1)

func goldenListRows() []gRow {
	get := http.MethodGet
	return []gRow{
		// GET /captures
		{"C1", 400, "INVALID_PARAM", gReq(get, "/api/v1/captures", nil)},
		{"C2", 400, "INVALID_PARAM", gReq(get, "/api/v1/captures?source="+gLongSource, nil)},
		{"C3", 400, "INVALID_PARAM", gReq(get, "/api/v1/captures?source=https://example.com/p&kind=page", nil)},
		{"C4", 400, "INVALID_PARAM", gReq(get, "/api/v1/captures?source=https://example.com/p&history=maybe", nil)},
		{"C5", 400, "INVALID_PARAM", gReq(get, "/api/v1/captures?source=https://example.com/p&cursor=not-a-cursor", nil)},
		{"C6", 403, CodeNotShared, gFail(errGoldenRestricted, []string{"Objects.*"}, get, "/api/v1/captures?source=https://example.com/p", nil)},
		{"C7", 500, "LIST_FAILED", gFail(errGoldenInternal, []string{"Objects.*"}, get, "/api/v1/captures?source=https://example.com/p", nil)},
		// GET /lists/{id}/items
		{"L1", 400, "INVALID_PARAM", gReq(get, "/api/v1/lists/l1/items?source="+gLongSource, nil)},
		{"L2", 400, "INVALID_PARAM", gReq(get, "/api/v1/lists/l1/items?limit=0", nil)},
		{"L3", 400, "INVALID_PARAM", gReq(get, "/api/v1/lists/l1/items?cursor=not-a-cursor", nil)},
		{"L4", 404, CodeNotFound, gReq(get, "/api/v1/lists/no-such-list/items", nil)},
		{"L5", 403, CodeNotShared, gFail(errGoldenRestricted, []string{"Objects.Get"}, get, "/api/v1/lists/l1/items", nil)},
		{"L6", 500, "LIST_FAILED", gFail(errGoldenInternal, []string{"Objects.Get"}, get, "/api/v1/lists/l1/items", nil)},
	}
}

// gSuggestFaults are the store reads a suggestion answer makes.
var gSuggestFaults = []string{"Objects.*", "Entities.*"}

func goldenSuggestRows() []gRow {
	var rows []gRow
	for _, kind := range []string{"tags", "mentions"} {
		p := "/api/v1/suggest/" + kind
		get, post := http.MethodGet, http.MethodPost
		rows = append(rows,
			gRow{"G1/" + kind, 400, "INVALID_PARAM", gReq(get, p+"?q=a&nope=1", nil)},
			gRow{"G2/" + kind, 400, "INVALID_PARAM", gReq(get, p+"?q=%20", nil)},
			gRow{"G3/" + kind, 400, "INVALID_PARAM", gReq(get, p+"?q=a&limit=51", nil)},
			gRow{"G4/" + kind, 400, "INVALID_PARAM", gReq(get, p+"?q=a&profile=nope", nil)},
			gRow{"G5/" + kind, 500, "INTERNAL_ERROR", gFail(errGoldenInternal, gSuggestFaults, get, p+"?q=a", nil)},
			gRow{"D1/" + kind, 413, "PAYLOAD_TOO_LARGE", gReq(post, p, `{"content":"`+strings.Repeat("a", maxSuggestBody)+`"}`)},
			gRow{"D2/" + kind, 400, "INVALID_REQUEST", gReq(post, p, `{"content":"a"} {}`)},
			gRow{"D3/" + kind, 400, "INVALID_REQUEST", gReq(post, p, `{"content":"a","nope":1}`)},
			gRow{"D4/" + kind, 400, "INVALID_REQUEST", gReq(post, p, `{}`)},
			gRow{"D5/" + kind, 500, "INTERNAL_ERROR", gFail(errGoldenInternal, gSuggestFaults, post, p, `{"content":"alpha beta","title":"alpha"}`)},
		)
	}
	return rows
}

// gRelatedFaults are the store reads a related answer makes.
var gRelatedFaults = []string{"Objects.*", "Edges.*", "Entities.*"}

const gRelatedBody = `{"url":"https://example.com/r","title":"alpha","content":"alpha beta"}`

func goldenRelatedStanceRows() []gRow {
	post, get := http.MethodPost, http.MethodGet
	return []gRow{
		// POST /related
		{"Q1", 400, "INVALID_PARAM", gReq(post, "/api/v1/related?q=1", gRelatedBody)},
		{"Q2", 413, "PAYLOAD_TOO_LARGE", gReq(post, "/api/v1/related", `{"url":"https://example.com/r","content":"`+strings.Repeat("a", maxRelatedBody)+`"}`)},
		{"Q3", 400, "INVALID_REQUEST", gReq(post, "/api/v1/related", `{"url":"https://example.com/r","nope":1}`)},
		{"Q4", 400, "INVALID_REQUEST", gReq(post, "/api/v1/related", `{"url":"https://example.com/r"} {}`)},
		{"Q5", 400, "INVALID_REQUEST", gReq(post, "/api/v1/related", `{"content":"no url"}`)},
		{"Q6", 500, "INTERNAL_ERROR", gFail(errGoldenInternal, gRelatedFaults, post, "/api/v1/related", gRelatedBody)},
		// GET /entities/{slug}/stance
		{"T1", 400, "INVALID_PARAM", gReq(get, "/api/v1/entities/person.ada/stance?history=maybe", nil)},
		{"T2", 403, CodeOwnerOnlyField, func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gAs(principalViewer(t, "prn_alice"), gRouted(EntityStanceSpread(e.svc), "/api/v1/entities/{slug}/stance"),
				get, "/api/v1/entities/person.ada/stance", nil)
		}},
		{"T3", 404, CodeNotFound, gReq(get, "/api/v1/entities/person.nobody/stance", nil)},
		{"T4", 500, "INTERNAL_ERROR", gFail(errGoldenInternal, []string{"Entities.Get"}, get, "/api/v1/entities/person.ada/stance", nil)},
	}
}
