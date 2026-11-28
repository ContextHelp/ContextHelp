package cmd

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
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

// daemonRegistry is the registry dpkms serve builds for c: the same
// wiring stack.New gives it, over the same builder.
func daemonRegistry(t *testing.T, driver storage.StorageDriver, c *config.Config) pipeline.Registry {
	t.Helper()
	opts := stack.EmbeddingBuildOpts(driver, newEmbeddingResolver(), c.Duplicates, io.Discard)
	opts.Factory = providers.NewFactory(c.Providers, nil)
	opts.BlobStore = driver.Blobs()
	reg, err := stack.RegistryWithOverrides(context.Background(), driver, opts, c, steps.DefaultRunners())
	require.NoError(t, err)
	return reg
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

// refusedFor reports whether re-analysing a stored object of pipeline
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

			want := daemonRegistry(t, db.Driver, c)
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

// A read-only open (--dry-run) has no provider factory of its own; an
// override that names providers still builds.
func TestUpgradeRunRegistry_ReadOnlyOpenBuildsProviderOverride(t *testing.T) {
	db := setupTestDB(t)
	c := &config.Config{Pipelines: config.PipelinesConfig{Overrides: map[string]config.PipelineOverride{
		pipeline.TextLong: {Providers: map[string]config.ProviderBackendConfig{"llm": {Backend: config.BackendStub}}},
	}}}
	prev := cfg
	cfg = c
	t.Cleanup(func() { cfg = prev })
	_, err := pipelineRegistry(context.Background(), db.Driver, io.Discard, true, true)
	require.NoError(t, err)
}

// `upgrade run` re-analyses with the pipelines the config describes: a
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
	// The service itself, as an owner: what is under test is the registry
	// it re-analyses with.
	prev := upgradeReanalyzer
	upgradeReanalyzer = func(svc *service.Service) interface {
		ReanalyzeObject(ctx context.Context, id string) (string, float64, error)
	} {
		return ownerReanalyzer{svc}
	}
	t.Cleanup(func() { upgradeReanalyzer = prev })

	out, err := db.exec("upgrade", "run", "--filter", "pipeline=text.long@v0")
	require.NoError(t, err, out)
	assert.Contains(t, out, "1 processed, 0 failed, 0 skipped", out)
}

type ownerReanalyzer struct{ svc *service.Service }

func (o ownerReanalyzer) ReanalyzeObject(ctx context.Context, id string) (string, float64, error) {
	return o.svc.ReanalyzeObject(asOwner(ctx), id)
}
