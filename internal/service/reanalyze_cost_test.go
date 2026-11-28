package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/providers/providertest"
)

// A re-analysis through a hosted model returns what its calls cost at the
// catalog price, which `upgrade run --budget` charges; through a local
// model it is free.
func TestReanalyzeReturnsLLMCost(t *testing.T) {
	providertest.UseCatalog(t, providertest.Price{Scheme: "openai", Model: "gpt-priced", Input: 2, Output: 8})
	t.Setenv("OPENAI_API_KEY", "test-key")
	e := newRealEnvWith(t, config.ProviderBackendConfig{Backend: "openai", Model: "gpt-priced"})
	id := enrichedObject(t, e)

	before := e.llmCalls()
	_, cost, err := e.svc.ReanalyzeObject(ownerCtx(), id)
	require.NoError(t, err)
	calls := e.llmCalls() - before
	require.Positive(t, calls, "the re-analysis called the model")
	perCall := (fakePromptTokens*2.0 + fakeCompletionTokens*8.0) / 1e6
	assert.InDelta(t, float64(calls)*perCall, cost, 1e-12)

	local := newRealEnv(t)
	_, cost, err = local.svc.ReanalyzeObject(ownerCtx(), enrichedObject(t, local))
	require.NoError(t, err)
	assert.Zero(t, cost)
}

// A re-analysis that fails after its calls still returns their cost: the
// calls were made.
func TestReanalyzeFailedRunReturnsItsCost(t *testing.T) {
	providertest.UseCatalog(t, providertest.Price{Scheme: "openai", Model: "gpt-priced", Input: 2, Output: 8})
	t.Setenv("OPENAI_API_KEY", "test-key")
	e := newRealEnvWith(t, config.ProviderBackendConfig{Backend: "openai", Model: "gpt-priced"})
	id := enrichedObject(t, e)
	// One kind of prompt fails: the others answered and cost something.
	e.llm.failOn("Identify named entities")

	_, cost, err := e.svc.ReanalyzeObject(ownerCtx(), id)
	require.Error(t, err)
	assert.Positive(t, cost)
}
