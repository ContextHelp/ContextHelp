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

// suggestModelOf is the model a POST suggest answer names.
func suggestModelOf(t *testing.T, body []byte) string {
	t.Helper()
	var out struct {
		Model *string `json:"model"`
	}
	require.NoError(t, json.Unmarshal(body, &out), "%s", body)
	require.NotNil(t, out.Model, "POST answer names the model: %s", body)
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
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table'`)
	require.NoError(t, err)
	var tables []string
	for rows.Next() {
		var name string
		require.NoError(t, rows.Scan(&name))
		tables = append(tables, name)
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())
	require.NotEmpty(t, tables)
	var hits []string
	for _, table := range tables {
		rs, err := db.Query(`SELECT * FROM "` + table + `"`)
		if err != nil {
			continue // virtual-table shadows that refuse a plain read
		}
		cols, err := rs.Columns()
		require.NoError(t, err)
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		for rs.Next() {
			require.NoError(t, rs.Scan(ptrs...))
			for _, v := range vals {
				var s string
				switch x := v.(type) {
				case string:
					s = x
				case []byte:
					s = string(x)
				}
				if strings.Contains(s, needle) {
					hits = append(hits, table)
				}
			}
		}
		require.NoError(t, rs.Close())
	}
	return hits
}
