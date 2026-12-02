package builtins_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// memSource is a mutable PipelineSource.
type memSource struct {
	mu   sync.Mutex
	defs map[string]*storage.Pipeline
}

func newMemSource(defs ...storage.Pipeline) *memSource {
	m := &memSource{defs: map[string]*storage.Pipeline{}}
	for i := range defs {
		d := defs[i]
		m.defs[d.Name] = &d
	}
	return m
}

func (m *memSource) put(d storage.Pipeline) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.defs[d.Name] = &d
}

func (m *memSource) del(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.defs, name)
}

func (m *memSource) Get(_ context.Context, name string) (*storage.Pipeline, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.defs[name]; ok {
		c := *d
		return &c, nil
	}
	return nil, fmt.Errorf("no rows")
}

func (m *memSource) List(context.Context) ([]*storage.Pipeline, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*storage.Pipeline
	for _, d := range m.defs {
		c := *d
		out = append(out, &c)
	}
	return out, nil
}

func storedDef(name string, at time.Time, steps ...string) storage.Pipeline {
	refs := make([]storage.StepRef, len(steps))
	for i, s := range steps {
		refs[i] = storage.StepRef{Name: s}
	}
	return storage.Pipeline{Name: name, Steps: refs, CreatedAt: at, UpdatedAt: at}
}

func storedRegistry(t *testing.T, src builtins.PipelineSource, ext builtins.ExternalSteps) pipeline.Registry {
	t.Helper()
	opts := builtins.BuildOpts{Factory: providers.NewFactory(config.ProvidersConfig{}, nil), External: ext}
	base, err := builtins.ConfiguredRegistryWithOpts(opts)
	require.NoError(t, err)
	return builtins.WithStored(base, src, opts)
}

func TestStoredPipelineResolvesAndSigns(t *testing.T) {
	t0 := time.Now().Truncate(time.Second)
	src := newMemSource(storedDef("my.clean", t0, "textcleaner", "noop"))
	reg := storedRegistry(t, src, nil)

	p, err := reg.Get("my.clean")
	require.NoError(t, err)
	assert.Equal(t, "my.clean", p.PipelineName)
	assert.Equal(t, []string{"text_cleaner", "noop"}, stepNames(p))
	require.NotEmpty(t, p.Signature)
	assert.Contains(t, reg.List(), "my.clean")
	assert.Contains(t, reg.List(), "text.short", "built-ins stay listed")

	again, err := reg.Get("my.clean")
	require.NoError(t, err)
	assert.Equal(t, p.Signature, again.Signature, "signature is stable")
	assert.Same(t, p, again, "an unchanged definition is built once")

	_, err = reg.Get("my.clean@v0")
	require.NoError(t, err, "bare and @v0 resolve alike")

	src.put(storedDef("my.clean", t0.Add(time.Second), "textcleaner"))
	changed, err := reg.Get("my.clean")
	require.NoError(t, err)
	assert.NotEqual(t, p.Signature, changed.Signature, "editing the steps changes the signature")
	assert.Len(t, changed.Steps, 1)

	// Same timestamp, different steps: still rebuilt.
	src.put(storedDef("my.clean", t0.Add(time.Second), "noop"))
	again2, err := reg.Get("my.clean")
	require.NoError(t, err)
	assert.Equal(t, []string{"noop"}, stepNames(again2))

	rec, ok := pipeline.CurrentRecord(reg, "my.clean")
	require.True(t, ok)
	assert.Equal(t, again2.Signature, rec.Sig)
	assert.Contains(t, pipeline.CurrentSignatures(reg), again2.Signature, "rederive covers stored pipelines")
}

func TestStoredPipelineArchivedAndDeletedDoNotResolve(t *testing.T) {
	t0 := time.Now().Truncate(time.Second)
	arch := storedDef("my.arch", t0, "noop")
	arch.Archived = true
	src := newMemSource(arch, storedDef("my.gone", t0, "noop"))
	reg := storedRegistry(t, src, nil)

	_, err := reg.Get("my.arch")
	require.Error(t, err)
	assert.NotContains(t, reg.List(), "my.arch")

	_, err = reg.Get("my.gone")
	require.NoError(t, err)
	src.del("my.gone")
	_, err = reg.Get("my.gone")
	require.Error(t, err, "a deleted pipeline stops resolving")
	assert.NotContains(t, reg.List(), "my.gone")
}

func TestStoredPipelineBuiltinWinsAndIsReported(t *testing.T) {
	t0 := time.Now().Truncate(time.Second)
	src := newMemSource(storedDef("text.short", t0, "noop"), storedDef("mine", t0, "noop"))
	reg := storedRegistry(t, src, nil)

	p, err := reg.Get("text.short")
	require.NoError(t, err)
	assert.NotEqual(t, []string{"noop"}, stepNames(p), "the built-in's steps run, not the stored row's")
	assert.True(t, pipeline.IsBuiltin(reg, "text.short"))
	assert.False(t, pipeline.IsBuiltin(reg, "mine"))
	assert.Equal(t, []string{"text.short"}, builtins.ShadowedPipelines(reg))
}

func TestStoredPipelineInstalledStep(t *testing.T) {
	t0 := time.Now().Truncate(time.Second)
	def := storedDef("my.mask", t0, "textcleaner", "pii-mask")
	def.Steps[1].Config = map[string]any{"mode": "strict"}
	def.Sandbox = &storage.SandboxConfig{Enabled: true, IsolationLevel: "container",
		ResourceLimits: &storage.ResourceLimitsConfig{Timeout: "45s"}}
	src := newMemSource(def)
	ext := &fakeExternal{installed: map[string]bool{"pii-mask": true}}
	reg := storedRegistry(t, src, ext)

	p, err := reg.Get("my.mask")
	require.NoError(t, err)
	assert.Equal(t, []string{"text_cleaner", "pii-mask"}, stepNames(p))
	require.Len(t, ext.built, 1)
	assert.Equal(t, "pii-mask", ext.built[0].Step)
	assert.Equal(t, map[string]any{"mode": "strict"}, ext.built[0].Config)
	assert.Equal(t, "container", ext.built[0].Isolation, "sandbox raises isolation")
	require.NotNil(t, ext.built[0].Restrict)
	assert.True(t, ext.built[0].Restrict.NoNetwork)
	assert.Equal(t, 45*time.Second, ext.built[0].Restrict.Timeout)
	assert.Zero(t, ext.built[0].Timeout, "the sandbox caps the timeout, it does not set the insert's")
	assert.Empty(t, ext.built[0].OnError, "on_error keeps the insert_steps default")
}

func TestStoredPipelineMissingInstalledStepNamed(t *testing.T) {
	t0 := time.Now().Truncate(time.Second)
	src := newMemSource(storedDef("my.mask", t0, "noop", "pii-mask"))
	reg := storedRegistry(t, src, nil)

	_, err := reg.Get("my.mask")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "pii-mask")
	assert.ErrorIs(t, err, builtins.ErrStepNotInstalled)
	assert.True(t, pipeline.IsPermanent(err), "a definition that does not build is not retried")
}

// A pod resolves a versioned name through Definition as the registry does.
func TestStoredDefinitionHandlesVersionedNames(t *testing.T) {
	t0 := time.Now().Truncate(time.Second)
	reg := storedRegistry(t, newMemSource(storedDef("my.v", t0, "noop")), nil)
	for _, name := range []string{"my.v", "my.v@v0"} {
		def, ok := builtins.StoredDefinition(reg, name)
		require.True(t, ok, name)
		assert.Equal(t, "my.v", def.Name)
	}
	_, ok := builtins.StoredDefinition(reg, "my.v@v1")
	assert.False(t, ok)
	_, ok = builtins.StoredDefinition(reg, "text.short")
	assert.False(t, ok, "a built-in has no stored definition")
}

func TestStoredPipelineBuiltinStepRefusesConfig(t *testing.T) {
	t0 := time.Now().Truncate(time.Second)
	d := storedDef("my.cfg", t0, "noop")
	d.Steps[0].Config = map[string]any{"x": 1}
	reg := storedRegistry(t, newMemSource(d), nil)
	_, err := reg.Get("my.cfg")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "noop")
}

func TestDefinitionSource(t *testing.T) {
	t0 := time.Now().Truncate(time.Second)
	reg := storedRegistry(t, builtins.DefinitionSource([]storage.Pipeline{storedDef("my.env", t0, "noop")}), nil)
	_, err := reg.Get("my.env")
	require.NoError(t, err)
	_, err = reg.Get("my.other")
	require.Error(t, err)
}

// A built-in left out for a missing provider is still a built-in: a stored
// row with its name does not resolve, is not listed, does not touch the
// baselines and is reported as shadowed.
func TestStoredPipelineNamedAfterUnavailableBuiltin(t *testing.T) {
	t0 := time.Now().Truncate(time.Second)
	src := newMemSource(storedDef("video.full", t0, "noop"))
	opts := builtins.BuildOpts{}
	base, err := builtins.ConfiguredRegistryWithOpts(opts)
	require.NoError(t, err)
	_, unavailable := pipeline.UnavailableReason(base, "video.full")
	require.True(t, unavailable, "test needs video.full left out")
	want := pipeline.Baselines(base)["video.full"]
	require.NotEmpty(t, want)
	reg := builtins.WithStored(base, src, opts)

	_, err = reg.Get("video.full")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "needs video", "the built-in's own reason is kept")
	assert.NotContains(t, reg.List(), "video.full")
	assert.Equal(t, want, pipeline.Baselines(reg)["video.full"], "the stored row does not replace the baseline")
	assert.True(t, pipeline.IsBuiltin(reg, "video.full"))
	assert.True(t, pipeline.IsBuiltin(reg, "video.full@v0"))
	assert.Equal(t, []string{"video.full"}, builtins.ShadowedPipelines(reg))
	_, ok := builtins.StoredDefinition(reg, "video.full")
	assert.False(t, ok)
}
