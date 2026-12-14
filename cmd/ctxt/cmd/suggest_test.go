package cmd

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// suggestDraftText is long enough for the tagger's and the extractor's
// model calls.
const suggestDraftText = "Notes on orbital transfers and the mechanics of short burns. " +
	"Ada Lovelace wrote about the engine; orbital mechanics again, with burns and transfers."

// countingLLM is a hosted model stand-in that counts its calls and
// answers one tag.
type countingLLM struct{ calls atomic.Int32 }

func (l *countingLLM) Generate(context.Context, string) (string, error) {
	l.calls.Add(1)
	return "orbital", nil
}

func (l *countingLLM) Name() string { return "counting-hosted" }

// suggestFixture is an instance holding two tagged notes and an entity,
// whose suggest model is a counting hosted fake the operator allows
// (providers.suggest.allow_hosted), and whose requests are transcribed.
type suggestFixture struct {
	*testDB
	model *countingLLM
	tr    *dpkmstest.Transcript
}

func newSuggestFixture(t *testing.T, opts ...dpkmstest.Option) *suggestFixture {
	t.Helper()
	tr := &dpkmstest.Transcript{}
	db := setupTestDB(t, append([]dpkmstest.Option{dpkmstest.WithTranscript(tr)}, opts...)...)
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	at := time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC)
	for _, id := range []string{"orb-1", "orb-2"} {
		require.NoError(t, db.Driver.Objects().Create(ctx, &storage.KnowledgeObject{
			ID: id, Type: "note", Status: storage.ObjectStatusActive, ContentHash: "sha256:" + id,
			RawContent: "orbital notes", Tags: []storage.Tag{{Label: "orbital"}, {Label: "mechanics"}},
			Metadata: map[string]any{"title": "Orbital " + id}, CreatedAt: at, UpdatedAt: at,
		}))
	}
	require.NoError(t, db.Driver.Entities().Upsert(ctx, &storage.Entity{
		Slug: "person/ada", Title: "Ada Lovelace", Namespace: "person", CreatedAt: at, UpdatedAt: at,
	}))
	svc := db.Server.Stack.Service
	model := &countingLLM{}
	service.WithSuggestModel(model, true)(svc)
	svc.Cfg.Providers.Suggest.AllowHosted = true
	t.Cleanup(func() {
		for _, c := range []string{"tags", "mentions"} {
			if sub, _, err := rootCmd.Find([]string{"suggest", c}); err == nil {
				sub.SetContext(context.Background())
			}
		}
		relatedCmd.SetContext(context.Background())
	})
	return &suggestFixture{testDB: db, model: model, tr: tr}
}

// posts are the transcribed requests to path, in order.
func (f *suggestFixture) requests(method, path string) []dpkmstest.Exchange {
	var out []dpkmstest.Exchange
	for _, e := range f.tr.Exchanges() {
		if e.Method == method && e.Path == path {
			out = append(out, e)
		}
	}
	return out
}

func bodyFields(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m), string(raw))
	return m
}

// The autocomplete form reads the prefix from a file or stdin, never
// argv, and answers the served body under --format json, for the owner
// and for a restricted principal (CLI and REST byte for byte).
func TestSuggestCmd_QueryParity(t *testing.T) {
	f := newSuggestFixture(t, dpkmstest.WithKeys())
	q := tempText(t, "q.txt", "orb\n")
	for _, role := range []string{dpkmstest.RoleAdmin, dpkmstest.RoleReader} {
		f.useRole(t, role)
		for _, kind := range []string{"tags", "mentions"} {
			prefix, file := "orb", q
			if kind == "mentions" {
				prefix, file = "ada", tempText(t, "m.txt", "ada")
			}
			cli, err := f.exec("--offline", "suggest", kind, "--q-file", file, "--format", "json")
			require.NoError(t, err, cli)
			resp := f.Server.Request(t, http.MethodGet, "/api/v1/suggest/"+kind+"?q="+prefix, role, nil)
			rest, err := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, resp.StatusCode, "%s", rest)
			assert.Equal(t, canonicalJSON(t, rest), canonicalJSON(t, []byte(cli)), "%s %s", role, kind)
			if kind == "tags" {
				assert.Contains(t, cli, "orbital")
			}
		}
	}
	assert.Zero(t, f.model.calls.Load(), "a lookup asks no model")

	f.useRole(t, dpkmstest.RoleAdmin)
	out, stderr, err := f.execIO(t, "orb", "--offline", "suggest", "tags", "--q", "-")
	require.NoError(t, err, out+stderr)
	assert.Contains(t, out, "orbital")
}

// A draft without --allow-hosted carries no_hosted_model: true; the
// hosted model the operator allows is never called, the answer says the
// draft went to no model, and stderr says why. No other request is
// made.
func TestSuggestCmd_DraftRefusesHostedByDefault(t *testing.T) {
	f := newSuggestFixture(t)
	for _, kind := range []string{"tags", "mentions"} {
		f.tr.Reset()
		content := tempText(t, "draft.txt", suggestDraftText)
		title := tempText(t, "title.txt", "Orbital mechanics\n")
		out, stderr, err := f.execIO(t, "", "--offline", "suggest", kind, "--draft", "--content-file", content,
			"--title-file", title, "--url", "https://example.com/orbital", "--format", "json")
		require.NoError(t, err, out+stderr)
		ex := f.tr.Exchanges()
		require.Len(t, ex, 1, "one request, the draft: %v", ex)
		assert.Equal(t, http.MethodPost, ex[0].Method)
		assert.Equal(t, "/api/v1/suggest/"+kind, ex[0].Path)
		body := bodyFields(t, ex[0].Body)
		assert.Equal(t, true, body["no_hosted_model"])
		assert.Equal(t, suggestDraftText, body["content"])
		assert.Equal(t, "Orbital mechanics", body["title"])
		assert.Equal(t, "https://example.com/orbital", body["url"])
		assert.Equal(t, "none", bodyFields(t, []byte(out))["model"], kind)
		assert.Contains(t, strings.Split(strings.TrimSpace(stderr), "\n"),
			"hosted models not allowed for this command (pass --allow-hosted)")
	}
	assert.Zero(t, f.model.calls.Load(), "the hosted model was called")
}

// With --allow-hosted the field is left out; before the draft the CLI
// asks GET /suggest/tags with the fixed disclosure prefix (never any of
// the user's text) and prints the model and embedder it would use; then
// the hosted model is called.
func TestSuggestCmd_AllowHostedDisclosesThenSends(t *testing.T) {
	f := newSuggestFixture(t)
	out, stderr, err := f.execIO(t, suggestDraftText, "--offline", "suggest", "tags", "--draft", "--stdin",
		"--url", "https://example.com/orbital", "--allow-hosted")
	require.NoError(t, err, out+stderr)
	ex := f.tr.Exchanges()
	require.Len(t, ex, 2, "%v", ex)
	assert.Equal(t, http.MethodGet, ex[0].Method)
	assert.Equal(t, "/api/v1/suggest/tags", ex[0].Path)
	assert.Equal(t, "q="+disclosureQ, ex[0].Query, "the disclosure call sends the fixed prefix only")
	assert.Equal(t, http.MethodPost, ex[1].Method, "the draft goes after the disclosure")
	assert.NotContains(t, bodyFields(t, ex[1].Body), "no_hosted_model")
	assert.Positive(t, f.model.calls.Load(), "the hosted model was asked")
	assert.Contains(t, stderr, "model: hosted; embedding: none")
	assert.NotContains(t, stderr, "hosted models not allowed")
	assert.Contains(t, out, "orbital")
}

// Exactly one form: a lookup (--q-file / --q -) or a draft (--draft);
// both or neither is a usage error, and nothing is sent.
func TestSuggestCmd_FormsAreExclusive(t *testing.T) {
	f := newSuggestFixture(t)
	q := tempText(t, "q.txt", "orb")
	content := tempText(t, "c.txt", "draft")
	for _, args := range [][]string{
		{"suggest", "tags"},
		{"suggest", "tags", "--q-file", q, "--draft", "--content-file", content},
		{"suggest", "mentions", "--q-file", q, "--content-file", content},
		{"suggest", "tags", "--draft", "--q-file", q},
		{"suggest", "tags", "--q-file", q, "--allow-hosted"},
	} {
		_, err := f.exec(args...)
		assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v: %v", args, err)
	}
	assert.Empty(t, f.tr.Exchanges(), "nothing sent")
}

// Text never rides argv: an inline prefix, title or content is refused
// with the file/stdin hint, the value never echoed, nothing sent.
func TestSuggestCmd_SensitiveFlagsRefuseInline(t *testing.T) {
	f := newSuggestFixture(t)
	for _, args := range [][]string{
		{"suggest", "tags", "--q", "secret-prefix"},
		{"suggest", "tags", "--draft", "--content", "secret-content"},
		{"suggest", "mentions", "--draft", "--title", "secret-title", "--url", "https://example.com/a"},
	} {
		out, err := f.exec(args...)
		require.Error(t, err, "%v", args)
		assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v: %v", args, err)
		assert.NotContains(t, err.Error()+out, "secret-")
		assert.Contains(t, err.Error(), "-file")
	}
	assert.Empty(t, f.tr.Exchanges(), "nothing sent")
}

// A draft read from stdin reaches the request body and nowhere in the
// output of a call the server refuses.
func TestSuggestCmd_DraftNotEchoedOnFailure(t *testing.T) {
	f := newSuggestFixture(t)
	const marker = "DRAFT-MARKER-c41e"
	out, stderr, err := f.execIO(t, "text "+marker, "--offline", "suggest", "tags", "--draft", "--stdin", "--limit", "99")
	require.Error(t, err)
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
	posts := f.requests(http.MethodPost, "/api/v1/suggest/tags")
	require.Len(t, posts, 1)
	assert.Contains(t, string(posts[0].Body), marker)
	assert.NotContains(t, out+stderr+err.Error(), marker)
}

// A server older than no_hosted_model refuses the field as unknown: the
// CLI names it and says what to do, exit 2. Nothing is retried without
// the field.
func TestSuggestCmd_ServerWithoutNoHostedModel(t *testing.T) {
	db := setupTestDB(t)
	var posts atomic.Int32
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"code":"INVALID_REQUEST","message":"invalid JSON body: json: unknown field \"no_hosted_model\""}}`)
	}))
	defer old.Close()
	content := tempText(t, "c.txt", "a draft")
	_, err := db.exec("suggest", "tags", "--draft", "--content-file", content, "--server", old.URL)
	require.Error(t, err)
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
	assert.Contains(t, err.Error(), "server does not accept no_hosted_model; upgrade dpkms or pass --allow-hosted")
	assert.Equal(t, int32(1), posts.Load(), "no retry without the field")
}

// Text output lists the rows; the disclosure goes to stderr.
func TestSuggestCmd_Text(t *testing.T) {
	f := newSuggestFixture(t)
	out, stderr, err := f.execIO(t, suggestDraftText, "--offline", "suggest", "mentions", "--draft", "--stdin")
	require.NoError(t, err, out+stderr)
	assert.Contains(t, out, "@person.ada")
	assert.NotContains(t, out, "model:")
	assert.Contains(t, stderr, "model: none; embedding: none; draft sent to: no model")
}
