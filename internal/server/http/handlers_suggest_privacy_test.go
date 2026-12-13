package http

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/auth/authtest"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
)

// echoLLM proposes a tag and a mention, or fails quoting its prompt.
type echoLLM struct {
	mu      sync.Mutex
	fail    bool
	prompts []string
}

func (l *echoLLM) Generate(_ context.Context, prompt string) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prompts = append(l.prompts, prompt)
	if l.fail {
		return "", fmt.Errorf("upstream 400: %s", prompt)
	}
	return "go, @person.new-face", nil
}

func (l *echoLLM) Name() string { return "echo-test" }

// suggestModelOf is the model a suggest answer names.
func suggestModelOf(t *testing.T, body []byte) string {
	t.Helper()
	var out struct {
		Model *string `json:"model"`
	}
	require.NoError(t, json.Unmarshal(body, &out), "%s", body)
	require.NotNil(t, out.Model, "answer names the model: %s", body)
	return *out.Model
}

func TestSuggestPostDisclosesModel(t *testing.T) {
	env := newSuggestEnv(t)
	draft := map[string]any{"content": strings.Repeat("Go and Rust compared at length, with Go first and Rust after. ", 3)}
	for _, kind := range []string{"tags", "mentions"} {
		code, body := env.do(t, http.MethodPost, "/api/v1/suggest/"+kind, draft)
		require.Equal(t, http.StatusOK, code, "%s", body)
		assert.Equal(t, "none", suggestModelOf(t, body), kind)
	}

	service.WithSuggestModel(&echoLLM{}, false)(env.svc)
	for _, kind := range []string{"tags", "mentions"} {
		code, body := env.do(t, http.MethodPost, "/api/v1/suggest/"+kind, draft)
		require.Equal(t, http.StatusOK, code, "%s", body)
		assert.Equal(t, "local", suggestModelOf(t, body), kind)
	}

	service.WithSuggestModel(&echoLLM{}, true)(env.svc)
	code, body := env.do(t, http.MethodPost, "/api/v1/suggest/tags", draft)
	require.Equal(t, http.StatusOK, code, "%s", body)
	assert.Equal(t, "none", suggestModelOf(t, body), "hosted without allow_hosted is not asked")
}

// Feedback travels on the capture body: there is no feedback route.
func TestSuggestFeedbackRouteIsGone(t *testing.T) {
	env := newSuggestEnv(t)
	code, _ := env.do(t, http.MethodPost, "/api/v1/suggest/feedback", map[string]any{"value": "go", "kind": "tag", "accepted": true})
	assert.Contains(t, []int{http.StatusNotFound, http.StatusMethodNotAllowed}, code)
}

// The typed #/@ token of GET /suggest/* stays out of the receipt's
// operation digest; other params, and q on other routes, stay in.
func TestSuggestQueryLeftOutOfDigest(t *testing.T) {
	for _, route := range []string{"GET /suggest/tags", "GET /suggest/mentions"} {
		r := httptest.NewRequest(http.MethodGet, "/api/v1"+strings.TrimPrefix(route, "GET ")+"?q=secr&limit=5", nil)
		op := operationFor(r, route, sharing.Viewer{})
		assert.NotContains(t, op.Params, "query.q", route)
		assert.Equal(t, []string{"5"}, op.Params["query.limit"], route)
	}
	r := httptest.NewRequest(http.MethodGet, "/api/v1/search?q=secr", nil)
	op := operationFor(r, "GET /search", sharing.Viewer{})
	assert.Equal(t, []string{"secr"}, op.Params["query.q"], "other routes keep q")
}

// Nothing of a POST suggest body reaches the logs (Debug included) or
// any table: not with a working model, not with one that fails quoting
// its prompt.
func TestSuggestPostLeavesNoTrace(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	const canary = "zqvxcanary42"
	for _, fail := range []bool{false, true} {
		env := newSuggestEnv(t)
		llm := &echoLLM{fail: fail}
		service.WithSuggestModel(llm, false)(env.svc)
		for _, kind := range []string{"tags", "mentions"} {
			code, body := env.do(t, http.MethodPost, "/api/v1/suggest/"+kind, map[string]any{
				"content": strings.Repeat("Go notes, long enough for both steps to ask the model. ", 3) + canary,
				"title":   canary, "url": "https://example.com/" + canary,
			})
			require.Equal(t, http.StatusOK, code, "%s", body)
		}
		require.NotEmpty(t, llm.prompts, "the model was asked")
		db := env.drv.(interface{ DB() *sql.DB }).DB()
		assert.Empty(t, tablesHolding(t, db, canary), "fail=%v: canary stored", fail)
	}
	assert.NotContains(t, buf.String(), canary, "canary logged")
}

// tablesHolding lists the tables with a text value containing needle.
func tablesHolding(t *testing.T, db *sql.DB, needle string) []string {
	t.Helper()
	tables := sqliteTables(t, db)
	require.NotEmpty(t, tables)
	var hits []string
	for _, table := range tables {
		if tableHolds(t, db, table, needle) {
			hits = append(hits, table)
		}
	}
	return hits
}

func sqliteTables(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table'`)
	require.NoError(t, err)
	defer rows.Close()
	var tables []string
	for rows.Next() {
		var name string
		require.NoError(t, rows.Scan(&name))
		tables = append(tables, name)
	}
	require.NoError(t, rows.Err())
	return tables
}

// tableHolds reports whether a text value of table contains needle.
// Virtual-table shadows that refuse a plain read hold nothing.
func tableHolds(t *testing.T, db *sql.DB, table, needle string) bool {
	t.Helper()
	rows, err := db.Query(`SELECT * FROM "` + table + `"`)
	if err != nil {
		return false
	}
	defer rows.Close()
	cols, err := rows.Columns()
	require.NoError(t, err)
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	found := false
	for rows.Next() {
		require.NoError(t, rows.Scan(ptrs...))
		for _, v := range vals {
			switch x := v.(type) {
			case string:
				found = found || strings.Contains(x, needle)
			case []byte:
				found = found || strings.Contains(string(x), needle)
			}
		}
	}
	require.NoError(t, rows.Err())
	return found
}

// GET /suggest/* names the model a POST from the same caller would send
// its draft to, so the client can disclose it before sending any draft.
// The GET itself never asks the model.
func TestSuggestGetNamesDraftModel(t *testing.T) {
	env := newSuggestEnv(t)
	gets := []string{"/api/v1/suggest/tags?q=go", "/api/v1/suggest/mentions?q=%40person.ro"}
	expect := func(want, why string) {
		t.Helper()
		for _, path := range gets {
			code, body := env.do(t, http.MethodGet, path, nil)
			require.Equal(t, http.StatusOK, code, "%s", body)
			assert.Equal(t, want, suggestModelOf(t, body), "%s: %s", path, why)
		}
	}
	expect("none", "no model")

	llm := &echoLLM{}
	service.WithSuggestModel(llm, false)(env.svc)
	expect("local", "owner, local model")

	service.WithSuggestModel(llm, true)(env.svc)
	expect("none", "hosted without allow_hosted")
	env.svc.Cfg.Providers.Suggest.AllowHosted = true
	expect("hosted", "hosted with allow_hosted")

	assert.Empty(t, llm.prompts, "GET asked the model")
}

// A restricted reader's drafts never reach the model: its GET says
// none even when the owner's would say local. (Mentions need the
// entities capability shared, so tags stand for both.)
func TestSuggestGetNamesNoModelForRestricted(t *testing.T) {
	svc := newScopeTestService(t)
	llm := &echoLLM{}
	service.WithSuggestModel(llm, false)(svc)
	p := &authn.Principal{ID: "p1", Roles: []string{authn.RoleReader}, Scopes: []authn.Scope{authn.ScopeReadObjects}}
	router := NewRouterWithConfig(svc, RouterConfig{Auth: authtest.Fixed(p)})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/suggest/tags?q=go", nil)
	req.Header.Set("Authorization", "Bearer any")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, "%s", rec.Body)
	assert.Equal(t, "none", suggestModelOf(t, rec.Body.Bytes()))
	assert.Empty(t, llm.prompts)
}

// suggestEmbeddingOf is the embedder kind a suggest answer names.
func suggestEmbeddingOf(t *testing.T, body []byte) string {
	t.Helper()
	var out struct {
		Embedding *string `json:"embedding"`
	}
	require.NoError(t, json.Unmarshal(body, &out), "%s", body)
	require.NotNil(t, out.Embedding, "answer names the embedder: %s", body)
	return *out.Embedding
}

// GET and POST /suggest/* name, beside the model, the embedder related
// and seen-before would use on a draft from the caller; a hosted one
// only with allow_hosted. Neither call embeds anything.
func TestSuggestNamesDraftEmbedding(t *testing.T) {
	env := newSuggestEnv(t)
	draft := map[string]any{"content": strings.Repeat("Go and Rust compared at length, with Go first and Rust after. ", 3)}
	type call struct {
		method, path string
		body         any
	}
	calls := []call{
		{http.MethodGet, "/api/v1/suggest/tags?q=go", nil},
		{http.MethodGet, "/api/v1/suggest/mentions?q=%40person.ro", nil},
		{http.MethodPost, "/api/v1/suggest/tags", draft},
		{http.MethodPost, "/api/v1/suggest/mentions", draft},
	}
	expect := func(want, why string) {
		t.Helper()
		for _, c := range calls {
			code, body := env.do(t, c.method, c.path, c.body)
			require.Equal(t, http.StatusOK, code, "%s", body)
			assert.Equal(t, want, suggestEmbeddingOf(t, body), "%s %s: %s", c.method, c.path, why)
		}
	}
	expect("none", "no embedder")

	ok, hosted := true, false
	asked := 0
	service.WithSuggestEmbedder(func(context.Context) (bool, bool) { asked++; return ok, hosted })(env.svc)
	expect("local", "owner, local embedder")

	hosted = true
	expect("none", "hosted without allow_hosted")
	env.svc.Cfg.Providers.Suggest.AllowHosted = true
	expect("hosted", "hosted with allow_hosted")

	ok = false
	expect("none", "no usable embedder")
	assert.Positive(t, asked)
}

// A restricted reader's drafts are embedded for nobody: its GET says
// none even when the owner's would say local.
func TestSuggestGetNamesNoEmbeddingForRestricted(t *testing.T) {
	svc := newScopeTestService(t)
	service.WithSuggestEmbedder(func(context.Context) (bool, bool) { return true, false })(svc)
	p := &authn.Principal{ID: "p1", Roles: []string{authn.RoleReader}, Scopes: []authn.Scope{authn.ScopeReadObjects}}
	router := NewRouterWithConfig(svc, RouterConfig{Auth: authtest.Fixed(p)})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/suggest/tags?q=go", nil)
	req.Header.Set("Authorization", "Bearer any")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, "%s", rec.Body)
	assert.Equal(t, "none", suggestEmbeddingOf(t, rec.Body.Bytes()))
}
