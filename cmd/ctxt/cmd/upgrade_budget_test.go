package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/aim"
	kitllm "hop.top/kit/go/ai/llm"
	"hop.top/kit/go/console/output"
	"hop.top/kit/go/core/breaker"

	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/providers/providertest"
	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// countingReanalyzer counts the objects it is asked to re-analyze.
type countingReanalyzer struct{ calls atomic.Int32 }

func (c *countingReanalyzer) ReanalyzeObject(context.Context, string) (string, float64, error) {
	c.calls.Add(1)
	return "text.short@v1", 0, nil
}

// budgetRunDB is a test database with two text.short@v0 objects, the LLM
// role configured by llmYAML (the lines under providers.llm), and a
// counting reanalyzer in place of the service.
func budgetRunDB(t *testing.T, llmYAML string) (*testDB, *countingReanalyzer) {
	t.Helper()
	for _, f := range []string{"filter", "where", "i-understand-the-cost"} {
		_ = upgradeRunCmd.Flags().Set(f, "")
	}
	_ = upgradeRunCmd.Flags().Set("all", "false")
	_ = upgradeRunCmd.Flags().Set("dry-run", "false")
	t.Setenv("OPENAI_API_KEY", "test-key")

	db := setupTestDB(t)
	if llmYAML != "" {
		f, err := os.OpenFile(db.ConfigPath, os.O_APPEND|os.O_WRONLY, 0o600)
		require.NoError(t, err)
		_, err = f.WriteString("providers:\n  llm:\n" + llmYAML)
		require.NoError(t, err)
		require.NoError(t, f.Close())
	}
	for _, id := range []string{"bp-1", "bp-2"} {
		seedReingestObject(t, db, id, "text.short@v0")
	}
	fake := &countingReanalyzer{}
	prev := upgradeReanalyzer
	upgradeReanalyzer = func(*service.Service) interface {
		ReanalyzeObject(ctx context.Context, id string) (string, float64, error)
	} {
		return fake
	}
	t.Cleanup(func() {
		upgradeReanalyzer = prev
		_ = upgradeRunCmd.Flags().Set("budget", "0")
		_ = upgradeRunCmd.Flags().Set("dry-run", "false")
		upgradeRunCmd.SetContext(context.Background())
	})
	return db, fake
}

const hostedUnpricedLLM = "    backend: openai\n    model: gpt-unpriced\n"

// A budgeted run whose pipeline would call a hosted model the catalog
// does not price is refused before any object runs, naming the model and
// the pipeline.
func TestUpgradeRunBudget_UnpricedHostedRefused(t *testing.T) {
	providertest.UseCatalog(t, providertest.Price{Scheme: "openai", Model: "gpt-other", Input: 1, Output: 1})
	db, fake := budgetRunDB(t, hostedUnpricedLLM)

	_, err := db.exec("upgrade", "run", "--filter", "pipeline=text.short@v0", "--budget", "1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "llm openai/gpt-unpriced (pipeline text.short, step")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "the config causes it: %v", err)
	assert.Zero(t, fake.calls.Load(), "nothing may run")
}

// The dry run reports the same refusal.
func TestUpgradeRunBudget_DryRunRefused(t *testing.T) {
	providertest.UseCatalog(t)
	db, _ := budgetRunDB(t, hostedUnpricedLLM)

	_, err := db.exec("upgrade", "run", "--filter", "pipeline=text.short@v0", "--budget", "1", "--dry-run")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "openai/gpt-unpriced")
}

// A hosted model the catalog prices, and a local model, run.
func TestUpgradeRunBudget_PricedAndLocalRun(t *testing.T) {
	for name, llm := range map[string]string{
		"priced hosted": "    backend: openai\n    model: gpt-priced\n",
		"local":         "    backend: ollama\n    model: m\n    endpoint: http://127.0.0.1:11434\n",
	} {
		t.Run(name, func(t *testing.T) {
			providertest.UseCatalog(t, providertest.Price{Scheme: "openai", Model: "gpt-priced", Input: 1, Output: 1})
			db, fake := budgetRunDB(t, llm)
			_, err := db.exec("upgrade", "run", "--filter", "pipeline=text.short@v0", "--budget", "1")
			require.NoError(t, err)
			assert.EqualValues(t, 2, fake.calls.Load())
		})
	}
}

// An operator's openai-compatible server off this network charges what
// the catalog cannot know: refused.
func TestUpgradeRunBudget_RemoteCompatibleRefused(t *testing.T) {
	providertest.UseCatalog(t)
	db, fake := budgetRunDB(t, "    backend: openai-compatible\n    model: m\n    endpoint: https://llm.example.com/v1\n")

	_, err := db.exec("upgrade", "run", "--filter", "pipeline=text.short@v0", "--budget", "1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "openai-compatible/m")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err))
	assert.Zero(t, fake.calls.Load())
}

// An Ollama server off this network is the operator's own, not free
// (kit prices the ollama scheme at $0 on any host): refused up front.
func TestUpgradeRunBudget_RemoteOllamaRefused(t *testing.T) {
	providertest.UseCatalog(t)
	db, fake := budgetRunDB(t, "    backend: ollama\n    model: m\n    endpoint: https://ollama.example.com\n")

	_, err := db.exec("upgrade", "run", "--filter", "pipeline=text.short@v0", "--budget", "1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ollama/m (pipeline text.short")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err))
	assert.Zero(t, fake.calls.Load())
}

// Without --budget an unpriced model runs as before.
func TestUpgradeRunBudget_NoBudgetRuns(t *testing.T) {
	providertest.UseCatalog(t)
	db, fake := budgetRunDB(t, hostedUnpricedLLM)

	_, err := db.exec("upgrade", "run", "--filter", "pipeline=text.short@v0")
	require.NoError(t, err)
	assert.EqualValues(t, 2, fake.calls.Load())
}

// catalogServer serves a models.dev catalog pricing openai/gpt-unpriced
// (status 200), or fails with status; it counts the requests. The
// default registry reads it into an empty cache under t's temp dir.
func catalogServer(t *testing.T, status int) *atomic.Int32 {
	t.Helper()
	hits := new(atomic.Int32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		if status != http.StatusOK {
			http.Error(w, "down", status)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]*aim.Provider{
			"openai": {ID: "openai", Name: "OpenAI", Models: map[string]*aim.Model{
				"gpt-unpriced": {ID: "gpt-unpriced", Cost: &aim.Cost{Input: 1, Output: 2}},
			}},
		})
	}))
	t.Cleanup(srv.Close)
	useCatalogSource(t, srv)
	return hits
}

// useCatalogSource makes the default registry read the catalog srv serves
// into an empty cache under t's temp dir, through a breaker of its own so
// a failing source trips no other test's. It returns the registry.
func useCatalogSource(t *testing.T, srv *httptest.Server) *aim.Registry {
	t.Helper()
	name := "catalog-test-" + t.Name()
	b := breaker.New(name)
	t.Cleanup(func() { breaker.Unregister(name) })
	reg := aim.NewRegistry(
		aim.WithSource(&aim.ModelsDevSource{URL: srv.URL, Client: srv.Client(), Breaker: b}),
		aim.WithCacheOpts(aim.WithCacheDir(t.TempDir())),
	)
	kitllm.SetDefaultRegistry(func(context.Context) (*aim.Registry, error) { return reg, nil })
	t.Cleanup(kitllm.ResetDefaultRegistry)
	return reg
}

// freshCatalogWithout seeds a fresh cache with a catalog that does not
// list openai/gpt-unpriced; afterwards the source serves one that lists
// it when listed is set, or the same one. It counts the requests after
// the seed.
func freshCatalogWithout(t *testing.T, listed bool) *atomic.Int32 {
	t.Helper()
	var serveModel atomic.Bool
	hits := new(atomic.Int32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		models := map[string]*aim.Model{"gpt-other": {ID: "gpt-other", Cost: &aim.Cost{Input: 1, Output: 1}}}
		if serveModel.Load() {
			models["gpt-unpriced"] = &aim.Model{ID: "gpt-unpriced", Cost: &aim.Cost{Input: 1, Output: 2}}
		}
		_ = json.NewEncoder(w).Encode(map[string]*aim.Provider{
			"openai": {ID: "openai", Name: "OpenAI", Models: models},
		})
	}))
	t.Cleanup(srv.Close)
	reg := useCatalogSource(t, srv)
	require.NoError(t, reg.Refresh(context.Background()))
	hits.Store(0)
	serveModel.Store(listed)
	return hits
}

// A model missing from a fresh catalog is looked for once more: the
// catalog is fetched, forced, and the run goes on when it lists the model.
func TestUpgradeRunBudget_FreshCatalogMissingModelRefetched(t *testing.T) {
	hits := freshCatalogWithout(t, true)
	db, fake := budgetRunDB(t, hostedUnpricedLLM)

	out, err := db.exec("upgrade", "run", "--filter", "pipeline=text.short@v0", "--budget", "1")
	require.NoError(t, err, "out: %s", out)
	assert.EqualValues(t, 1, hits.Load(), "one forced fetch")
	assert.EqualValues(t, 2, fake.calls.Load())
}

// When the re-fetched catalog does not list the model either, the run is
// refused on the config, after exactly one forced fetch.
func TestUpgradeRunBudget_FreshCatalogMissingModelRefused(t *testing.T) {
	hits := freshCatalogWithout(t, false)
	db, fake := budgetRunDB(t, hostedUnpricedLLM)

	out, err := db.exec("upgrade", "run", "--filter", "pipeline=text.short@v0", "--budget", "1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "openai/gpt-unpriced")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "the model is not in the catalog: %v", err)
	assert.EqualValues(t, 1, hits.Load(), "exactly one forced fetch")
	assert.NotContains(t, out, "Warning")
	assert.Zero(t, fake.calls.Load())
}

// --offline with a fresh catalog that prices the model warns about
// nothing and runs.
func TestUpgradeRunBudget_OfflineFreshCatalogNoWarning(t *testing.T) {
	providertest.UseCatalog(t, providertest.Price{Scheme: "openai", Model: "gpt-priced", Input: 1, Output: 1})
	db, fake := budgetRunDB(t, "    backend: openai\n    model: gpt-priced\n")

	out, err := db.exec("--offline", "upgrade", "run", "--filter", "pipeline=text.short@v0", "--budget", "1")
	require.NoError(t, err, "out: %s", out)
	assert.NotContains(t, out, "Warning")
	assert.EqualValues(t, 2, fake.calls.Load())
}

// A pipeline override that changes only the backend, across the
// hosted/local line, drops the base's model, whether config set it or it
// was the built-in Ollama default: the calls go to the hosted backend's
// default model, not to a model named for Ollama.
func TestUpgradeRunBudget_OverrideBackendOnly(t *testing.T) {
	for name, base := range map[string]string{
		"set model":       "    backend: ollama\n    model: m\n    endpoint: http://127.0.0.1:11434\n",
		"defaulted model": "    backend: ollama\n",
	} {
		t.Run(name, func(t *testing.T) {
			providertest.UseCatalog(t)
			db, fake := budgetRunDB(t, base)
			f, err := os.OpenFile(db.ConfigPath, os.O_APPEND|os.O_WRONLY, 0o600)
			require.NoError(t, err)
			_, err = f.WriteString("pipelines:\n  overrides:\n    text.long:\n      providers:\n        llm:\n" +
				"          backend: openai\n")
			require.NoError(t, err)
			require.NoError(t, f.Close())
			seedReingestObject(t, db, "bp-long", "text.long@v0")

			_, err = db.exec("upgrade", "run", "--filter", "pipeline=text.long@v0", "--budget", "1")
			require.Error(t, err)
			assert.Contains(t, err.Error(), "openai/gpt-4o-mini (pipeline text.long")
			assert.Zero(t, fake.calls.Load())
		})
	}
}

// The refusal names each role, model and pipeline once, its steps listed
// after.
func TestDescribeUnpricedGroups(t *testing.T) {
	x := providers.Target{Backend: "openai", Model: "gpt-x"}
	got := describeUnpriced([]budgetCall{
		{Pipeline: "text.long", Step: "a", Role: "llm", Target: x},
		{Pipeline: "text.long", Step: "b", Role: "llm", Target: x},
		{Pipeline: "text.short", Step: "a", Role: "llm", Target: x},
		{Pipeline: "image.analysis", Step: "vision_analyzer", Role: "vision", Target: x},
		{Pipeline: "text.long", Step: "c", Role: "llm", Target: providers.Target{Backend: "openai-compatible"}},
	})
	assert.Equal(t, "llm openai/gpt-x (pipeline text.long, steps a, b); llm openai/gpt-x (pipeline text.short, step a); "+
		"vision openai/gpt-x (pipeline image.analysis, step vision_analyzer); llm openai-compatible (pipeline text.long, step c)", got)
}

// With --budget a missing catalog is fetched once, and the model it
// prices runs.
func TestUpgradeRunBudget_RefreshFillsCatalog(t *testing.T) {
	hits := catalogServer(t, http.StatusOK)
	db, fake := budgetRunDB(t, hostedUnpricedLLM)

	_, err := db.exec("upgrade", "run", "--filter", "pipeline=text.short@v0", "--budget", "1")
	require.NoError(t, err)
	assert.EqualValues(t, 1, hits.Load(), "the catalog is fetched once")
	assert.EqualValues(t, 2, fake.calls.Load())
}

// --offline fetches no catalog; with none cached the run is refused.
func TestUpgradeRunBudget_OfflineBlocksRefresh(t *testing.T) {
	hits := catalogServer(t, http.StatusOK)
	db, fake := budgetRunDB(t, hostedUnpricedLLM)

	out, err := db.exec("--offline", "upgrade", "run", "--filter", "pipeline=text.short@v0", "--budget", "1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "openai/gpt-unpriced")
	assert.Equal(t, output.ExitPrerequisite, ExitCodeFor(err), "the catalog is unavailable: %v", err)
	assert.Contains(t, out, "--offline")
	assert.Zero(t, hits.Load(), "--offline must not fetch the catalog")
	assert.Zero(t, fake.calls.Load())
}

// A refresh that fails is warned about, and the run is refused on the
// cached catalog (none here).
func TestUpgradeRunBudget_RefreshFailureRefuses(t *testing.T) {
	hits := catalogServer(t, http.StatusInternalServerError)
	db, fake := budgetRunDB(t, hostedUnpricedLLM)

	out, err := db.exec("upgrade", "run", "--filter", "pipeline=text.short@v0", "--budget", "1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "openai/gpt-unpriced")
	assert.Equal(t, output.ExitPrerequisite, ExitCodeFor(err), "the catalog is unavailable: %v", err)
	assert.Contains(t, out, "Warning: upgrade run --budget: model catalog unavailable: refresh")
	assert.EqualValues(t, 1, hits.Load(), "one fetch attempt, no forced retry")
	assert.Zero(t, fake.calls.Load())
}

// A selection mixing a local pipeline with one whose per-pipeline
// override calls an unpriced hosted model is refused whole, naming only
// the hosted one.
func TestUpgradeRunBudget_MixedSelectionRefused(t *testing.T) {
	providertest.UseCatalog(t)
	db, fake := budgetRunDB(t, "    backend: ollama\n    model: m\n    endpoint: http://127.0.0.1:11434\n")
	f, err := os.OpenFile(db.ConfigPath, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f.WriteString("pipelines:\n  overrides:\n    text.long:\n      providers:\n        llm:\n" +
		"          backend: openai\n          model: gpt-unpriced\n")
	require.NoError(t, err)
	require.NoError(t, f.Close())
	seedReingestObject(t, db, "bp-long", "text.long@v0")

	_, err = db.exec("upgrade", "run", "--where", "pipeline LIKE 'text.%'", "--budget", "1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "openai/gpt-unpriced (pipeline text.long")
	assert.NotContains(t, err.Error(), "text.short")
	assert.Zero(t, fake.calls.Load())
}

// countLog collects what the standard logger writes (the registry build's
// skip lines) for the rest of the test.
func countLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prev) })
	return &buf
}

// probeServer counts the requests a provider probe sends it.
func probeServer(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	hits := new(atomic.Int32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		http.Error(w, "no", http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, hits
}

// A budgeted dry run reads where calls go from config: a provider config
// no factory would accept (a hosted backend with no key) still gets the
// right answer, no provider is built or probed, and the registry is
// built once (its skip lines are not repeated).
func TestUpgradeRunBudget_DryRunBuildsNoProvider(t *testing.T) {
	for name, tc := range map[string]struct {
		model   string
		refused bool
	}{
		"unpriced": {"gpt-unpriced", true},
		"priced":   {"gpt-priced", false},
	} {
		t.Run(name, func(t *testing.T) {
			providertest.UseCatalog(t, providertest.Price{Scheme: "openai", Model: "gpt-priced", Input: 1, Output: 1})
			probeURL, probes := probeServer(t)
			db, fake := budgetRunDB(t, "    backend: openai\n    model: "+tc.model+"\n")
			f, err := os.OpenFile(db.ConfigPath, os.O_APPEND|os.O_WRONLY, 0o600)
			require.NoError(t, err)
			// A vision role a factory would probe at resolve time.
			_, err = f.WriteString("  vision:\n    backend: auto\n    model: v\n    endpoint: " + probeURL + "\n")
			require.NoError(t, err)
			require.NoError(t, f.Close())
			t.Setenv("OPENAI_API_KEY", "")
			logged := countLog(t)

			out, err := db.exec("upgrade", "run", "--filter", "pipeline=text.short@v0", "--budget", "1", "--dry-run")
			if tc.refused {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "openai/gpt-unpriced")
			} else {
				require.NoError(t, err, "out: %s", out)
				assert.Contains(t, out, "Dry run")
			}
			assert.Zero(t, probes.Load(), "no provider may be probed")
			assert.Zero(t, fake.calls.Load())
			seen := map[string]int{}
			for _, line := range strings.Split(logged.String(), "\n") {
				if _, msg, ok := strings.Cut(line, "builtins: "); ok {
					seen[msg]++
				}
			}
			for msg, n := range seen {
				assert.Equal(t, 1, n, "logged %d times: %s", n, msg)
			}
		})
	}
}

// A budgeted selection that stays local fetches no catalog.
func TestUpgradeRunBudget_AllLocalFetchesNothing(t *testing.T) {
	hits := catalogServer(t, http.StatusOK)
	db, fake := budgetRunDB(t, "    backend: ollama\n    model: m\n    endpoint: http://127.0.0.1:11434\n")

	out, err := db.exec("upgrade", "run", "--filter", "pipeline=text.short@v0", "--budget", "1")
	require.NoError(t, err, "out: %s", out)
	assert.Zero(t, hits.Load(), "no catalog request for local calls")
	assert.EqualValues(t, 2, fake.calls.Load())
}

// --offline with a local selection runs, and warns about nothing.
func TestUpgradeRunBudget_OfflineAllLocalNoWarning(t *testing.T) {
	hits := catalogServer(t, http.StatusOK)
	db, fake := budgetRunDB(t, "    backend: ollama\n    model: m\n    endpoint: http://127.0.0.1:11434\n")

	out, err := db.exec("--offline", "upgrade", "run", "--filter", "pipeline=text.short@v0", "--budget", "1")
	require.NoError(t, err, "out: %s", out)
	assert.NotContains(t, out, "Warning")
	assert.Zero(t, hits.Load())
	assert.EqualValues(t, 2, fake.calls.Load())
}
