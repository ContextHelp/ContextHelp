package cmd

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	kitbus "hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/browser"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/server/stack"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/steps"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/upgrade"
)

// installMarkerStep installs a step named marker_step into driver.
func installMarkerStep(t *testing.T, driver storage.StorageDriver) {
	t.Helper()
	dir := t.TempDir()
	skill := "---\nname: marker_step\nversion: 1.0.0\nexecution:\n  type: external\n  executable: run.sh\n---\n\nmarker\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(skill), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "run.sh"), []byte("#!/bin/sh\ncat\n"), 0o700)) // #nosec G306 -- test step executable
	archive, err := steps.PackDir(dir)
	require.NoError(t, err)
	in := &steps.Installer{Dir: filepath.Join(t.TempDir(), "steps"), Store: driver, Discovery: steps.NewStepDiscovery(driver)}
	_, err = in.InstallArchive(context.Background(), "marker_step", archive, "local", "")
	require.NoError(t, err)
}

// daemonRegistry is the registry dpkms serve runs for c: the one
// stack.Build assembles, with b as the browser client serve starts
// (nil: browser.enabled unset).
func daemonRegistry(t *testing.T, driver storage.StorageDriver, c *config.Config, b *browser.Client) pipeline.Registry {
	t.Helper()
	st, err := stack.Build(stack.Inputs{
		Config:     c,
		Driver:     driver,
		PolicyBus:  kitbus.New(),
		Embeddings: newEmbeddingResolver(),
		Browser:    b,
		Warnings:   io.Discard,
	})
	require.NoError(t, err)
	t.Cleanup(st.Close)
	return st.Pipelines
}

func stepNamesOf(t *testing.T, reg pipeline.Registry, name string) []string {
	t.Helper()
	p, err := reg.Get(name)
	require.NoError(t, err)
	out := make([]string, len(p.Steps))
	for i, s := range p.Steps {
		out[i] = s.Name()
	}
	return out
}

// refusedFor reports whether re-analyzing a stored object of pipeline
// name through reg is refused as not re-derivable.
func refusedFor(t *testing.T, driver storage.StorageDriver, reg pipeline.Registry, c *config.Config, id string) bool {
	t.Helper()
	svc := service.NewWithOptions(driver, jobs.NewQueue(driver.Jobs()), reg, search.NewEngine(driver), "", nil, nil, *c)
	_, _, err := svc.ReanalyzeObject(asOwner(context.Background()), id)
	return err != nil && errors.Is(err, upgrade.ErrCannotReanalyze)
}

// `upgrade run` builds the registry the daemon does: the same step list,
// the same derivation signature and the same refusal verdict, for each
// shape of per-pipeline override.
func TestUpgradeRunRegistry_MatchesDaemon(t *testing.T) {
	stub := config.ProviderBackendConfig{Backend: config.BackendStub}
	generative := []string{"sectioner", "tagger", "entity_extractor", "entity_resolver", "graph_extractor", "structured_metadata", "c12n_classify"}
	shapes := map[string]struct {
		pipeline  string
		overrides map[string]config.PipelineOverride
	}{
		"skip_steps": {
			pipeline:  pipeline.TextLong,
			overrides: map[string]config.PipelineOverride{pipeline.TextLong: {SkipSteps: generative}},
		},
		"providers": {
			pipeline: pipeline.TextLong,
			overrides: map[string]config.PipelineOverride{pipeline.TextLong: {
				Providers: map[string]config.ProviderBackendConfig{"llm": {Backend: "ollama", Model: "llama3"}},
			}},
		},
		"insert_steps": {
			pipeline: pipeline.TextShort,
			overrides: map[string]config.PipelineOverride{pipeline.TextShort: {
				InsertSteps: []config.StepInsert{{Step: "marker_step"}},
			}},
		},
	}
	for name, sh := range shapes {
		t.Run(name, func(t *testing.T) {
			db := setupTestDB(t)
			installMarkerStep(t, db.Driver)
			c := &config.Config{
				Providers: config.ProvidersConfig{LLM: stub, Vision: stub},
				Pipelines: config.PipelinesConfig{Overrides: sh.overrides},
			}
			prev := cfg
			cfg = c
			t.Cleanup(func() { cfg = prev })
			seedReingestObject(t, db, "obj", sh.pipeline+"@v0")

			want := daemonRegistry(t, db.Driver, c, nil)
			got, err := pipelineRegistry(context.Background(), db.Driver, io.Discard, false, true)
			require.NoError(t, err)
			plain, err := pipelineRegistry(context.Background(), db.Driver, io.Discard, false, false)
			require.NoError(t, err)

			assert.Equal(t, stepNamesOf(t, want, sh.pipeline), stepNamesOf(t, got, sh.pipeline), "step list")
			wantRec, ok := pipeline.CurrentRecord(want, sh.pipeline)
			require.True(t, ok)
			gotRec, ok := pipeline.CurrentRecord(got, sh.pipeline)
			require.True(t, ok)
			assert.Equal(t, wantRec.Sig, gotRec.Sig, "derivation signature")
			assert.Equal(t, wantRec.Entries, gotRec.Entries, "signature entries")
			assert.Equal(t, refusedFor(t, db.Driver, want, c, "obj"), refusedFor(t, db.Driver, got, c, "obj"), "refusal verdict")

			// The overrides are what makes a difference: the plain registry
			// the other commands use differs from the daemon's.
			wp, _ := pipeline.CurrentRecord(plain, sh.pipeline)
			assert.NotEqual(t, wantRec.Sig, wp.Sig, "plain registry matched; the shape overrides nothing")
		})
	}
}

// The daemon's registry carries the browser client serve starts: with it
// the browser pipelines are runnable there. The CLI starts no browser, so
// they are not runnable here, which is why upgrade run refuses them up
// front (TestUpgradeRun_RefusesBrowserPipelines).
func TestUpgradeRunRegistry_BrowserIsDaemonOnly(t *testing.T) {
	db := setupTestDB(t)
	stub := config.ProviderBackendConfig{Backend: config.BackendStub}
	c := &config.Config{
		Providers: config.ProvidersConfig{LLM: stub, Vision: stub},
		Browser:   config.BrowserConfig{Enabled: true},
	}
	prev := cfg
	cfg = c
	t.Cleanup(func() { cfg = prev })

	daemon := daemonRegistry(t, db.Driver, c, browser.NewClient("http://127.0.0.1:1", ""))
	cli, err := pipelineRegistry(context.Background(), db.Driver, io.Discard, false, true)
	require.NoError(t, err)
	for _, name := range []string{"url.authenticated", "url.interactive"} {
		_, err := daemon.Get(name)
		assert.NoError(t, err, "daemon with a browser client: %s not runnable", name)
		_, err = cli.Get(name)
		assert.Error(t, err, "CLI has no browser client: %s runnable", name)
		reason, ok := pipeline.UnavailableReason(cli, name)
		assert.True(t, ok, name)
		assert.Contains(t, reason, "browser", name)
	}
}

// With browser.enabled, the daemon re-derives the browser pipelines and
// ctxt cannot: upgrade run refuses a selector matching them before it
// touches anything, dry-run included, naming the daemon-only capability.
// Without the browser the daemon cannot either, and nothing is refused
// up front.
func TestUpgradeRun_RefusesBrowserPipelines(t *testing.T) {
	cases := map[string][]string{
		"filter":         {"upgrade", "run", "--filter", "pipeline=url.authenticated@v0"},
		"filter dry-run": {"upgrade", "run", "--filter", "pipeline=url.authenticated@v0", "--dry-run"},
		"where":          {"upgrade", "run", "--where", "pipeline LIKE 'url.%'"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			resetUpgradeRunFlags()
			db := setupTestDB(t)
			appendConfig(t, db, "browser:\n  enabled: true\n")
			seedReingestObject(t, db, "auth-1", "url.authenticated@v0")
			seedReingestObject(t, db, "short-1", "text.short@v0")

			out, err := db.exec(args...)
			require.Error(t, err, out)
			assert.Contains(t, err.Error(), "url.authenticated")
			assert.Contains(t, err.Error(), "daemon-only")
			obj, gerr := db.Driver.Objects().Get(context.Background(), "short-1")
			require.NoError(t, gerr)
			assert.Equal(t, "text.short@v0", obj.Pipeline, "refused run re-derived an object")
		})
	}
	t.Run("browser disabled", func(t *testing.T) {
		resetUpgradeRunFlags()
		db := setupTestDB(t)
		seedReingestObject(t, db, "auth-1", "url.authenticated@v0")
		out, err := db.exec("upgrade", "run", "--filter", "pipeline=url.authenticated@v0", "--dry-run")
		require.NoError(t, err, out)
		assert.Contains(t, out, "matches 1 objects", out)
	})
}

// resetUpgradeRunFlags clears the flags a previous in-process run of
// upgrade run left set.
func resetUpgradeRunFlags() {
	for _, f := range []string{"filter", "where", "i-understand-the-cost"} {
		_ = upgradeRunCmd.Flags().Set(f, "")
	}
	_ = upgradeRunCmd.Flags().Set("all", "false")
	_ = upgradeRunCmd.Flags().Set("dry-run", "false")
}

// --dry-run only counts the objects the selector matches: it builds no
// provider factory, so it neither validates nor probes media providers and
// a broken providers config, global or per pipeline, cannot fail it.
func TestUpgradeRun_DryRunIgnoresProviderConfig(t *testing.T) {
	resetUpgradeRunFlags()
	db := setupTestDB(t)
	// whisper-cli with no model cannot run; "no-such-backend" is invalid.
	appendConfig(t, db, `providers:
  transcription:
    backend: whisper-cli
pipelines:
  overrides:
    text.long:
      providers:
        llm:
          backend: no-such-backend
`)
	seedReingestObject(t, db, "dry-1", "text.long@v0")

	out, err := db.exec("upgrade", "run", "--filter", "pipeline=text.long@v0", "--dry-run")
	require.NoError(t, err, out)
	assert.Contains(t, out, "matches 1 objects", out)

	// The same config fails a real run's registry build: what dry-run
	// skipped is real validation, not a config that happens to pass.
	resetUpgradeRunFlags()
	_, err = db.exec("upgrade", "run", "--filter", "pipeline=text.long@v0")
	require.Error(t, err)
}

// One registry build opens the secrets backend once: a backend that
// cannot open is reported once, on either open.
func TestUpgradeRunRegistry_OpensSecretsOnce(t *testing.T) {
	db := setupTestDB(t)
	stub := config.ProviderBackendConfig{Backend: config.BackendStub}
	c := &config.Config{
		Providers: config.ProvidersConfig{LLM: stub, Vision: stub},
		Secrets:   config.SecretsConfig{Backend: "no-such-backend"},
		Pipelines: config.PipelinesConfig{Overrides: map[string]config.PipelineOverride{
			pipeline.TextLong: {Providers: map[string]config.ProviderBackendConfig{"llm": stub}},
		}},
	}
	prev := cfg
	cfg = c
	t.Cleanup(func() { cfg = prev })
	for _, readOnly := range []bool{true, false} {
		var warn strings.Builder
		_, err := pipelineRegistry(context.Background(), db.Driver, &warn, readOnly, true)
		require.NoError(t, err)
		assert.Equal(t, 1, strings.Count(warn.String(), "secrets backend unavailable"), "readOnly=%v: %s", readOnly, warn.String())
	}
}

// `upgrade run` re-analyzes with the pipelines the config describes: a
// text.long whose generative steps the config skips is re-derived, as the
// daemon does, not refused for the stub llm it no longer uses.
func TestUpgradeRunRegistry_RunHonoursSkipSteps(t *testing.T) {
	for _, f := range []string{"filter", "where", "i-understand-the-cost"} {
		_ = upgradeRunCmd.Flags().Set(f, "")
	}
	_ = upgradeRunCmd.Flags().Set("all", "false")
	_ = upgradeRunCmd.Flags().Set("dry-run", "false")

	db := setupTestDB(t)
	f, err := os.OpenFile(db.ConfigPath, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f.WriteString(`providers:
  llm:
    backend: stub
  vision:
    backend: stub
pipelines:
  overrides:
    text.long:
      skip_steps: [sectioner, tagger, entity_extractor, entity_resolver, graph_extractor, structured_metadata, c12n_classify]
`)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	seedReingestObject(t, db, "skip-1", "text.long@v0")

	out, err := db.exec("upgrade", "run", "--filter", "pipeline=text.long@v0")
	require.NoError(t, err, out)
	assert.Contains(t, out, "1 processed, 0 failed, 0 skipped", out)
}

// Every registry the ctxt CLI builds resolves stored pipelines, with or
// without the daemon's overrides and installed steps, so a command that
// re-runs or enqueues a stored pipeline sees what the daemon sees.
func TestPipelineRegistryResolvesStoredPipelines(t *testing.T) {
	for _, overrides := range []bool{false, true} {
		name := "plain"
		if overrides {
			name = "overrides"
		}
		t.Run(name, func(t *testing.T) {
			db := setupTestDB(t)
			installMarkerStep(t, db.Driver)
			prev := cfg
			cfg = &config.Config{Providers: config.ProvidersConfig{LLM: config.ProviderBackendConfig{Backend: "stub"}, Vision: config.ProviderBackendConfig{Backend: "stub"}}}
			t.Cleanup(func() { cfg = prev })
			now := time.Now().Truncate(time.Second)
			require.NoError(t, db.Driver.Pipelines().Create(context.Background(), &storage.Pipeline{
				ID: "id-s", Name: "my.stored", Steps: []storage.StepRef{{Name: "noop"}, {Name: "marker_step"}}, CreatedAt: now, UpdatedAt: now,
			}))

			reg, err := pipelineRegistry(context.Background(), db.Driver, io.Discard, false, overrides)
			require.NoError(t, err)
			p, err := reg.Get("my.stored")
			require.NoError(t, err, "stored pipeline, installed step included, resolves")
			assert.NotEmpty(t, p.Signature)
			assert.Contains(t, reg.List(), "my.stored")
		})
	}
}
