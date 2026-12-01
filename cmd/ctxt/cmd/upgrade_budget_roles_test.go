package cmd

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/providers/providertest"
)

const localLLMYAML = "  llm:\n    backend: ollama\n    model: m\n    endpoint: http://127.0.0.1:11434\n"

// visionRunDB is budgetRunDB with the llm role local, the vision role
// configured by visionYAML (the lines under providers.vision) and two
// image.analysis@v0 objects.
func visionRunDB(t *testing.T, visionYAML string) (*testDB, *countingReanalyzer) {
	t.Helper()
	db, fake := budgetRunDB(t, "")
	t.Setenv("GEMINI_API_KEY", "test-key")
	appendConfig(t, db, "providers:\n"+localLLMYAML+"  vision:\n"+visionYAML)
	for _, id := range []string{"img-1", "img-2"} {
		seedReingestObject(t, db, id, "image.analysis@v0")
	}
	return db, fake
}

// A budgeted run whose image pipeline would call a vision model the
// budget cannot charge (a hosted model the catalog does not price, an
// Ollama server off this network) is refused before any object runs,
// naming the role, model, pipeline and step; a priced hosted model and a
// local one run.
func TestUpgradeRunBudget_VisionRole(t *testing.T) {
	for name, tc := range map[string]struct {
		vision  string
		refused string
	}{
		"hosted priced":   {"    backend: openai\n    model: gpt-v\n", ""},
		"hosted unpriced": {"    backend: gemini\n    model: gemini-unpriced\n", "vision gemini/gemini-unpriced (pipeline image.analysis, step vision_analyzer)"},
		"local":           {"    backend: ollama\n    model: llava\n    endpoint: http://127.0.0.1:11434\n", ""},
		"remote ollama":   {"    backend: ollama\n    model: llava\n    endpoint: https://ollama.example.com\n", "vision ollama/llava (pipeline image.analysis, step vision_analyzer)"},
	} {
		t.Run(name, func(t *testing.T) {
			providertest.UseCatalog(t, providertest.Price{Scheme: "openai", Model: "gpt-v", Input: 1, Output: 1})
			db, fake := visionRunDB(t, tc.vision)
			out, err := db.exec("upgrade", "run", "--filter", "pipeline=image.analysis@v0", "--budget", "1")
			if tc.refused == "" {
				require.NoError(t, err, "out: %s", out)
				assert.EqualValues(t, 2, fake.calls.Load())
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.refused)
			assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "the config causes it: %v", err)
			assert.Zero(t, fake.calls.Load(), "nothing may run")
		})
	}
}

// A budgeted dry run reads the vision role from config too: an override's
// unpriced hosted model is refused, and the global role, which a factory
// would probe, is not probed.
func TestUpgradeRunBudget_VisionDryRunBuildsNoProvider(t *testing.T) {
	providertest.UseCatalog(t)
	probeURL, probes := probeServer(t)
	db, fake := visionRunDB(t, "    backend: auto\n    model: v\n    endpoint: "+probeURL+"\n")
	appendConfig(t, db, "pipelines:\n  overrides:\n    image.analysis:\n      providers:\n        vision:\n"+
		"          backend: gemini\n          model: gemini-unpriced\n")
	t.Setenv("GEMINI_API_KEY", "")

	_, err := db.exec("upgrade", "run", "--filter", "pipeline=image.analysis@v0", "--budget", "1", "--dry-run")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "vision gemini/gemini-unpriced (pipeline image.analysis")
	assert.Zero(t, probes.Load(), "no provider may be probed")
	assert.Zero(t, fake.calls.Load())
}

// registerEmbeddingModel registers a populating default embedding model
// calling endpoint, which no env layer overrides (TestMain sets one).
func registerEmbeddingModel(t *testing.T, db *testDB, endpoint string) {
	t.Helper()
	t.Setenv(embeddings.EnvEndpoint, "")
	m := registry.Model{
		ModelID: "nomic-budget", Provider: "ollama", Dimension: 4,
		ConfigJSON: `{"backend":"ollama","model":"nomic-embed-text","endpoint":"` + endpoint + `"}`,
	}
	require.NoError(t, registryOf(t, db).Register(context.Background(), m, true))
}

// The embedding step's calls go to each populating embedding model, its
// endpoint as the env layer leaves it: one on an Ollama server off this
// network cannot be charged and is refused up front; a local one runs, and
// so does a remote one the env points at a local server.
func TestUpgradeRunBudget_EmbeddingRole(t *testing.T) {
	for name, tc := range map[string]struct {
		endpoint, env string
		refused       bool
	}{
		"local":            {"http://127.0.0.1:11434", "", false},
		"remote":           {"https://ollama.example.com", "", true},
		"remote env-local": {"https://ollama.example.com", "http://127.0.0.1:11434", false},
	} {
		t.Run(name, func(t *testing.T) {
			providertest.UseCatalog(t)
			db, fake := budgetRunDB(t, "    backend: ollama\n    model: m\n    endpoint: http://127.0.0.1:11434\n")
			registerEmbeddingModel(t, db, tc.endpoint)
			t.Setenv(embeddings.EnvEndpoint, tc.env)

			out, err := db.exec("upgrade", "run", "--filter", "pipeline=text.short@v0", "--budget", "1")
			if !tc.refused {
				require.NoError(t, err, "out: %s", out)
				assert.EqualValues(t, 2, fake.calls.Load())
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), "embedding ollama/nomic-embed-text (pipeline text.short, step embedding)")
			assert.Equal(t, output.ExitUsage, ExitCodeFor(err))
			assert.Zero(t, fake.calls.Load())
		})
	}
}

// The embedding registry is read only when a selected step embeds: with
// it unreadable, a selection whose pipeline skips its embedding step is
// not refused, and the registry is not asked; one that embeds is refused
// with the registry's error.
func TestBudgetCallsReadEmbeddingRegistryOnlyWhenEmbedding(t *testing.T) {
	local := config.ProviderBackendConfig{Backend: "ollama", Model: "m", Endpoint: "http://127.0.0.1:11434"}
	unreadable := errors.New("embedding models: registry unreadable")
	for name, tc := range map[string]struct {
		skip    []string
		refused bool
	}{
		"no embedding step": {[]string{"embedding"}, false},
		"embedding step":    {nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			c := &config.Config{Providers: config.ProvidersConfig{LLM: local}}
			c.Pipelines.Overrides = map[string]config.PipelineOverride{"text.short": {SkipSteps: tc.skip}}
			asked := 0
			calls, installed, err := budgetCalls(c, []string{"text.short@v0"}, func() ([]providers.Target, error) {
				asked++
				return nil, unreadable
			})
			if tc.refused {
				require.ErrorIs(t, err, unreadable)
				assert.Equal(t, 1, asked)
				return
			}
			require.NoError(t, err)
			assert.Zero(t, asked, "the registry is not read")
			assert.Empty(t, installed)
			for _, call := range calls {
				assert.NotEqual(t, "embedding", call.Role)
			}
		})
	}
}

// A selection whose calls the budget cannot charge in several roles is
// refused naming each.
func TestUpgradeRunBudget_MixedRolesRefused(t *testing.T) {
	providertest.UseCatalog(t)
	db, fake := visionRunDB(t, "    backend: openai\n    model: gpt-unpriced-v\n")
	appendConfig(t, db, "pipelines:\n  overrides:\n    text.short:\n      providers:\n        llm:\n"+
		"          backend: openai\n          model: gpt-unpriced\n")
	registerEmbeddingModel(t, db, "https://ollama.example.com")

	_, err := db.exec("upgrade", "run", "--where", "pipeline IN ('image.analysis@v0', 'text.short@v0')", "--budget", "1")
	require.Error(t, err)
	for _, want := range []string{
		"vision openai/gpt-unpriced-v (pipeline image.analysis",
		"llm openai/gpt-unpriced (pipeline text.short",
		"embedding ollama/nomic-embed-text (pipeline text.short",
		"embedding ollama/nomic-embed-text (pipeline image.analysis",
	} {
		assert.Contains(t, err.Error(), want)
	}
	assert.NotContains(t, err.Error(), "llm ollama", "the local llm is free")
	assert.Zero(t, fake.calls.Load())
}

// A pipeline that runs an installed step cannot be budgeted: the step
// runs out of process and reports no cost. The run is refused, the dry
// run too, naming the step and pipeline; without --budget it runs.
func TestUpgradeRunBudget_InstalledStepRefused(t *testing.T) {
	setup := func(t *testing.T) (*testDB, *countingReanalyzer) {
		providertest.UseCatalog(t)
		db, fake := budgetRunDB(t, "    backend: ollama\n    model: m\n    endpoint: http://127.0.0.1:11434\n")
		installMarkerStep(t, db.Driver)
		appendConfig(t, db, "pipelines:\n  overrides:\n    text.short:\n      insert_steps:\n        - step: marker_step\n")
		return db, fake
	}
	for name, args := range map[string][]string{
		"run":     {"upgrade", "run", "--filter", "pipeline=text.short@v0", "--budget", "1"},
		"dry run": {"upgrade", "run", "--filter", "pipeline=text.short@v0", "--budget", "1", "--dry-run"},
	} {
		t.Run(name, func(t *testing.T) {
			db, fake := setup(t)
			_, err := db.exec(args...)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "installed step marker_step (pipeline text.short)")
			assert.Equal(t, output.ExitUsage, ExitCodeFor(err))
			var ce *output.Error
			if assert.ErrorAs(t, err, &ce) {
				assert.Contains(t, ce.SuggestedFix, "drop --budget")
			}
			assert.Zero(t, fake.calls.Load())
		})
	}
	t.Run("no budget", func(t *testing.T) {
		db, fake := setup(t)
		out, err := db.exec("upgrade", "run", "--filter", "pipeline=text.short@v0")
		require.NoError(t, err, "out: %s", out)
		assert.EqualValues(t, 2, fake.calls.Load())
	})
}

// The summarization role is resolved as the factory resolves it, the
// stub left out: no built-in step calls it today, so this reads a role
// use directly.
func TestBudgetResolveRoleSummarization(t *testing.T) {
	hosted := config.ProviderBackendConfig{Backend: "openai", Model: "gpt-s"}
	got := resolveRole(builtins.RoleUse{Role: builtins.RoleSummarization, Config: hosted})
	assert.Equal(t, providers.ResolveSummarization(hosted), got)
	assert.True(t, got.NeedsCatalogPrice(nil))
	assert.True(t, resolveRole(builtins.RoleUse{Role: builtins.RoleSummarization, Config: config.ProviderBackendConfig{Backend: "stub"}}).IsStub())

	// An operator's openai-compatible server off the network is unpriced:
	// the budget refuses it up front, as it does for the llm role.
	compat := config.ProviderBackendConfig{Backend: "openai-compatible", Model: "s", Endpoint: "https://llm.example.com/v1"}
	got = resolveRole(builtins.RoleUse{Role: builtins.RoleSummarization, Config: compat})
	assert.Equal(t, providers.Target{Backend: "openai-compatible", Model: "s", Endpoint: "https://llm.example.com/v1"}, got)
	assert.False(t, got.NeedsCatalogPrice(nil))
	assert.False(t, got.Priced(context.Background(), nil))
}

// A server on a named host (a docker compose service, a LAN name) is off
// this network to --budget unless providers.local_hosts declares it local:
// listed, its calls are free and the run goes ahead; not listed, refused.
// The llm role and the embedding step alike.
func TestUpgradeRunBudget_DeclaredLocalHosts(t *testing.T) {
	for name, tc := range map[string]struct {
		llmEndpoint, embEndpoint, hosts string
		refused                         string
	}{
		"llm not listed":       {"http://ollama:11434", "http://127.0.0.1:11434", "", "llm ollama/m (pipeline text.short"},
		"llm listed":           {"http://ollama:11434", "http://127.0.0.1:11434", "  local_hosts: [ollama]\n", ""},
		"llm suffix":           {"http://gpu.lan:11434", "http://127.0.0.1:11434", "  local_hosts: [.lan]\n", ""},
		"embedding not listed": {"http://127.0.0.1:11434", "http://ollama:11434", "", "embedding ollama/nomic-embed-text (pipeline text.short, step embedding)"},
		"embedding listed":     {"http://127.0.0.1:11434", "http://ollama:11434", "  local_hosts: [OLLAMA.]\n", ""},
		"embedding other host": {"http://127.0.0.1:11434", "http://ollama:11434", "  local_hosts: [ollama2]\n", "embedding ollama/nomic-embed-text"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "no_proxy", "all_proxy"} {
				t.Setenv(k, "")
			}
			providertest.UseCatalog(t)
			db, fake := budgetRunDB(t, "    backend: ollama\n    model: m\n    endpoint: "+tc.llmEndpoint+"\n"+tc.hosts)
			registerEmbeddingModel(t, db, tc.embEndpoint)

			out, err := db.exec("upgrade", "run", "--filter", "pipeline=text.short@v0", "--budget", "1")
			if tc.refused == "" {
				require.NoError(t, err, "out: %s", out)
				assert.EqualValues(t, 2, fake.calls.Load())
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.refused)
			assert.Equal(t, output.ExitUsage, ExitCodeFor(err))
			assert.Zero(t, fake.calls.Load())
		})
	}
}

// A declared local host a proxy would carry the calls to is off this
// network again: refused, as a private address through a proxy is.
func TestUpgradeRunBudget_DeclaredLocalHostBehindProxyRefused(t *testing.T) {
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "no_proxy", "all_proxy"} {
		t.Setenv(k, "")
	}
	t.Setenv("HTTP_PROXY", "http://proxy.example.net:3128")
	t.Setenv("http_proxy", "http://proxy.example.net:3128")
	providertest.UseCatalog(t)
	db, fake := budgetRunDB(t, "    backend: ollama\n    model: m\n    endpoint: http://ollama:11434\n  local_hosts: [ollama]\n")
	registerEmbeddingModel(t, db, "http://127.0.0.1:11434")

	_, err := db.exec("upgrade", "run", "--filter", "pipeline=text.short@v0", "--budget", "1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "llm ollama/m (pipeline text.short")
	assert.Zero(t, fake.calls.Load())
}
