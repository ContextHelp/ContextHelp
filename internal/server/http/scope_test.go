package http

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/auth/authtest"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/testguard"
)

func TestMain(m *testing.M) {
	os.Exit(testguard.Main(m, nil))
}

func newScopeTestService(t *testing.T) *service.Service {
	t.Helper()
	driver := storageutil.NewTestDriver(t)
	return service.New(driver, jobs.NewQueue(driver.Jobs()), builtins.Registry(), search.NewEngine(driver), "", nil)
}

// walkAPIRoutes returns every "METHOD /api/v1/..." route the router
// serves.
func walkAPIRoutes(t *testing.T, r chi.Router) []string {
	t.Helper()
	var out []string
	require.NoError(t, chi.Walk(r, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if strings.HasPrefix(route, "/api/v1/") {
			out = append(out, method+" "+route)
		}
		return nil
	}))
	require.NotEmpty(t, out, "walk found no /api/v1 routes")
	return out
}

// tableEntry finds the route-table entry serving a walked route.
func tableEntry(table []apiRoute, walked string) (apiRoute, bool) {
	method, pattern, _ := strings.Cut(walked, " ")
	for _, rt := range table {
		if "/api/v1"+rt.Pattern == pattern && (rt.Method == "" || rt.Method == method) {
			return rt, true
		}
	}
	return apiRoute{}, false
}

var urlParam = regexp.MustCompile(`\{[^}]+\}`)

// anyPrincipalRouteSet is every route any authenticated principal
// reaches whatever scopes it holds: the caller's own identity. Pinned
// so a route cannot drop its scope unnoticed.
var anyPrincipalRouteSet = []string{"GET /api/v1/whoami"}

// Every route the router serves under /api/v1 must come from the
// route-to-scope table and declare a known scope, or be one of the
// pinned routes any authenticated principal reaches.
func TestRouteCoverageEveryRouteDeclaresAScope(t *testing.T) {
	svc := newScopeTestService(t)
	rc := RouterConfig{Auth: authtest.Fixed(&authn.Principal{ID: "none"})}
	table := apiRoutes(svc, rc)
	walked := walkAPIRoutes(t, NewRouterWithConfig(svc, rc))

	for _, w := range walked {
		rt, ok := tableEntry(table, w)
		if !assert.True(t, ok, "%s is served but missing from the route-to-scope table", w) {
			continue
		}
		if rt.Scope == authn.ScopeAnyPrincipal {
			assert.Contains(t, anyPrincipalRouteSet, w, "%s needs no scope but is not pinned", w)
			continue
		}
		assert.True(t, slices.Contains(authn.AllScopes, rt.Scope), "%s declares unknown scope %q", w, rt.Scope)
	}
}

// Behavioral half of the coverage check: a principal holding no scope is
// refused by every route with 403 naming the route's scope, so every
// route is really mounted behind RequireScope, and answered 200 by the
// pinned routes any principal reaches. Handlers of refused routes never
// run. Steward access is on, so its routes exist and are checked too.
func TestRouteCoverageScopelessPrincipalDeniedEverywhere(t *testing.T) {
	svc := newScopeTestService(t)
	rc := stewardsOn(t, svc, RouterConfig{Auth: authtest.Fixed(&authn.Principal{ID: "none"})})
	table := apiRoutes(svc, rc)
	router := NewRouterWithConfig(svc, rc)

	for _, w := range walkAPIRoutes(t, router) {
		rt, ok := tableEntry(table, w)
		require.True(t, ok, "%s missing from the table", w)
		method, pattern, _ := strings.Cut(w, " ")
		// Bounded so a route that wrongly reaches a streaming handler
		// (SSE) fails the assertion instead of hanging the run.
		ctx, cancel := context.WithTimeout(ownerCtx(), 2*time.Second)
		req := httptest.NewRequestWithContext(ctx, method, urlParam.ReplaceAllString(pattern, "x"), nil)
		req.Header.Set("Authorization", "Bearer any")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		cancel()

		if slices.Contains(anyPrincipalRouteSet, w) {
			assert.Equal(t, http.StatusOK, rec.Code, "%s: scopeless principal refused: %s", w, rec.Body.String())
			continue
		}
		if !assert.Equal(t, http.StatusForbidden, rec.Code, "%s: scopeless principal got through", w) {
			continue
		}
		var env ErrorEnvelope
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env), w)
		assert.Equal(t, CodeInsufficientScope, env.Error.Code, w)
		assert.Equal(t, string(rt.Scope), env.Error.Details["required_scope"], w)
		assert.Contains(t, env.Error.Message, string(rt.Scope), w)
	}
}

// roleServer is an authenticated router with one token per role.
func roleServer(t *testing.T) *httptest.Server {
	t.Helper()
	chain := authtest.TokenChain(
		authtest.Token{Token: "tok-admin-fixture-0123456789abcdef0123456789", Principal: "owner", Roles: []string{authn.RoleAdmin}},
		authtest.Token{Token: "tok-writer-fixture-0123456789abcdef0123456789", Principal: "phone", Roles: []string{authn.RoleWriter}},
		authtest.Token{Token: "tok-reader-fixture-0123456789abcdef0123456789", Principal: "tablet", Roles: []string{authn.RoleReader}},
	)
	ts := httptest.NewServer(NewRouterWithConfig(newScopeTestService(t), RouterConfig{Auth: chain}))
	t.Cleanup(ts.Close)
	return ts
}

func roleDo(t *testing.T, method, url, token string, body any) (*http.Response, []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		require.NoError(t, err)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, rd)
	require.NoError(t, err)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	out, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	resp.Body.Close()
	return resp, out
}

var analyzeBody = map[string]string{"content": "scope test", "type": "text", "source": "test"}

// assertScopeDenied checks a 403 that names the missing scope.
func assertScopeDenied(t *testing.T, resp *http.Response, body []byte, scope authn.Scope) {
	t.Helper()
	require.Equal(t, http.StatusForbidden, resp.StatusCode, string(body))
	assert.Equal(t, CodeInsufficientScope, errorCode(t, body))
	assert.Contains(t, string(body), string(scope))
	assert.Contains(t, resp.Header.Get("WWW-Authenticate"), `error="insufficient_scope"`)
}

func TestReaderCannotWrite(t *testing.T) {
	ts := roleServer(t)

	resp, body := roleDo(t, http.MethodPost, ts.URL+"/api/v1/analyze", "tok-reader-fixture-0123456789abcdef0123456789", analyzeBody)
	assertScopeDenied(t, resp, body, authn.ScopeWriteObjects)

	resp, _ = roleDo(t, http.MethodGet, ts.URL+"/api/v1/objects", "tok-reader-fixture-0123456789abcdef0123456789", nil)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestWriterWritesButCannotDeleteOrAdminister(t *testing.T) {
	ts := roleServer(t)

	resp, body := roleDo(t, http.MethodPost, ts.URL+"/api/v1/analyze", "tok-writer-fixture-0123456789abcdef0123456789", analyzeBody)
	assert.Equal(t, http.StatusAccepted, resp.StatusCode, string(body))

	resp, body = roleDo(t, http.MethodDelete, ts.URL+"/api/v1/objects/o-1", "tok-writer-fixture-0123456789abcdef0123456789", nil)
	assertScopeDenied(t, resp, body, authn.ScopeDeleteObjects)

	resp, body = roleDo(t, http.MethodPost, ts.URL+"/api/v1/inbox/i-1/triage", "tok-writer-fixture-0123456789abcdef0123456789", nil)
	assertScopeDenied(t, resp, body, authn.ScopeProcessInbox)

	resp, body = roleDo(t, http.MethodGet, ts.URL+"/api/v1/audit-log", "tok-writer-fixture-0123456789abcdef0123456789", nil)
	assertScopeDenied(t, resp, body, authn.ScopeAdminAudit)

	resp, body = roleDo(t, http.MethodPost, ts.URL+"/api/v1/jobs/j-1/cancel", "tok-writer-fixture-0123456789abcdef0123456789", nil)
	assertScopeDenied(t, resp, body, authn.ScopeCancelJobs)

	resp, body = roleDo(t, http.MethodPost, ts.URL+"/api/v1/steps/install", "tok-writer-fixture-0123456789abcdef0123456789", map[string]string{})
	assertScopeDenied(t, resp, body, "admin:steps")

	resp, body = roleDo(t, http.MethodDelete, ts.URL+"/api/v1/steps/some-step", "tok-writer-fixture-0123456789abcdef0123456789", nil)
	assertScopeDenied(t, resp, body, "admin:steps")
}

func TestAdminPassesEveryScope(t *testing.T) {
	ts := roleServer(t)

	resp, body := roleDo(t, http.MethodPost, ts.URL+"/api/v1/analyze", "tok-admin-fixture-0123456789abcdef0123456789", analyzeBody)
	assert.Equal(t, http.StatusAccepted, resp.StatusCode, string(body))

	// Past the scope check: the handler answers for the missing object.
	resp, body = roleDo(t, http.MethodDelete, ts.URL+"/api/v1/objects/o-missing", "tok-admin-fixture-0123456789abcdef0123456789", nil)
	assert.NotEqual(t, http.StatusForbidden, resp.StatusCode, string(body))
	assert.NotEqual(t, http.StatusUnauthorized, resp.StatusCode, string(body))

	resp, body = roleDo(t, http.MethodGet, ts.URL+"/api/v1/audit-log", "tok-admin-fixture-0123456789abcdef0123456789", nil)
	assert.Equal(t, http.StatusOK, resp.StatusCode, string(body))
}

// 401 is a missing or invalid token; 403 is a valid token without the
// scope.
func TestMissingOrInvalidTokenIs401(t *testing.T) {
	ts := roleServer(t)

	resp, _ := roleDo(t, http.MethodGet, ts.URL+"/api/v1/objects", "", nil)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	resp, _ = roleDo(t, http.MethodGet, ts.URL+"/api/v1/objects", "tok-nope", nil)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

// A private instance (no auth provider) grants every scope without a
// token and reports the local principal.
func TestPrivateInstanceNeedsNoToken(t *testing.T) {
	ts := httptest.NewServer(NewRouterWithConfig(newScopeTestService(t), RouterConfig{}))
	t.Cleanup(ts.Close)

	resp, body := roleDo(t, http.MethodPost, ts.URL+"/api/v1/analyze", "", analyzeBody)
	assert.Equal(t, http.StatusAccepted, resp.StatusCode, string(body))

	resp, body = roleDo(t, http.MethodGet, ts.URL+"/api/v1/audit-log", "", nil)
	assert.Equal(t, http.StatusOK, resp.StatusCode, string(body))

	resp, body = roleDo(t, http.MethodGet, ts.URL+"/api/v1/whoami", "", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	var who whoamiResponse
	require.NoError(t, json.Unmarshal(body, &who))
	assert.Equal(t, storage.OwnerPrincipal, who.Principal)
	assert.Equal(t, authn.AllScopes, who.Scopes)
}

func TestWhoamiReportsPrincipalRolesScopes(t *testing.T) {
	ts := roleServer(t)

	for token, want := range map[string]struct {
		principal string
		role      string
	}{
		"tok-admin-fixture-0123456789abcdef0123456789":  {"owner", authn.RoleAdmin},
		"tok-writer-fixture-0123456789abcdef0123456789": {"phone", authn.RoleWriter},
		"tok-reader-fixture-0123456789abcdef0123456789": {"tablet", authn.RoleReader},
	} {
		resp, body := roleDo(t, http.MethodGet, ts.URL+"/api/v1/whoami", token, nil)
		require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
		var who whoamiResponse
		require.NoError(t, json.Unmarshal(body, &who))
		bundle, _ := authn.Bundle(want.role)
		assert.Equal(t, want.principal, who.Principal)
		assert.Equal(t, authn.MethodAPIKey, who.Provider)
		assert.Equal(t, []string{want.role}, who.Roles)
		assert.Equal(t, bundle, who.Scopes, token)
	}

	resp, _ := roleDo(t, http.MethodGet, ts.URL+"/api/v1/whoami", "", nil)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

// whoami answers any authenticated principal, whatever scopes its key
// holds, with the same body as before: its own identity and nothing
// more. A key narrowed to read:objects, or holding no scope at all,
// learns who it is; a caller without a credential still gets 401.
func TestWhoamiAnswersAnyAuthenticatedPrincipal(t *testing.T) {
	svc := newScopeTestService(t)
	for name, scopes := range map[string][]authn.Scope{
		"read:objects only": {authn.ScopeReadObjects},
		"no scope":          {},
	} {
		p := &authn.Principal{ID: "phone", Name: "Phone", Provider: authn.MethodAPIKey, Roles: []string{authn.RoleReader}, Scopes: scopes}
		router := NewRouterWithConfig(svc, RouterConfig{Auth: authtest.Fixed(p)})
		req := httptest.NewRequest(http.MethodGet, "/api/v1/whoami", nil)
		req.Header.Set("Authorization", "Bearer any")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code, "%s: %s", name, rec.Body.String())
		want, err := json.Marshal(scopes)
		require.NoError(t, err)
		assert.JSONEq(t, `{"principal":"phone","name":"Phone","provider":"api_key","roles":["reader"],"scopes":`+string(want)+`,"via":"token"}`,
			rec.Body.String(), name)
		assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"), name)
	}

	// The same key is still refused the routes its scopes do not open.
	p := &authn.Principal{ID: "phone", Roles: []string{authn.RoleReader}, Scopes: []authn.Scope{authn.ScopeReadObjects}}
	router := NewRouterWithConfig(svc, RouterConfig{Auth: authtest.Fixed(p)})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/system/reminders", nil)
	req.Header.Set("Authorization", "Bearer any")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())

	ts := roleServer(t)
	resp, body := roleDo(t, http.MethodGet, ts.URL+"/api/v1/whoami", "", nil)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, string(body))
	resp, body = roleDo(t, http.MethodGet, ts.URL+"/api/v1/whoami", "tok-nope", nil)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, string(body))
}

// RequireScope on its own: the any-principal marker still needs a
// principal (401 without one, handler not run) and opens to one holding
// no scope; an empty scope opens to nobody, a principal holding every
// scope included.
func TestRequireScopeAnyPrincipalAndEmptyScope(t *testing.T) {
	serve := func(scope authn.Scope, p *authn.Principal) (*httptest.ResponseRecorder, bool) {
		ran := false
		h := RequireScope(scope, nil)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			ran = true
			w.WriteHeader(http.StatusOK)
		}))
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		if p != nil {
			req = req.WithContext(authn.Attach(req.Context(), p))
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec, ran
	}

	rec, ran := serve(authn.ScopeAnyPrincipal, nil)
	assert.Equal(t, http.StatusUnauthorized, rec.Code, rec.Body.String())
	assert.False(t, ran)

	rec, ran = serve(authn.ScopeAnyPrincipal, &authn.Principal{ID: "phone"})
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.True(t, ran)

	rec, ran = serve("", &authn.Principal{ID: "admin", Scopes: slices.Clone(authn.AllScopes)})
	assert.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), CodeInsufficientScope)
	assert.False(t, ran)
}

// Federation push needs write:objects on top of its peer rule: a
// reader principal is refused before the handler runs; a writer reaches
// the handler (which then checks the principal is a peer).
func TestFederationPushRequiresWriteObjects(t *testing.T) {
	svc := newScopeTestService(t)
	for role, wantScopeDenied := range map[string]bool{authn.RoleReader: true, authn.RoleWriter: false, authn.RoleAdmin: false} {
		p := &authn.Principal{ID: role, Roles: []string{role}, Scopes: authn.ScopesForRoles([]string{role})}
		router := NewRouterWithConfig(svc, RouterConfig{Auth: authtest.Fixed(p)})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/federation/push", strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer any")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		denied := rec.Code == http.StatusForbidden && strings.Contains(rec.Body.String(), "INSUFFICIENT_SCOPE")
		assert.Equal(t, wantScopeDenied, denied, "%s: status %d body %s", role, rec.Code, rec.Body.String())
	}
}

// The capture dry run makes the server fetch a URL, as a capture does:
// it takes write:objects, which a reader lacks.
func TestCapturePreviewRequiresWriteObjects(t *testing.T) {
	ts := roleServer(t)
	body := map[string]string{"url": "https://example.com/a", "pipeline": "text.short"}

	resp, out := roleDo(t, http.MethodPost, ts.URL+"/api/v1/capture/preview", "tok-reader-fixture-0123456789abcdef0123456789", body)
	assertScopeDenied(t, resp, out, authn.ScopeWriteObjects)

	resp, out = roleDo(t, http.MethodPost, ts.URL+"/api/v1/capture/preview", "tok-admin-fixture-0123456789abcdef0123456789", body)
	assert.NotEqual(t, CodeInsufficientScope, errorCode(t, out), "admin: %d %s", resp.StatusCode, out)
}

// uiSessionRoutes is every route a web UI browser session can reach:
// the routes whose scope is in authn.UISessionScopes. Pinned here so a
// new route declaring a ui-set scope, or a change to the set, fails
// until someone decides a browser session should have it.
var uiSessionRouteSet = []string{
	"GET /api/v1/whoami",
	"GET /api/v1/objects",
	"GET /api/v1/objects/facets",
	"GET /api/v1/tags",
	// Suggestions read as GET /tags and GET /entities do; feedback is
	// the session's own state (write:self).
	"GET /api/v1/suggest/tags",
	"POST /api/v1/suggest/tags",
	"GET /api/v1/suggest/mentions",
	"POST /api/v1/suggest/mentions",
	"GET /api/v1/objects/{id}",
	"GET /api/v1/objects/{id}/related",
	"GET /api/v1/objects/{id}/edges",
	"DELETE /api/v1/objects/{id}",
	"DELETE /api/v1/objects/by-source",
	"GET /api/v1/objects/by-source/check",
	"GET /api/v1/holds",
	"POST /api/v1/holds",
	"DELETE /api/v1/holds/{hold_id}",
	"GET /api/v1/jobs",
	"GET /api/v1/jobs/{id}",
	"GET /api/v1/jobs/stats",
	"POST /api/v1/jobs/{id}/retry",
	"GET /api/v1/search",
	"POST /api/v1/find",
	"POST /api/v1/related",
	"GET /api/v1/search/graph",
	"GET /api/v1/entities",
	"GET /api/v1/entities/{slug}",
	"GET /api/v1/entities/{slug}/backlinks",
	"GET /api/v1/entities/{slug}/stance",
	"GET /api/v1/entities/resolve",
	// The lateral candidate list is owner only and read-only; a browser
	// session is the owner reading their own candidates, which is fine.
	"GET /api/v1/lateral/candidates",
	"GET /api/v1/steps/registries",
	"GET /api/v1/feeds",
	"GET /api/v1/import/{id}",
	"GET /api/v1/importers/runs/{id}",
	"GET /api/v1/system/reminders",
	"GET /api/v1/inbox",
	"GET /api/v1/inbox/queue",
	"GET /api/v1/events",
	"GET /api/v1/aliases",
	"GET /api/v1/aliases/{alias}",
	"GET /api/v1/capture/recent",
	"GET /api/v1/captures",
	"GET /api/v1/lists/{id}/items",
	"GET /api/v1/profiles",
	"GET /api/v1/saved-searches",
	"GET /api/v1/saved-searches/{name}",
	"GET /api/v1/search-history",
	"GET /api/v1/pages",
	"GET /api/v1/pages/{slug}",
	"GET /api/v1/topic-index",
	"GET /api/v1/topic-index/{topic}",
	"GET /api/v1/stats",
	"DELETE /api/v1/ui/session",
	// write:self: a session manages its own credentials.
	"GET /api/v1/self/keys", "POST /api/v1/self/keys", "DELETE /api/v1/self/keys/{key}",
	"GET /api/v1/self/identities", "DELETE /api/v1/self/identities/{identity}",
	"GET /api/v1/self/sessions", "DELETE /api/v1/self/sessions/{session}",
	"GET /api/v1/self/subscriptions", "DELETE /api/v1/self/subscriptions/{topic}", "DELETE /api/v1/self",
	"POST /api/v1/share/signup-tickets", "GET /api/v1/share/signup-tickets", "DELETE /api/v1/share/signup-tickets/{id}",
	"PUT /api/v1/self/keys/{key}/policy",
	// admin:shares: the Sharing page (ADR-080 §11), which only an
	// admin's session holds.
	"POST /api/v1/share/invites",
	"GET /api/v1/share/audiences", "POST /api/v1/share/audiences", "GET /api/v1/share/audiences/{audience}",
	"PUT /api/v1/share/audiences/{audience}/members/{principal}", "DELETE /api/v1/share/audiences/{audience}/members/{principal}",
	"GET /api/v1/share/policies", "POST /api/v1/share/policies",
	"GET /api/v1/share/policies/{policy}", "PUT /api/v1/share/policies/{policy}",
	"GET /api/v1/share/templates", "POST /api/v1/share/templates/{name}",
	"GET /api/v1/share/grants", "POST /api/v1/share/grants", "DELETE /api/v1/share/grants/{grant}",
	"GET /api/v1/principals/{id}/ceiling", "PUT /api/v1/principals/{id}/ceiling",
	"PUT /api/v1/share/keys/{key}/policy",
	// write:self: the approval queue (ADR-083 §9); stewards and
	// approvers act from a browser.
	"GET /api/v1/approvals", "GET /api/v1/approvals/{id}",
	"POST /api/v1/approvals/{id}/approve", "POST /api/v1/approvals/{id}/reject",
	"DELETE /api/v1/approvals/{id}",
	// request:steward and write:self: steward access (ADR-083 §2, §3);
	// a steward elevates from a browser, and only from one.
	"POST /api/v1/steward/grants", "GET /api/v1/steward/grants", "GET /api/v1/steward/grants/{id}",
	"POST /api/v1/steward/grants/{id}/revoke",
	"POST /api/v1/steward/grants/{id}/elevate", "DELETE /api/v1/steward/grants/{id}/elevate",
}

// The ui scope set, applied to the route table, yields exactly the web
// UI's routes: its reads, its own writes (delete an object, retry a job,
// sign out) and the registry list. The routes a session must never
// reach declare scopes outside the set.
func TestUISessionRouteSetPinned(t *testing.T) {
	svc := newScopeTestService(t)
	rc := RouterConfig{Auth: authtest.Fixed(&authn.Principal{ID: "none"})}
	table := apiRoutes(svc, rc)

	var got []string
	for _, w := range walkAPIRoutes(t, NewRouterWithConfig(svc, rc)) {
		rt, ok := tableEntry(table, w)
		require.True(t, ok, "%s missing from the table", w)
		if rt.NoSession {
			continue
		}
		if rt.Scope == authn.ScopeAnyPrincipal || slices.Contains(authn.UISessionScopes, rt.Scope) {
			got = append(got, w)
		}
	}
	assert.ElementsMatch(t, uiSessionRouteSet, got)

	// A route that takes a ui-set scope but is never a session's: the
	// extension never applies obligations.
	var noSession []string
	for _, w := range walkAPIRoutes(t, NewRouterWithConfig(svc, rc)) {
		if rt, _ := tableEntry(table, w); rt.NoSession {
			noSession = append(noSession, w)
		}
	}
	assert.ElementsMatch(t, []string{"POST /api/v1/obligations"}, noSession)

	// Minting takes read:ui, which every role holds and no session; the
	// sign-out route takes signout:ui, which only sessions hold.
	mint, _ := tableEntry(table, "POST /api/v1/ui/login-codes")
	assert.Equal(t, authn.ScopeReadUI, mint.Scope)
	signOut, _ := tableEntry(table, "DELETE /api/v1/ui/session")
	assert.Equal(t, authn.ScopeSignoutUI, signOut.Scope)

	for _, w := range []string{
		"POST /api/v1/ui/login-codes",
		"GET /api/v1/audit-log",
		"POST /api/v1/federation/push",
		"POST /api/v1/mcp", "GET /api/v1/mcp/",
		"GET /api/v1/watches", "GET /api/v1/watches/{id}/files",
		"GET /api/v1/pipelines", "GET /api/v1/steps",
		"POST /api/v1/pipelines/enqueue", "POST /api/v1/steps/install",
		"POST /api/v1/steps/registries/fetch", "POST /api/v1/entities/registry-sync",
		"DELETE /api/v1/aliases/{alias}", "DELETE /api/v1/saved-searches/{name}", "DELETE /api/v1/search-history",
		"PATCH /api/v1/objects/{id}", "POST /api/v1/analyze", "POST /api/v1/capture/preview",
		"POST /api/v1/edges", "DELETE /api/v1/edges",
		"POST /api/v1/pages/{slug}/refresh", "POST /api/v1/topic-index",
	} {
		rt, ok := tableEntry(table, w)
		require.True(t, ok, "%s missing from the table", w)
		assert.False(t, slices.Contains(authn.UISessionScopes, rt.Scope), "%s: scope %s is in the ui set", w, rt.Scope)
	}
}

// A browser session holds delete:objects and still cannot apply an
// obligation: refused with 403 before the handler runs, nothing
// applied; a token holding the scope reaches it.
func TestUISessionRefusedObligations(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	svc := service.New(driver, jobs.NewQueue(driver.Jobs()), builtins.Registry(), search.NewEngine(driver), "", nil)
	now := time.Now().UTC().Truncate(time.Second)
	const subj = "https://example.com/session-obligation"
	require.NoError(t, driver.Objects().Create(context.Background(), &storage.KnowledgeObject{
		ID: "o-session-ob", Type: "note", RawContent: "kept", Source: "test", SourceKey: subj,
		Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
	}))
	doc := map[string]any{"id": "ob-session", "kind": "erase", "subjects": []string{subj}, "effective_at": now.Format(time.RFC3339)}
	raw, err := json.Marshal(doc)
	require.NoError(t, err)

	post := func(p *authn.Principal) *httptest.ResponseRecorder {
		router := NewRouterWithConfig(svc, RouterConfig{Auth: authtest.Fixed(p)})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/obligations", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer any")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set(HeaderCSRF, "1")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	sess := &authn.Principal{
		ID: storage.OwnerPrincipal, Kind: storage.PrincipalKindOwner, Roles: []string{authn.RoleAdmin}, Scopes: authn.UISessionScopes,
		Meta: map[string]string{authn.MetaVia: authn.ViaSession, authn.MetaSessionKind: authn.SessionKindUI},
	}
	require.True(t, slices.Contains(sess.Scopes, authn.ScopeDeleteObjects), "fixture: the session holds the route's scope")
	rec := post(sess)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	var env ErrorEnvelope
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env))
	assert.Equal(t, CodeInsufficientScope, env.Error.Code)
	assert.Contains(t, env.Error.Message, "web UI session")
	_, err = driver.Objects().Get(context.Background(), "o-session-ob")
	require.NoError(t, err, "nothing erased")
	_, err = driver.Obligations().Get(context.Background(), storage.ObligationOriginOwner, "ob-session")
	require.ErrorIs(t, err, storage.ErrNotFound, "nothing recorded")

	token := &authn.Principal{ID: storage.OwnerPrincipal, Kind: storage.PrincipalKindOwner, Roles: []string{authn.RoleAdmin}, Scopes: []authn.Scope{authn.ScopeDeleteObjects}}
	rec = post(token)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	_, err = driver.Objects().Get(context.Background(), "o-session-ob")
	require.ErrorIs(t, err, storage.ErrNotFound, "a token applies it")
}

// Behavioral half: a session principal holding the whole ui set is
// refused by every route outside the pinned set with 403 naming the
// route's scope. Handlers never run.
func TestUISessionRefusedOutsideRouteSet(t *testing.T) {
	svc := newScopeTestService(t)
	sess := &authn.Principal{
		ID: "ops", Roles: []string{authn.RoleAdmin}, Scopes: authn.UISessionScopes,
		Meta: map[string]string{authn.MetaVia: authn.ViaSession, authn.MetaSessionKind: authn.SessionKindUI},
	}
	rc := RouterConfig{Auth: authtest.Fixed(sess)}
	table := apiRoutes(svc, rc)
	router := NewRouterWithConfig(svc, rc)

	refused := 0
	for _, w := range walkAPIRoutes(t, router) {
		if slices.Contains(uiSessionRouteSet, w) {
			continue
		}
		rt, _ := tableEntry(table, w)
		method, pattern, _ := strings.Cut(w, " ")
		req := httptest.NewRequest(method, urlParam.ReplaceAllString(pattern, "x"), strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer any")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set(HeaderCSRF, "1")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if !assert.Equal(t, http.StatusForbidden, rec.Code, "%s: session got through", w) {
			continue
		}
		var env ErrorEnvelope
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env), w)
		assert.Equal(t, CodeInsufficientScope, env.Error.Code, w)
		assert.Equal(t, string(rt.Scope), env.Error.Details["required_scope"], w)
		refused++
	}
	assert.Greater(t, refused, 50, "walked the routes outside the ui set")
}
