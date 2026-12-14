package http

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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

type suggestEnv struct {
	ts  *httptest.Server
	drv storage.StorageDriver
	svc *service.Service
}

// newSuggestEnv serves a private instance whose store holds tags go (2
// objects) and rust (1) and the entity person/rob-pike.
func newSuggestEnv(t *testing.T) suggestEnv {
	t.Helper()
	drv := storageutil.NewTestDriver(t)
	svc := service.New(drv, jobs.NewQueue(drv.Jobs()), builtins.Registry(), search.NewEngine(drv), "", nil)
	ctx := context.Background()
	now := time.Now().UTC()
	for id, tags := range map[string][]string{"s1": {"go", "rust"}, "s2": {"go"}} {
		ts := make([]storage.Tag, len(tags))
		for i, l := range tags {
			ts[i] = storage.Tag{Label: l, Source: "user"}
		}
		require.NoError(t, drv.Objects().Create(ctx, &storage.KnowledgeObject{
			ID: id, Type: "note", RawContent: "seed " + id, ContentHash: "sha256:" + id, Tags: ts,
			CreatedAt: now, UpdatedAt: now,
		}))
	}
	require.NoError(t, drv.Entities().Upsert(ctx, &storage.Entity{
		Slug: "person/rob-pike", Title: "Rob Pike", Namespace: "person", CreatedAt: now, UpdatedAt: now,
	}))
	ts := httptest.NewServer(NewRouter(svc, false, nil))
	t.Cleanup(ts.Close)
	return suggestEnv{ts: ts, drv: drv, svc: svc}
}

func (e suggestEnv) do(t *testing.T, method, path string, body any) (int, []byte) {
	t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		require.NoError(t, err)
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, e.ts.URL+path, rd)
	require.NoError(t, err)
	if rd != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, out
}

func decodeSuggestions(t *testing.T, body []byte) []service.Suggestion {
	t.Helper()
	var out struct {
		Data []service.Suggestion `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &out), "%s", body)
	require.NotNil(t, out.Data, "data must be an array, not null: %s", body)
	return out.Data
}

func assertErrorCode(t *testing.T, wantStatus int, wantCode string, status int, body []byte) {
	t.Helper()
	require.Equal(t, wantStatus, status, "%s", body)
	var env ErrorEnvelope
	require.NoError(t, json.Unmarshal(body, &env), "%s", body)
	assert.Equal(t, wantCode, env.Error.Code, "%s", body)
}

func TestSuggestTagsPostRanksExistingFirst(t *testing.T) {
	env := newSuggestEnv(t)
	code, body := env.do(t, http.MethodPost, "/api/v1/suggest/tags", map[string]any{
		"content": "Go and Rust compared, with Go first.", "title": "Go vs Rust",
		"url": "https://example.com/post", "limit": 5,
	})
	require.Equal(t, http.StatusOK, code, "%s", body)
	rows := decodeSuggestions(t, body)
	require.Len(t, rows, 2)
	assert.Equal(t, "go", rows[0].Value)
	assert.Equal(t, 2, rows[0].Count)
	assert.Equal(t, "rust", rows[1].Value)
	for _, r := range rows {
		assert.Equal(t, "tag", r.Kind)
		assert.True(t, r.Existing)
	}
	var raw struct {
		Data []map[string]json.RawMessage `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &raw))
	assert.ElementsMatch(t, []string{"value", "kind", "existing", "score", "count"}, keysOf(raw.Data[0]))
}

func TestSuggestWithoutProviderIsMatchOnlyNotError(t *testing.T) {
	env := newSuggestEnv(t)
	for _, kind := range []string{"tags", "mentions"} {
		code, body := env.do(t, http.MethodPost, "/api/v1/suggest/"+kind, map[string]any{"content": "nothing stored is named here"})
		require.Equal(t, http.StatusOK, code, "%s", body)
		assert.JSONEq(t, `{"data":[],"model":"none","embedding":"none"}`, string(body))
	}
}

func TestSuggestMentionsPostAndGet(t *testing.T) {
	env := newSuggestEnv(t)
	code, body := env.do(t, http.MethodPost, "/api/v1/suggest/mentions", map[string]any{"content": "An interview with Rob Pike."})
	require.Equal(t, http.StatusOK, code, "%s", body)
	rows := decodeSuggestions(t, body)
	require.Len(t, rows, 1)
	assert.Equal(t, service.Suggestion{Value: "@person.rob-pike", Kind: "mention", Existing: true, Score: rows[0].Score}, rows[0])

	code, body = env.do(t, http.MethodGet, "/api/v1/suggest/mentions?q=%40person.ro", nil)
	require.Equal(t, http.StatusOK, code, "%s", body)
	assert.Equal(t, "@person.rob-pike", decodeSuggestions(t, body)[0].Value)
}

func TestSuggestTagsGetPrefix(t *testing.T) {
	env := newSuggestEnv(t)
	code, body := env.do(t, http.MethodGet, "/api/v1/suggest/tags?q=G&limit=3", nil)
	require.Equal(t, http.StatusOK, code, "%s", body)
	rows := decodeSuggestions(t, body)
	require.Len(t, rows, 1)
	assert.Equal(t, "go", rows[0].Value)
	assert.Equal(t, 2, rows[0].Count)
}

func TestSuggestGetRejectsBadParams(t *testing.T) {
	env := newSuggestEnv(t)
	for _, tc := range []struct{ query, param string }{
		{"", "q"},
		{"q=", "q"},
		{"q=%20%20", "q"},
		{"q=go&limit=0", "limit"},
		{"q=go&limit=51", "limit"},
		{"q=go&q=ru", "q"},
		{"q=go&content=x", "content"},
		{"q=go&profile=nope", "profile"},
	} {
		for _, kind := range []string{"tags", "mentions"} {
			code, body := env.do(t, http.MethodGet, "/api/v1/suggest/"+kind+"?"+tc.query, nil)
			assertErrorCode(t, http.StatusBadRequest, CodeInvalidParam, code, body)
			var env ErrorEnvelope
			require.NoError(t, json.Unmarshal(body, &env))
			assert.Equal(t, tc.param, env.Error.Details["param"], "%s ?%s: %s", kind, tc.query, body)
		}
	}
}

// ?profile= takes a namespaced name, its ':' raw or percent-encoded,
// and a JSON body takes it verbatim; a name that breaks the profile name
// rule is refused naming the profile param and the rule.
func TestSuggestNamespacedProfile(t *testing.T) {
	env := newSuggestEnv(t)
	env.svc.Cfg.Profile.Profiles = map[string]config.FocusProfile{
		"acme:ml": {Schema: config.ProfileSchema{TopicVocabulary: []string{"golang"}}},
	}
	for _, query := range []string{"q=go&profile=acme:ml", "q=go&profile=acme%3Aml", "q=go&profile=acme%3aml"} {
		code, body := env.do(t, http.MethodGet, "/api/v1/suggest/tags?"+query, nil)
		require.Equal(t, http.StatusOK, code, "?%s: %s", query, body)
		assert.Contains(t, suggestionValues(decodeSuggestions(t, body)), "golang", "?%s", query)
	}
	code, body := env.do(t, http.MethodPost, "/api/v1/suggest/tags", map[string]any{"content": "go golang", "profile": "acme:ml"})
	require.Equal(t, http.StatusOK, code, "%s", body)
	assert.Contains(t, suggestionValues(decodeSuggestions(t, body)), "golang")

	for _, name := range []string{"acme%3A", "%3Aml", "acme%3A%3Aml", "a:b:c", "acme%2Fml"} {
		code, body := env.do(t, http.MethodGet, "/api/v1/suggest/tags?q=go&profile="+name, nil)
		assertErrorCode(t, http.StatusBadRequest, CodeInvalidParam, code, body)
		var e ErrorEnvelope
		require.NoError(t, json.Unmarshal(body, &e))
		assert.Equal(t, "profile", e.Error.Details["param"], "%s: %s", name, body)
		assert.Contains(t, e.Error.Message, config.ProfileNameRule, "%s", name)
	}
	code, body = env.do(t, http.MethodPost, "/api/v1/suggest/tags", map[string]any{"content": "go", "profile": "acme::ml"})
	assertErrorCode(t, http.StatusBadRequest, "INVALID_REQUEST", code, body)
	assert.Contains(t, string(body), "more than one ':'")
}

func suggestionValues(rows []service.Suggestion) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Value
	}
	return out
}

func TestSuggestPostRejectsBadBodies(t *testing.T) {
	env := newSuggestEnv(t)
	for name, body := range map[string]string{
		"not json":       `{`,
		"unknown field":  `{"content":"x","tags":["go"]}`,
		"nothing":        `{}`,
		"limit too high": `{"content":"x","limit":51}`,
		"bad profile":    `{"content":"x","profile":"nope"}`,
		"trailing data":  `{"content":"x"} {}`,
	} {
		t.Run(name, func(t *testing.T) {
			code, out := env.do(t, http.MethodPost, "/api/v1/suggest/tags", body)
			assertErrorCode(t, http.StatusBadRequest, "INVALID_REQUEST", code, out)
		})
	}
	big := `{"content":"` + strings.Repeat("a", maxSuggestBody) + `"}`
	code, out := env.do(t, http.MethodPost, "/api/v1/suggest/mentions", big)
	assertErrorCode(t, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", code, out)
}

func TestSuggestDoesNotStoreContent(t *testing.T) {
	env := newSuggestEnv(t)
	ctx := context.Background()
	_, objsBefore, err := env.drv.Objects().List(ctx, storage.ObjectFilter{Status: storage.ObjectStatusAll})
	require.NoError(t, err)

	const marker = "zqvxsecretmarker"
	for _, kind := range []string{"tags", "mentions"} {
		code, body := env.do(t, http.MethodPost, "/api/v1/suggest/"+kind, map[string]any{
			"content": "Go notes " + marker, "title": marker, "url": "https://example.com/" + marker,
		})
		require.Equal(t, http.StatusOK, code, "%s", body)
	}
	objs, objsAfter, err := env.drv.Objects().List(ctx, storage.ObjectFilter{Status: storage.ObjectStatusAll})
	require.NoError(t, err)
	assert.Equal(t, objsBefore, objsAfter, "no object")
	for _, o := range objs {
		assert.NotContains(t, o.RawContent, marker)
	}
	_, jobs, err := env.drv.Jobs().List(ctx, storage.JobFilter{})
	require.NoError(t, err)
	assert.Zero(t, jobs, "no job")
}

// Suggestions read (read:objects). A key without it is refused for
// scope; one holding it passes the scope check (the mention routes then
// ask the share policy for the entities capability, as GET /entities
// does).
func TestSuggestScopes(t *testing.T) {
	svc := newScopeTestService(t)
	call := func(scopes []authn.Scope, method, path, body string) (int, string) {
		p := &authn.Principal{ID: "p1", Roles: []string{authn.RoleReader}, Scopes: scopes}
		router := NewRouterWithConfig(svc, RouterConfig{Auth: authtest.Fixed(p)})
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer any")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var env ErrorEnvelope
		_ = json.Unmarshal(rec.Body.Bytes(), &env)
		return rec.Code, env.Error.Code
	}
	scopeDenied := func(scopes []authn.Scope, method, path, body string) bool {
		code, errCode := call(scopes, method, path, body)
		return code == http.StatusForbidden && errCode == "INSUFFICIENT_SCOPE"
	}
	routes := []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/suggest/tags?q=go", ""},
		{http.MethodPost, "/api/v1/suggest/tags", `{"content":"go"}`},
		{http.MethodGet, "/api/v1/suggest/mentions?q=go", ""},
		{http.MethodPost, "/api/v1/suggest/mentions", `{"content":"go"}`},
	}
	for _, rt := range routes {
		assert.True(t, scopeDenied([]authn.Scope{authn.ScopeReadSystem}, rt.method, rt.path, rt.body),
			"%s %s without its scope", rt.method, rt.path)
	}
	for _, rt := range routes {
		assert.False(t, scopeDenied([]authn.Scope{authn.ScopeReadObjects}, rt.method, rt.path, rt.body),
			"%s %s with read:objects", rt.method, rt.path)
	}
	for _, rt := range routes[:2] {
		code, _ := call([]authn.Scope{authn.ScopeReadObjects}, rt.method, rt.path, rt.body)
		assert.Equal(t, http.StatusOK, code, "%s %s: a restricted reader gets tag suggestions", rt.method, rt.path)
	}
}
