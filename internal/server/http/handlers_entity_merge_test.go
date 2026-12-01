package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// Only admin reaches the merge routes; labels are a read.
func TestEntityMergeRoutesAdminOnly(t *testing.T) {
	ts := roleServer(t)
	routes := []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/api/v1/entities/merge-candidates", nil},
		{http.MethodPost, "/api/v1/entities/merge-auto", map[string]any{"dry_run": true}},
		{http.MethodPost, "/api/v1/entities/merge-auto", map[string]any{"dry_run": true, "semantic": true}},
		{http.MethodGet, "/api/v1/entities/merge-candidates?status=pending", nil},
		{http.MethodPost, "/api/v1/entities/distinct", map[string]any{"a": "a/b", "b": "a/c"}},
		{http.MethodPost, "/api/v1/entities/" + url.PathEscape("a/b") + "/merge", map[string]any{"into": "a/c"}},
		{http.MethodPost, "/api/v1/entities/" + url.PathEscape("a/b") + "/unmerge", map[string]any{}},
	}
	for _, rt := range routes {
		for _, tok := range []string{
			"tok-reader-fixture-0123456789abcdef0123456789",
			"tok-writer-fixture-0123456789abcdef0123456789",
		} {
			resp, body := roleDo(t, rt.method, ts.URL+rt.path, tok, rt.body)
			assertScopeDenied(t, resp, body, authn.ScopeAdminEntities)
		}
		resp, body := roleDo(t, rt.method, ts.URL+rt.path, "tok-admin-fixture-0123456789abcdef0123456789", rt.body)
		assert.NotEqual(t, http.StatusForbidden, resp.StatusCode, "%s %s: %s", rt.method, rt.path, body)
	}
	// A reader holds read:objects, which is all the labels route asks of a scope.
	resp, body := roleDo(t, http.MethodGet, ts.URL+"/api/v1/entities/"+url.PathEscape("a/b")+"/labels",
		"tok-reader-fixture-0123456789abcdef0123456789", nil)
	assert.NotContains(t, string(body), CodeInsufficientScope, "%d %s", resp.StatusCode, body)
}

func mergeFixture(t *testing.T) (*httptest.Server, *service.Service) {
	t.Helper()
	driver := storageutil.NewTestDriver(t)
	svc := service.NewWithOptions(driver, jobs.NewQueue(driver.Jobs()), builtins.Registry(),
		search.NewEngine(driver), "", nil, nil, config.Config{})
	now := time.Now().UTC()
	for _, e := range []storage.Entity{
		{Slug: "concept/germany", Title: "Germany", Namespace: "concept", Aliases: []string{"Allemagne"}, CreatedAt: now.Add(-2 * time.Hour)},
		{Slug: "concept/allemagne", Title: "Allemagne", Namespace: "concept", CreatedAt: now.Add(-time.Hour)},
		{Slug: "org/germany", Title: "Germany", Namespace: "org", CreatedAt: now},
	} {
		e.UpdatedAt = e.CreatedAt
		require.NoError(t, driver.Entities().Upsert(t.Context(), &e))
	}
	r := chi.NewRouter()
	owner := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, req *http.Request) {
			// The owner's viewer joins the context the router filled.
			h(w, req.WithContext(sharing.WithViewer(req.Context(), sharing.Unrestricted)))
		}
	}
	r.Get("/entities/merge-candidates", owner(EntityMergeCandidates(svc)))
	r.Post("/entities/merge-auto", owner(AutoMergeEntities(svc)))
	r.Post("/entities/distinct", owner(DistinctEntities(svc)))
	r.Get("/entities/{slug}/labels", owner(EntityLabels(svc, nil)))
	r.Post("/entities/{slug}/merge", owner(MergeEntity(svc)))
	r.Post("/entities/{slug}/unmerge", owner(UnmergeEntity(svc)))
	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)
	return ts, svc
}

func call(t *testing.T, method, target, body string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(method, target, strings.NewReader(body))
	require.NoError(t, err)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestEntityMergeRoutesFlow(t *testing.T) {
	ts, svc := mergeFixture(t)
	slug := url.PathEscape

	code, out := call(t, http.MethodGet, ts.URL+"/entities/merge-candidates", "")
	require.Equal(t, http.StatusOK, code)
	cands := out["data"].([]any)
	require.Len(t, cands, 1, "the same name in another namespace is no candidate: %v", out)
	assert.Equal(t, "concept/allemagne", cands[0].(map[string]any)["loser"])

	// A refused merge is a 409, an unknown entity a 404, a missing target a 400.
	code, out = call(t, http.MethodPost, ts.URL+"/entities/"+slug("org/germany")+"/merge", `{"into":"concept/germany"}`)
	assert.Equal(t, http.StatusConflict, code, out)
	assert.Equal(t, "MERGE_REFUSED", out["error"].(map[string]any)["code"])
	code, _ = call(t, http.MethodPost, ts.URL+"/entities/"+slug("concept/nothing")+"/merge", `{"into":"concept/germany"}`)
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = call(t, http.MethodPost, ts.URL+"/entities/"+slug("concept/allemagne")+"/merge", `{}`)
	assert.Equal(t, http.StatusBadRequest, code)

	code, out = call(t, http.MethodPost, ts.URL+"/entities/"+slug("concept/allemagne")+"/merge", `{"into":"concept/germany","dry_run":true}`)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, true, out["dry_run"])
	e, _ := svc.GetEntity(ownerCtx(), "concept/allemagne")
	assert.Empty(t, e.MergedInto, "a dry run changes nothing")

	code, out = call(t, http.MethodPost, ts.URL+"/entities/"+slug("concept/allemagne")+"/merge", `{"into":"concept/germany"}`)
	require.Equal(t, http.StatusOK, code, out)
	assert.Equal(t, true, out["merged"])
	code, out = call(t, http.MethodGet, ts.URL+"/entities/"+slug("concept/germany")+"/labels", "")
	require.Equal(t, http.StatusOK, code)
	assert.NotEmpty(t, out["data"])

	code, out = call(t, http.MethodPost, ts.URL+"/entities/"+slug("concept/allemagne")+"/unmerge", `{}`)
	require.Equal(t, http.StatusOK, code, out)
	assert.Equal(t, true, out["unmerged"])
	code, out = call(t, http.MethodPost, ts.URL+"/entities/"+slug("concept/allemagne")+"/unmerge", `{}`)
	assert.Equal(t, http.StatusConflict, code)
	assert.Equal(t, "NOT_MERGED", out["error"].(map[string]any)["code"])

	// The split holds: the automatic pass leaves the pair alone.
	code, out = call(t, http.MethodPost, ts.URL+"/entities/merge-auto", `{"dry_run":true}`)
	require.Equal(t, http.StatusOK, code)
	assert.Empty(t, out["data"])
}

func TestEntityMergeReviewRoutes(t *testing.T) {
	ts, _ := mergeFixture(t)
	slug := url.PathEscape

	code, out := call(t, http.MethodGet, ts.URL+"/entities/merge-candidates?status=pending", "")
	require.Equal(t, http.StatusOK, code)
	assert.Empty(t, out["data"], "nothing is queued before a semantic pass")
	code, out = call(t, http.MethodGet, ts.URL+"/entities/merge-candidates?status=bogus", "")
	assert.Equal(t, http.StatusBadRequest, code, out)
	code, _ = call(t, http.MethodGet, ts.URL+"/entities/merge-candidates?status=all&namespace=concept", "")
	assert.Equal(t, http.StatusOK, code)

	// The semantic pass answers its report; a dry run with no models says why it found nothing to ask.
	code, out = call(t, http.MethodPost, ts.URL+"/entities/merge-auto", `{"dry_run":true,"semantic":true}`)
	require.Equal(t, http.StatusOK, code, out)
	sem, ok := out["semantic"].(map[string]any)
	require.True(t, ok, "the report is part of the answer: %v", out)
	assert.Equal(t, true, sem["dry_run"])
	assert.NotEmpty(t, sem["notes"])
	code, out = call(t, http.MethodPost, ts.URL+"/entities/merge-auto", `{"dry_run":true}`)
	require.Equal(t, http.StatusOK, code)
	assert.NotContains(t, out, "semantic", "the deterministic answer is unchanged")

	// Split a pair: 400 without both slugs, 404 for an unknown entity.
	code, _ = call(t, http.MethodPost, ts.URL+"/entities/distinct", `{"a":"concept/germany"}`)
	assert.Equal(t, http.StatusBadRequest, code)
	code, _ = call(t, http.MethodPost, ts.URL+"/entities/distinct", `{"a":"concept/germany","b":"concept/nothing"}`)
	assert.Equal(t, http.StatusNotFound, code)
	code, out = call(t, http.MethodPost, ts.URL+"/entities/distinct", `{"a":"concept/germany","b":"concept/allemagne"}`)
	require.Equal(t, http.StatusOK, code, out)
	assert.Equal(t, true, out["distinct"])
	code, out = call(t, http.MethodGet, ts.URL+"/entities/merge-candidates", "")
	require.Equal(t, http.StatusOK, code)
	assert.Empty(t, out["data"], "a split pair is not proposed again")
	_ = slug
}
