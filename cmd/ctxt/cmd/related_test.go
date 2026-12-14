package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

const relatedPageURL = "https://example.com/articles/orbital"

// countingTransport answers every request with a 500 and counts them:
// the embedder stand-in, so a call is visible and nothing leaves the
// process.
type countingTransport struct{ calls atomic.Int32 }

func (c *countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c.calls.Add(1)
	return &http.Response{StatusCode: http.StatusInternalServerError, Body: io.NopCloser(strings.NewReader("{}")),
		Header: http.Header{}, Request: r}, nil
}

// relatedFixture is a suggest fixture whose instance also has a default
// embedding model behind a counting transport, judged hosted, which the
// operator allows. Two notes share the page URL; one mentions an entity
// and carries the owner's stance.
type relatedFixture struct {
	*suggestFixture
	embeds *countingTransport
}

func newRelatedCmdFixture(t *testing.T, opts ...dpkmstest.Option) *relatedFixture {
	t.Helper()
	embeds := &countingTransport{}
	f := newSuggestFixture(t, append([]dpkmstest.Option{dpkmstest.WithEmbeddingHTTPClient(&http.Client{Transport: embeds})}, opts...)...)
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	m := registry.Model{
		ModelID: "related-embed", Provider: "ollama", Dimension: 8,
		ConfigJSON: `{"backend":"ollama","model":"related-embed","endpoint":"http://127.0.0.1:11434"}`,
	}
	require.NoError(t, registry.New(sqliteDB(t, f.testDB).DB()).Register(ctx, m, true))
	require.NoError(t, f.Driver.Embeddings().EnsureIndex(ctx, embeddings.SpecFor(m)))
	service.WithSuggestEmbedder(func(context.Context) (bool, bool) { return true, true })(f.Server.Stack.Service)

	at := time.Date(2026, 11, 3, 8, 0, 0, 0, time.UTC)
	for i, id := range []string{"page-a", "page-b"} {
		o := &storage.KnowledgeObject{
			ID: id, Type: "note", Status: storage.ObjectStatusActive, Source: relatedPageURL, ContentHash: "sha256:" + id,
			RawContent: "page " + id, Metadata: map[string]any{"title": "Capture " + id},
			CreatedAt: at.Add(time.Duration(i) * time.Hour), UpdatedAt: at.Add(time.Duration(i) * time.Hour),
		}
		require.NoError(t, f.Driver.Objects().Create(ctx, o))
	}
	require.NoError(t, f.Driver.Edges().Create(ctx, &storage.Edge{
		ID: "ada-orb-1", FromType: "object", FromID: "orb-1", ToType: "entity", ToID: "ctxt://entity/person/ada",
		EdgeType: storage.EdgeTypeMentions, Weight: 1, CreatedAt: at,
	}))
	_, err := f.Driver.Objects().SetStance(ctx, "page-b", storage.StanceUpdate{
		Next: storage.StancePtr(storage.StanceAgree), By: storage.OwnerPrincipal, At: at,
	})
	require.NoError(t, err)
	return &relatedFixture{suggestFixture: f, embeds: embeds}
}

// related --draft without --allow-hosted carries no_hosted_embedding:
// the hosted embedder the operator allows gets no call, stderr says
// why, and no other request is made. The answer is the served body.
func TestRelatedCmd_DraftRefusesHostedByDefault(t *testing.T) {
	f := newRelatedCmdFixture(t)
	content := tempText(t, "draft.txt", suggestDraftText)
	out, stderr, err := f.execIO(t, "", "--offline", "related", "--draft", "--url", relatedPageURL,
		"--content-file", content, "--mention", "@person.ada", "--format", "json")
	require.NoError(t, err, out+stderr)
	ex := f.tr.Exchanges()
	require.Len(t, ex, 1, "%v", ex)
	assert.Equal(t, http.MethodPost, ex[0].Method)
	assert.Equal(t, "/api/v1/related", ex[0].Path)
	body := bodyFields(t, ex[0].Body)
	assert.Equal(t, true, body["no_hosted_embedding"])
	assert.Equal(t, suggestDraftText, body["content"])
	assert.Equal(t, []any{"@person.ada"}, body["mentions"])
	assert.Zero(t, f.embeds.calls.Load(), "the hosted embedder was called")
	assert.Zero(t, f.model.calls.Load())

	var res struct {
		Data       []map[string]any `json:"data"`
		SeenBefore map[string]any   `json:"seen_before"`
		Embedding  string           `json:"embedding"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &res), out)
	require.Len(t, res.Data, 3)
	assert.Equal(t, "page-b", res.Data[0]["object_id"])
	assert.Equal(t, "agree", res.Data[0]["stance"])
	assert.Equal(t, service.RelatedSharedMention, res.Data[2]["reason"])
	assert.Equal(t, "hosted", res.Embedding)
	assert.Contains(t, strings.Split(strings.TrimSpace(stderr), "\n"), hostedRefusedLine)
}

// With --allow-hosted the field is left out; the disclosure call (fixed
// prefix) goes first, then the draft, and the embedder is called.
func TestRelatedCmd_AllowHostedDisclosesThenSends(t *testing.T) {
	f := newRelatedCmdFixture(t)
	out, stderr, err := f.execIO(t, suggestDraftText, "--offline", "related", "--draft", "--url", relatedPageURL,
		"--stdin", "--allow-hosted")
	require.NoError(t, err, out+stderr)
	ex := f.tr.Exchanges()
	require.Len(t, ex, 2, "%v", ex)
	assert.Equal(t, "/api/v1/suggest/tags", ex[0].Path)
	assert.Equal(t, "q="+disclosureQ, ex[0].Query)
	assert.Equal(t, "/api/v1/related", ex[1].Path)
	assert.NotContains(t, bodyFields(t, ex[1].Body), "no_hosted_embedding")
	assert.Equal(t, int32(1), f.embeds.calls.Load(), "the embedder was called once")
	assert.Contains(t, stderr, "embedding: hosted")
	assert.NotContains(t, stderr, "hosted models not allowed")
}

// CLI and REST answer the same body for the owner and for a restricted
// principal; the restricted one carries no stance anywhere, in JSON or
// in text.
func TestRelatedCmd_DraftParityAndNoStanceLeak(t *testing.T) {
	f := newRelatedCmdFixture(t, dpkmstest.WithKeys())
	content := tempText(t, "draft.txt", "short draft")
	draft := map[string]any{"url": relatedPageURL, "content": "short draft", "mentions": []string{"@person.ada"},
		"no_hosted_embedding": true}
	for _, role := range []string{dpkmstest.RoleAdmin, dpkmstest.RoleReader} {
		f.useRole(t, role)
		cli, err := f.exec("--offline", "related", "--draft", "--url", relatedPageURL, "--content-file", content,
			"--mention", "@person.ada", "--format", "json")
		require.NoError(t, err, cli)
		raw, _ := json.Marshal(draft)
		resp := f.Server.Request(t, http.MethodPost, "/api/v1/related", role, bytes.NewReader(raw))
		rest, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, resp.StatusCode, "%s", rest)
		assert.Equal(t, canonicalJSON(t, rest), canonicalJSON(t, []byte(cli)), role)

		text, err := f.exec("--offline", "related", "--draft", "--url", relatedPageURL, "--content-file", content,
			"--mention", "@person.ada")
		require.NoError(t, err, text)
		assert.Contains(t, text, "page-b")
		if role == dpkmstest.RoleReader {
			assert.NotContains(t, cli, "stance")
			assert.NotContains(t, strings.ToLower(text), "stance")
			assert.NotContains(t, text, "agree")
		} else {
			assert.Contains(t, cli, `"stance"`)
			assert.Contains(t, text, "agree")
		}
	}
}

// related <id> lists the objects that share a mention with the object
// (GET /objects/{id}/related) and sends no text anywhere; JSON is the
// served body.
func TestRelatedCmd_ObjectID(t *testing.T) {
	f := newRelatedCmdFixture(t)
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	require.NoError(t, f.Driver.Edges().Create(ctx, &storage.Edge{
		ID: "ada-orb-2", FromType: "object", FromID: "orb-2", ToType: "entity", ToID: "ctxt://entity/person/ada",
		EdgeType: storage.EdgeTypeMentions, Weight: 1, CreatedAt: time.Now(),
	}))
	cli, err := f.exec("--offline", "related", "orb-1", "--format", "json")
	require.NoError(t, err, cli)
	ex := f.tr.Exchanges()
	require.Len(t, ex, 1)
	assert.Equal(t, "/api/v1/objects/orb-1/related", ex[0].Path)
	assert.Empty(t, ex[0].Body)
	resp := f.Server.Request(t, http.MethodGet, "/api/v1/objects/orb-1/related", dpkmstest.RoleAdmin, nil)
	rest, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.NoError(t, err)
	assert.Equal(t, canonicalJSON(t, rest), canonicalJSON(t, []byte(cli)))
	assert.Contains(t, cli, "orb-2")

	text, err := f.exec("--offline", "related", "orb-1", "--limit", "3", "--depth", "1")
	require.NoError(t, err, text)
	assert.Contains(t, text, "orb-2")
	assert.Zero(t, f.embeds.calls.Load()+f.model.calls.Load(), "the id form sends no text to a model")

	_, err = f.exec("related", "no-such-object")
	assert.Equal(t, output.ExitNotFound, ExitCodeFor(err), "%v", err)
}

// --draft and a positional id are exclusive; neither is a usage error;
// draft flags need --draft. A positional "draft" is an object id (the
// draft form is a flag, not a sub-verb).
func TestRelatedCmd_FormsAndNoShadowing(t *testing.T) {
	f := newRelatedCmdFixture(t)
	content := tempText(t, "c.txt", "x")
	for _, args := range [][]string{
		{"related"},
		{"related", "orb-1", "--draft", "--url", relatedPageURL},
		{"related", "orb-1", "--content-file", content},
		{"related", "orb-1", "orb-2"},
		{"related", "--draft", "--url", relatedPageURL, "--depth", "2"},
		{"related", "--draft", "--url", relatedPageURL, "--content", "secret-inline"},
		{"related", "--draft", "--url", relatedPageURL, "--title", "secret-inline"},
	} {
		out, err := f.exec(args...)
		assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v: %v", args, err)
		if err != nil {
			assert.NotContains(t, err.Error()+out, "secret-inline")
		}
	}
	assert.Empty(t, f.tr.Exchanges(), "nothing sent")

	assert.Equal(t, "related", commandPath([]string{"related", "draft"}))
	_, err := f.exec("related", "draft")
	assert.Equal(t, output.ExitNotFound, ExitCodeFor(err), "a positional draft is an object id: %v", err)
	ex := f.tr.Exchanges()
	require.Len(t, ex, 1)
	assert.Equal(t, "/api/v1/objects/draft/related", ex[0].Path)
}
