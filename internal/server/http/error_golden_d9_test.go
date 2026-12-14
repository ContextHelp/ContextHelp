package http

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/retrieval"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
)

// d9Route is one route whose 500 answer sent the error text in its body
// (the 25 routes the 15 leaking sites serve). Serve answers one owner
// request in which the route's store call fails with a given error, so
// a test can check what reaches the body, the status and the logs.
type d9Route struct {
	// Key is the method and the pattern under /api/v1, as routes.go
	// declares the route ("PATCH /objects/{id}").
	Key string
	// Code is the route's 500 code.
	Code string

	method, path, pattern string
	body                  any
	faults                []string
	setup                 func(t *testing.T, e *gEnv)
	handler               func(e *gEnv) http.Handler
	// writer, when set, answers err with the route's error writer: no
	// request reaches an unclassified error on that route.
	writer func(err error) *httptest.ResponseRecorder
}

// Serve answers one request to the route through the full router, as
// the owner, with the route's store calls failing with err.
func (d d9Route) Serve(t *testing.T, err error) *httptest.ResponseRecorder {
	t.Helper()
	if d.writer != nil {
		return d.writer(err)
	}
	e := newGEnv(t)
	if d.setup != nil {
		d.setup(t, e)
	}
	e.drv.fail(err, d.faults...)
	return e.do(d.method, d.path, d.body)
}

// ServeAs answers the same request as viewer v, through the route's
// handler mounted alone at its pattern (no route-table middleware).
func (d d9Route) ServeAs(t *testing.T, v sharing.Viewer, err error) *httptest.ResponseRecorder {
	t.Helper()
	if d.writer != nil {
		return d.writer(err)
	}
	e := newGEnv(t)
	if d.setup != nil {
		d.setup(t, e)
	}
	e.drv.fail(err, d.faults...)
	return gAs(v, gRouted(d.handler(e), "/api/v1"+d.pattern), d.method, d.path, d.body)
}

func gSeedOG(t *testing.T, e *gEnv) { seedGoldenObject(t, e, "o-g") }

func d9(method, pattern, path, code string, body any, faults []string, h func(e *gEnv) http.Handler) d9Route {
	return d9Route{Key: method + " " + pattern, Code: code, method: method, path: "/api/v1" + path, pattern: pattern,
		body: body, faults: faults, handler: h}
}

func (d d9Route) with(setup func(*testing.T, *gEnv)) d9Route { d.setup = setup; return d }

// d9Routes lists the 25 routes whose 500 answer sent the error text.
var d9Routes = func() []d9Route {
	get, post, patch, del := http.MethodGet, http.MethodPost, http.MethodPatch, http.MethodDelete
	const ie = "INTERNAL_ERROR"
	objGet := []string{"Objects.Get"}
	routes := []d9Route{
		d9(post, "/analyze", "/analyze", ie, map[string]any{"content": "analyze body"}, []string{"Jobs.Create"},
			func(e *gEnv) http.Handler { return Analyze(e.svc) }),
		d9(post, "/inbox", "/inbox", ie, map[string]any{"content": "inbox body"}, []string{"Objects.Create"},
			func(e *gEnv) http.Handler { return CaptureInbox(e.svc) }),
		d9(post, "/pipelines/enqueue", "/pipelines/enqueue", ie, map[string]any{"content": "body", "pipeline": "text.short"}, []string{"Jobs.Create"},
			func(e *gEnv) http.Handler { return Enqueue(e.svc) }),
		d9(get, "/objects/{id}", "/objects/o-g", ie, nil, objGet,
			func(e *gEnv) http.Handler { return GetObject(e.svc) }).with(gSeedOG),
		d9(patch, "/objects/{id}", "/objects/o-g", ie, map[string]any{"title": "golden title"}, []string{"Objects.Update", "Objects.UpdateUnchanged"},
			func(e *gEnv) http.Handler { return UpdateObject(e.svc) }).with(gSeedOG),
		d9(del, "/objects/{id}", "/objects/o-g", ie, nil, []string{"Objects.Get", "Objects.Delete"},
			func(e *gEnv) http.Handler { return DeleteObject(e.svc) }).with(gSeedOG),
		d9(del, "/objects/by-source", "/objects/by-source?source_key=golden:o-g", ie, nil, []string{"Objects.*"},
			func(e *gEnv) http.Handler { return DeleteBySource(e.svc) }).with(gSeedOG),
		d9(post, "/objects/{id}/reprocess", "/objects/o-g/reprocess", ie, map[string]any{"step": jobs.StepTagger}, objGet,
			func(e *gEnv) http.Handler { return ReprocessObject(e.svc) }).with(gSeedOG),
		d9(get, "/objects", "/objects", ie, nil, []string{"Objects.List", "Objects.ListBySQL"},
			func(e *gEnv) http.Handler { return ListObjects(e.svc) }),
		d9(get, "/objects/facets", "/objects/facets", ie, nil, []string{"Objects.List"},
			func(e *gEnv) http.Handler { return ObjectFacets(e.svc) }),
		d9(get, "/tags", "/tags", ie, nil, []string{"Objects.TagCounts"},
			func(e *gEnv) http.Handler { return ListTags(e.svc) }),
	}
	for _, kind := range []string{"tags", "mentions"} {
		svcKind := map[string]string{"tags": "tag", "mentions": "mention"}[kind]
		routes = append(routes,
			d9(get, "/suggest/"+kind, "/suggest/"+kind+"?q=a", ie, nil, gSuggestFaults,
				func(e *gEnv) http.Handler { return SuggestQuery(e.svc, svcKind, nil) }),
			d9(post, "/suggest/"+kind, "/suggest/"+kind, ie, `{"content":"alpha beta","title":"alpha"}`, gSuggestFaults,
				func(e *gEnv) http.Handler { return SuggestDraft(e.svc, svcKind, nil) }),
		)
	}
	routes = append(routes,
		d9(post, "/related", "/related", ie, gRelatedBody, gRelatedFaults,
			func(e *gEnv) http.Handler { return RelatedDraft(e.svc, retrieval.SemanticSource{}) }),
		d9(get, "/entities/{slug}/stance", "/entities/person.ada/stance", ie, nil, []string{"Entities.Get"},
			func(e *gEnv) http.Handler { return EntityStanceSpread(e.svc) }),
		d9(post, "/find", "/find", ie, `{"query":"anything","mode":"fts"}`, gFindFaults,
			func(e *gEnv) http.Handler { return Find(e.svc, retrieval.SemanticSource{}) }),
		d9Route{Key: post + " /capture/preview", Code: "PREVIEW_FAILED", writer: gPreviewWriter},
		d9(get, "/search-history", "/search-history", ie, nil, []string{"SearchHistory.List"},
			func(e *gEnv) http.Handler { return ListSearchHistory(e.svc) }),
		d9(del, "/search-history", "/search-history", ie, nil, []string{"SearchHistory.Clear"},
			func(e *gEnv) http.Handler { return ClearSearchHistory(e.svc) }),
		d9(post, "/saved-searches", "/saved-searches", ie, map[string]any{"name": "golden", "query": "type==note"}, []string{"SavedSearches.*"},
			func(e *gEnv) http.Handler { return CreateSavedSearch(e.svc) }),
		d9(get, "/saved-searches", "/saved-searches", ie, nil, []string{"SavedSearches.List"},
			func(e *gEnv) http.Handler { return ListSavedSearches(e.svc) }),
		d9(get, "/saved-searches/{name}", "/saved-searches/golden", ie, nil, []string{"SavedSearches.GetByName"},
			func(e *gEnv) http.Handler { return GetSavedSearch(e.svc) }),
		d9(del, "/saved-searches/{name}", "/saved-searches/golden", ie, nil, []string{"SavedSearches.Delete", "SavedSearches.GetByName"},
			func(e *gEnv) http.Handler { return DeleteSavedSearch(e.svc) }),
	)
	return routes
}()

// goldenRestrictedRows: on each of the 25 routes, a scoped store's
// refusal of an owner-only read is 403 NOT_SHARED; the refusal shaped
// as "no viewer attached" (both sentinels) stays a 500 with the route's
// code. On GET /entities/{slug}/stance the service answers a restricted
// caller OWNER_ONLY_FIELD before any read (row T2); a refusal from the
// store that reaches the handler is NOT_SHARED, as on the others.
func goldenRestrictedRows() []gRow {
	var rows []gRow
	for _, d := range d9Routes {
		rows = append(rows,
			gRow{d.Key + "/restricted", 403, CodeNotShared, func(t *testing.T, _ *gEnv) *httptest.ResponseRecorder {
				return d.Serve(t, errGoldenRestricted)
			}},
			gRow{d.Key + "/noviewer", 500, d.Code, func(t *testing.T, _ *gEnv) *httptest.ResponseRecorder {
				return d.Serve(t, errGoldenNoViewer)
			}},
		)
	}
	return rows
}

// The table holds the 25 routes, each once.
func TestD9RoutesTable(t *testing.T) {
	seen := map[string]bool{}
	for _, d := range d9Routes {
		if seen[d.Key] {
			t.Errorf("duplicate %s", d.Key)
		}
		seen[d.Key] = true
	}
	if len(d9Routes) != 25 {
		t.Errorf("%d routes, want 25", len(d9Routes))
	}
}
