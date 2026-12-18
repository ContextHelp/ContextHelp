package http

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/auth/authtest"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const profileWriteBody = `profile:
  profiles:
    ops:
      description: Ops
      tags: [incidents]
      rerank_boosts:
        person: 1.5
    home:
      description: Home
`

// profileWriteEnv is a router over a service whose profiles live in a
// reloadable instance config file, written through the instance's
// profile writer. refuse makes the next reloads fail.
type profileWriteEnv struct {
	router http.Handler
	path   string
	refuse bool
	mu     sync.Mutex
}

func newProfileWriteEnv(t *testing.T, rc RouterConfig) *profileWriteEnv {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "dpkms.yaml")
	require.NoError(t, os.WriteFile(path, []byte("storage:\n  data_dir: "+filepath.Join(dir, "data")+"\n"+profileWriteBody), 0o600))
	opts, err := config.LoadOptions("dpkms", "", []string{path}, nil)
	require.NoError(t, err)
	r, err := config.NewReloadable(opts, nil)
	require.NoError(t, err)
	e := &profileWriteEnv{path: path}
	driver := storageutil.NewTestDriver(t)
	svc := service.New(driver, jobs.NewQueue(driver.Jobs()), builtins.Registry(), search.NewEngine(driver), "", nil)
	service.WithConfigSnapshot(r.Snapshot)(svc)
	service.WithProfileWriter(config.NewProfileWriter(path, config.CascadeOf(opts), func() error {
		e.mu.Lock()
		refuse := e.refuse
		e.mu.Unlock()
		if refuse {
			return errors.New("reload refused")
		}
		return r.Reload(r.Options())
	}))(svc)
	e.router = NewRouterWithConfig(svc, rc)
	return e
}

func (e *profileWriteEnv) file(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(e.path)
	require.NoError(t, err)
	return string(raw)
}

// do sends method path with body (nil: none) and headers, as bearer
// when set.
func (e *profileWriteEnv) do(t *testing.T, method, path, body, bearer string, header ...string) *httptest.ResponseRecorder {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return rec
}

func profileErr(t *testing.T, rec *httptest.ResponseRecorder) (string, map[string]any) {
	t.Helper()
	var env ErrorEnvelope
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env), rec.Body.String())
	return env.Error.Code, env.Error.Details
}

// rowETag is profile slug's version as GET /profiles serves it.
func (e *profileWriteEnv) rowETag(t *testing.T, slug, bearer string) string {
	t.Helper()
	rec := e.do(t, http.MethodGet, "/api/v1/profiles", "", bearer)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var rows []service.Profile
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &rows))
	for _, r := range rows {
		if r.Slug == slug {
			require.NotEmpty(t, r.ETag)
			return r.ETag
		}
	}
	t.Fatalf("no profile %q served", slug)
	return ""
}

// POST /profiles answers 201 with the row and its version in ETag; the
// row is served at once.
func TestCreateProfileRoute(t *testing.T) {
	e := newProfileWriteEnv(t, RouterConfig{})
	rec := e.do(t, http.MethodPost, "/api/v1/profiles", `{"name":"acme:writer","description":"Writing","tags":["drafts"],"default":true}`, "")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var row service.Profile
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &row))
	assert.Equal(t, "acme:writer", row.Slug)
	assert.True(t, row.Default)
	assert.Equal(t, strconv.Quote(row.ETag), rec.Header().Get("ETag"))
	assert.Equal(t, "/api/v1/profiles/acme:writer", rec.Header().Get("Location"))
	assert.Equal(t, row.ETag, e.rowETag(t, "acme:writer", ""))

	rec = e.do(t, http.MethodPost, "/api/v1/profiles", `{"name":"ops"}`, "")
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	code, _ := profileErr(t, rec)
	assert.Equal(t, "PROFILE_EXISTS", code)
}

// Only name, description, tags and default are writable: a body naming
// any other key (or name on a patch) is 400 and writes nothing.
func TestProfileWriteFieldAllowList(t *testing.T) {
	e := newProfileWriteEnv(t, RouterConfig{})
	before := e.file(t)
	for _, key := range []string{
		`"rerank_boosts":{"person":9}`, `"search_strategy":{"mode":"fts"}`, `"schema":{"entity_types":["x"]}`,
		`"mention_namespaces":["x"]`, `"endpoints":["http://x"]`, `"providers":{"llm":"x"}`, `"api_key":"secret"`,
	} {
		rec := e.do(t, http.MethodPost, "/api/v1/profiles", `{"name":"x",`+key+`}`, "")
		assert.Equal(t, http.StatusBadRequest, rec.Code, "create with %s: %s", key, rec.Body.String())
		rec = e.do(t, http.MethodPatch, "/api/v1/profiles/ops", `{"description":"y",`+key+`}`, "")
		assert.Equal(t, http.StatusBadRequest, rec.Code, "patch with %s: %s", key, rec.Body.String())
	}
	rec := e.do(t, http.MethodPatch, "/api/v1/profiles/ops", `{"name":"renamed"}`, "")
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	rec = e.do(t, http.MethodPatch, "/api/v1/profiles/ops", `{}`, "")
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	rec = e.do(t, http.MethodPost, "/api/v1/profiles", `{"name":"x","tags":["a\u202eb"]}`, "")
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Equal(t, before, e.file(t))
}

// PATCH with the version read applies and answers the new version; with
// an older one it is 412 naming the current version, nothing written.
func TestPatchProfileIfMatch(t *testing.T) {
	e := newProfileWriteEnv(t, RouterConfig{})
	read := e.rowETag(t, "ops", "")
	rec := e.do(t, http.MethodPatch, "/api/v1/profiles/ops", `{"tags":["pager"]}`, "", "If-Match", strconv.Quote(read))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var row service.Profile
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &row))
	assert.Equal(t, []string{"pager"}, row.Tags)
	assert.Equal(t, map[string]float64{"person": 1.5}, row.RerankBoosts, "keys the patch does not name stay")
	assert.Equal(t, strconv.Quote(row.ETag), rec.Header().Get("ETag"))

	written := e.file(t)
	rec = e.do(t, http.MethodPatch, "/api/v1/profiles/ops", `{"description":"stale"}`, "", "If-Match", strconv.Quote(read))
	require.Equal(t, http.StatusPreconditionFailed, rec.Code, rec.Body.String())
	code, details := profileErr(t, rec)
	assert.Equal(t, "PRECONDITION_FAILED", code)
	assert.Equal(t, row.ETag, details["etag"])
	assert.Equal(t, strconv.Quote(row.ETag), rec.Header().Get("ETag"))
	assert.Equal(t, written, e.file(t))

	rec = e.do(t, http.MethodPatch, "/api/v1/profiles/nope", `{"description":"x"}`, "")
	assert.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
}

// Two edits sent with the same version: one applies, the other is 412.
func TestPatchProfileConcurrentEditsOne412(t *testing.T) {
	e := newProfileWriteEnv(t, RouterConfig{})
	read := strconv.Quote(e.rowETag(t, "ops", ""))
	codes := make([]int, 2)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = e.do(t, http.MethodPatch, "/api/v1/profiles/ops", `{"description":"edit `+strconv.Itoa(i)+`"}`, "", "If-Match", read).Code
		}()
	}
	wg.Wait()
	slices.Sort(codes)
	assert.Equal(t, []int{http.StatusOK, http.StatusPreconditionFailed}, codes)
}

// DELETE holds the confirm step: without If-Match it is 428 carrying
// the confirm token and deletes nothing; "*" is no confirm; a stale
// token is 412; the token deletes (204).
func TestDeleteProfileConfirmStep(t *testing.T) {
	e := newProfileWriteEnv(t, RouterConfig{})
	before := e.file(t)
	for _, h := range [][]string{nil, {"If-Match", "*"}} {
		rec := e.do(t, http.MethodDelete, "/api/v1/profiles/home", "", "", h...)
		require.Equal(t, http.StatusPreconditionRequired, rec.Code, rec.Body.String())
		code, details := profileErr(t, rec)
		assert.Equal(t, "CONFIRM_REQUIRED", code)
		assert.Equal(t, e.rowETag(t, "home", ""), details["confirm_token"])
		assert.Equal(t, before, e.file(t), "the first call deletes nothing")
	}
	token := e.rowETag(t, "home", "")

	rec := e.do(t, http.MethodDelete, "/api/v1/profiles/home", "", "", "If-Match", `"0123456789abcdef0123456789abcdef"`)
	require.Equal(t, http.StatusPreconditionFailed, rec.Code, rec.Body.String())
	assert.Equal(t, before, e.file(t))

	rec = e.do(t, http.MethodDelete, "/api/v1/profiles/home", "", "", "If-Match", strconv.Quote(token))
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	assert.Empty(t, rec.Body.String())
	assert.NotContains(t, e.file(t), "home")

	rec = e.do(t, http.MethodDelete, "/api/v1/profiles/home", "", "", "If-Match", strconv.Quote(token))
	assert.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
}

// A reload the instance refuses is 409 RELOAD_REFUSED, the file
// restored byte for byte.
func TestProfileWriteReloadRefused(t *testing.T) {
	e := newProfileWriteEnv(t, RouterConfig{})
	before := e.file(t)
	e.refuse = true
	for _, rec := range []*httptest.ResponseRecorder{
		e.do(t, http.MethodPost, "/api/v1/profiles", `{"name":"growth"}`, ""),
		e.do(t, http.MethodPatch, "/api/v1/profiles/ops", `{"default":true}`, ""),
	} {
		require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
		code, _ := profileErr(t, rec)
		assert.Equal(t, "RELOAD_REFUSED", code)
		assert.Equal(t, before, e.file(t))
	}
}

// A config the process cannot write is 503 CONFIG_NOT_WRITABLE, file
// unchanged, the path never in the answer.
func TestProfileWriteConfigNotWritable(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs POSIX permissions enforced on the test user")
	}
	e := newProfileWriteEnv(t, RouterConfig{})
	before := e.file(t)
	dir := filepath.Dir(e.path)
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	rec := e.do(t, http.MethodPost, "/api/v1/profiles", `{"name":"growth"}`, "")
	require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
	code, _ := profileErr(t, rec)
	assert.Equal(t, "CONFIG_NOT_WRITABLE", code)
	assert.NotContains(t, rec.Body.String(), dir)
	assert.Equal(t, before, e.file(t))
}

// An instance holding its config fixed (no profile writer) refuses
// every write with 503.
func TestProfileWriteFixedConfig(t *testing.T) {
	bundle := newTestServerBundle(t)
	defer bundle.Close()
	router := NewRouterWithConfig(bundle.svc, RouterConfig{})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/profiles", strings.NewReader(`{"name":"growth"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
	code, _ := profileErr(t, rec)
	assert.Equal(t, "CONFIG_NOT_WRITABLE", code)
}

// profileWriteRoutes are the three write routes with a body each
// accepts.
var profileWriteRoutes = []struct{ method, path, body string }{
	{http.MethodPost, "/api/v1/profiles", `{"name":"growth"}`},
	{http.MethodPatch, "/api/v1/profiles/ops", `{"description":"x"}`},
	{http.MethodDelete, "/api/v1/profiles/home", ""},
}

// Every write route needs admin:profiles: the owner holding every other
// scope gets 403 INSUFFICIENT_SCOPE naming it, and nothing is written.
func TestProfileWriteRoutesNeedAdminProfiles(t *testing.T) {
	all := authn.ScopesForRoles([]string{authn.RoleAdmin})
	require.Contains(t, all, authn.ScopeAdminProfiles)
	without := slices.DeleteFunc(slices.Clone(all), func(s authn.Scope) bool { return s == authn.ScopeAdminProfiles })
	e := newProfileWriteEnv(t, RouterConfig{
		Auth: authtest.Fixed(&authn.Principal{ID: storage.OwnerPrincipal, Kind: storage.PrincipalKindOwner, Scopes: without}),
	})
	before := e.file(t)
	for _, rt := range profileWriteRoutes {
		rec := e.do(t, rt.method, rt.path, rt.body, "any")
		require.Equal(t, http.StatusForbidden, rec.Code, "%s %s: %s", rt.method, rt.path, rec.Body.String())
		code, details := profileErr(t, rec)
		assert.Equal(t, CodeInsufficientScope, code)
		assert.Equal(t, string(authn.ScopeAdminProfiles), details["required_scope"])
	}
	assert.Equal(t, before, e.file(t))
}

// A principal other than the owner never writes a profile, even holding
// admin:profiles: 403 NOT_SHARED on every write route, nothing written.
func TestProfileWriteRoutesOwnerOnly(t *testing.T) {
	e := newProfileWriteEnv(t, RouterConfig{
		Auth: authtest.Fixed(&authn.Principal{ID: "colleague", Kind: storage.PrincipalKindPerson,
			Roles: []string{authn.RoleAdmin}, Scopes: authn.ScopesForRoles([]string{authn.RoleAdmin})}),
	})
	before := e.file(t)
	for _, rt := range profileWriteRoutes {
		rec := e.do(t, rt.method, rt.path, rt.body, "any", "If-Match", `"x"`)
		require.Equal(t, http.StatusForbidden, rec.Code, "%s %s: %s", rt.method, rt.path, rec.Body.String())
		code, _ := profileErr(t, rec)
		assert.Equal(t, CodeNotShared, code)
	}
	assert.Equal(t, before, e.file(t))
}
