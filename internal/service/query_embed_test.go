package service_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/embeddings"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/service/servicetest"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// embedded is the input of each embed request so far.
func embedded(t *testing.T, log *servicetest.EmbedLog) []string {
	t.Helper()
	bodies := log.Bodies()
	out := make([]string, len(bodies))
	for i, b := range bodies {
		var req struct {
			Input string `json:"input"`
		}
		require.NoError(t, json.Unmarshal([]byte(b), &req))
		out[i] = req.Input
	}
	return out
}

// useModel makes a model named name, served like the fixture's, the default.
func useModel(ctx context.Context, t *testing.T, f *servicetest.HybridFixture, name string) *servicetest.EmbedLog {
	t.Helper()
	srv, _, log := servicetest.FakeOllamaLog(t)
	models, err := registry.ForDriver(f.Drv)
	require.NoError(t, err)
	m := registry.Model{
		ModelID: "asked@1", Provider: "ollama", Dimension: len(servicetest.QueryVector),
		ConfigJSON: `{"backend":"ollama","model":"` + name + `","endpoint":"` + srv.URL + `"}`,
	}
	require.NoError(t, models.Register(ctx, m, true))
	require.NoError(t, f.Drv.Embeddings().EnsureIndex(ctx, embeddings.SpecFor(m)))
	return log
}

// A search embeds the question whole, behind the prefix, for a model known
// to ask for it; any other model is sent the content words, as before.
func TestSearchEmbedsTheQuestionAsItsModelExpects(t *testing.T) {
	const question = "What is the term of the lease in my AI file?"
	const qwen = "Instruct: Given a web search query, retrieve relevant passages that answer the query\nQuery:"
	cases := []struct{ model, sent string }{
		{"qwen3-embedding", qwen + question},
		{"qwen3-embedding:0.6b", qwen + question},
		{"snowflake-arctic-embed2", "term lease file"},
		{"nomic-embed-text", "term lease file"},
		{"fixture-embed", "term lease file"},
	}
	for _, c := range cases {
		t.Run(c.model, func(t *testing.T) {
			ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
			f := servicetest.NewHybridFixture(t, storageutil.NewTestDriver(t), false)
			log := useModel(ctx, t, f, c.model)
			for _, mode := range []string{service.FindModeVector, service.FindModeHybrid} {
				_, err := f.Svc.Find(ctx, service.FindRequest{Query: question, Mode: mode}, f.Sem)
				require.NoError(t, err)
			}
			assert.Equal(t, []string{c.sent, c.sent}, embedded(t, log))
		})
	}
}

// A draft is a document looked up by its likeness, not a question: it is
// embedded without the question prefix.
func TestRelatedToDraftEmbedsNoQuestionPrefix(t *testing.T) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	f := servicetest.NewHybridFixture(t, storageutil.NewTestDriver(t), false)
	log := useModel(ctx, t, f, "qwen3-embedding")
	service.WithSuggestEmbedder(func(context.Context) (bool, bool) { return true, false })(f.Svc)

	_, err := f.Svc.RelatedToDraft(ctx, service.RelatedRequest{
		URL: "https://example.test/a", Title: "Lease", Content: "Term of the lease",
	}, f.Sem)
	require.NoError(t, err)
	assert.Equal(t, []string{"Lease\n\nTerm of the lease"}, embedded(t, log))
}

// Stored content is embedded through the model's provider, which adds no
// prefix whatever the model.
func TestStoredContentTakesNoQueryPrefix(t *testing.T) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	f := servicetest.NewHybridFixture(t, storageutil.NewTestDriver(t), false)
	log := useModel(ctx, t, f, "qwen3-embedding")

	p := f.Sem.Embedder(ctx)
	require.NotNil(t, p)
	_, err := p.Embed(ctx, "The term of the lease.")
	require.NoError(t, err)
	assert.Equal(t, []string{"The term of the lease."}, embedded(t, log))
}
