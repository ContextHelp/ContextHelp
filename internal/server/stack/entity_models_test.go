package stack

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings"
	"github.com/ideacrafterslabs/ctxt/internal/entitymerge"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

func modelsFor(t *testing.T, llm config.ProviderBackendConfig) (entitymerge.Embedder, entitymerge.Adjudicator, []string) {
	t.Helper()
	cfg := config.ProvidersConfig{LLM: llm}
	m := newEntityModels(storageutil.NewTestDriver(t), &embeddings.Resolver{Config: cfg.Embedding}, providers.NewFactory(cfg, nil))
	return m.EntityModels(context.Background())
}

func TestEntityModelsGateOnLocality(t *testing.T) {
	// A local model serves the verdicts.
	_, adj, notes := modelsFor(t, config.ProviderBackendConfig{Backend: "ollama", Endpoint: "http://127.0.0.1:11435", Model: "m"})
	assert.NotNil(t, adj)
	assert.Empty(t, notes)

	// A hosted model is deferred: no adjudicator, and the note says so.
	_, adj, notes = modelsFor(t, config.ProviderBackendConfig{Backend: "openai", Model: "m"})
	assert.Nil(t, adj, "a hosted model must not see names and passages")
	require.NotEmpty(t, notes)
	joined := strings.Join(notes, " ")
	assert.True(t, strings.Contains(joined, "not local") || strings.Contains(joined, "unavailable"), joined)

	// No model at all, or the stub, leaves every pair pending.
	_, adj, notes = modelsFor(t, config.ProviderBackendConfig{Backend: "stub"})
	assert.Nil(t, adj)
	assert.NotEmpty(t, notes)
}

func TestEntityModelsEmbedderSaysWhyItHasNoModel(t *testing.T) {
	emb, _, _ := modelsFor(t, config.ProviderBackendConfig{Backend: "stub"})
	_, err := emb.Model(context.Background())
	require.Error(t, err, "a fresh instance has no default embedding model")
	assert.Contains(t, err.Error(), "default embedding model")
	_, err = emb.Embed(context.Background(), "x")
	assert.Error(t, err)
}
