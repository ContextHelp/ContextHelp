package service

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers/providertest"
	"github.com/ideacrafterslabs/ctxt/internal/storage/sqlite"
	"github.com/ideacrafterslabs/ctxt/internal/upgrade"
)

// A reanalysis on stored content drops the steps that decide an ingest
// or need fresh content, and runs no container pipeline.
func TestStoredContentSteps(t *testing.T) {
	var decide, fresh, container string
	for s := range ingestDecisionSteps {
		decide = s
	}
	for s := range freshSourceSteps {
		fresh = s
	}
	for s := range containerSteps {
		container = s
	}
	run, ok := StoredContentSteps([]string{"tagger", decide, fresh, "sectioner"})
	assert.True(t, ok)
	assert.Equal(t, []string{"tagger", "sectioner"}, run)
	_, ok = StoredContentSteps([]string{"tagger", container})
	assert.False(t, ok)
}

// The fetch rules are the reanalysis's own: a fetch is dropped, and a step
// that needs what the skipped fetch provides refuses the pipeline whole,
// as storedContentPipeline does.
func TestStoredContentStepsFetchRules(t *testing.T) {
	run, ok := StoredContentSteps([]string{"url_fetcher", "tagger"})
	assert.True(t, ok)
	assert.Equal(t, []string{"tagger"}, run)
	_, ok = StoredContentSteps([]string{"github_repo_fetcher", "github_repo_mapper", "tagger"})
	assert.False(t, ok, "a fetch-dependent step after a skipped fetch")
	run, ok = StoredContentSteps([]string{"github_repo_mapper", "tagger"})
	assert.True(t, ok, "no fetch skipped, nothing missing")
	assert.Equal(t, []string{"github_repo_mapper", "tagger"}, run)
}

// workerRun runs the upgrade worker over the objects of pipeline stamp,
// through the service, as `upgrade run` does.
func workerRun(t *testing.T, e *realEnv, stamp string, opts upgrade.WorkerOpts) (*upgrade.Worker, error) {
	t.Helper()
	db := e.driver.(*sqlite.Driver).DB()
	sel, err := upgrade.ParseSelectorWithDB("where:pipeline = '"+stamp+"'", db)
	require.NoError(t, err)
	w := upgrade.NewWorker(db, e.svc, upgrade.NewManager(""), nil)
	err = w.Run(ownerCtx(), sel, opts)
	return w, err
}

// A budgeted run that makes a call no price covers anyway stops at that
// object, which is left as stored.
func TestReanalyzeBudgetedUnpricedCallStopsRun(t *testing.T) {
	providertest.UseCatalog(t)
	t.Setenv("OPENAI_API_KEY", "test-key")
	e := newRealEnvWith(t, config.ProviderBackendConfig{Backend: "openai", Model: "gpt-unpriced"})
	id := enrichedObject(t, e)
	before, err := e.driver.Objects().Get(ownerCtx(), id)
	require.NoError(t, err)

	calls := e.llmCalls()
	w, err := workerRun(t, e, before.Pipeline, upgrade.WorkerOpts{BudgetUSD: 1})
	require.Error(t, err)
	assert.True(t, errors.Is(err, upgrade.ErrUnpricedModel), "err = %v", err)
	assert.Contains(t, err.Error(), "llm openai/gpt-unpriced", "named as the up-front refusal names it")
	assert.Greater(t, e.llmCalls(), calls, "fixture: the model was called")
	sum, _ := w.LastRun()
	assert.Equal(t, 1, sum.Failed)

	after, err := e.driver.Objects().Get(ownerCtx(), id)
	require.NoError(t, err)
	assert.Equal(t, before.UpdatedAt, after.UpdatedAt, "nothing written")
}

// Without a budget the run goes on, warning once per unpriced model for
// the whole run, not once per call or object.
func TestReanalyzeUnbudgetedUnpricedWarnsOncePerRun(t *testing.T) {
	providertest.UseCatalog(t)
	t.Setenv("OPENAI_API_KEY", "test-key")
	e := newRealEnvWith(t, config.ProviderBackendConfig{Backend: "openai", Model: "gpt-unpriced"})
	first := enrichedObject(t, e)
	e.ingest(t, pipeline.TextLong, "test", llmDoc+"\n\nA second object, so the run re-analyzes two.")
	obj, err := e.driver.Objects().Get(ownerCtx(), first)
	require.NoError(t, err)

	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	w, err := workerRun(t, e, obj.Pipeline, upgrade.WorkerOpts{})
	require.NoError(t, err)
	sum, _ := w.LastRun()
	require.Equal(t, 2, sum.Processed, "fixture: two objects re-analyzed")
	assert.Equal(t, 1, strings.Count(buf.String(), "no price known for model calls"), "log: %s", buf.String())
	assert.Contains(t, buf.String(), "llm openai/gpt-unpriced")
}
