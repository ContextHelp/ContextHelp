//go:build unix

package steps_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/steps"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

type recordRunner struct{ got steps.Invocation }

func (r *recordRunner) Run(_ context.Context, inv steps.Invocation) (steps.Result, error) {
	r.got = inv
	return steps.Result{Stdout: []byte(`{"object":{}}` + "\n")}, nil
}

func containerStep(t *testing.T, f *fixture, sb *storage.SandboxConfig) (*recordRunner, error) {
	t.Helper()
	rec := &recordRunner{}
	cat, err := steps.LoadCatalog(context.Background(), f.store, steps.Runners{Process: rec, Container: rec})
	require.NoError(t, err)
	cat.WorkRoot = t.TempDir()
	ins, err := steps.StoredStepInsert(sb, storage.StepRef{Name: "net"})
	if err != nil {
		return nil, err
	}
	s, err := cat.Step("my.pl", ins)
	if err != nil {
		return nil, err
	}
	_, err = s.Run(context.Background(), draft())
	return rec, err
}

// An enabled sandbox runs the step under container isolation, network
// off whatever the manifest declares, and the stricter of the manifest's
// and the sandbox's memory, CPU and timeout.
func TestStoredSandboxTightensTheManifest(t *testing.T) {
	f := newFixture(t)
	f.install(t, "net", skill("net",
		"network: true",
		"container_image: img:1",
		"resource_requirements:",
		"  max_memory: 128MB",
		"  max_cpu: \"4\"",
		"  timeout: 1m",
	), "cat")

	rec, err := containerStep(t, f, &storage.SandboxConfig{Enabled: true, IsolationLevel: "container",
		ResourceLimits: &storage.ResourceLimitsConfig{MaxMemory: "1GB", MaxCPU: "0.5", Timeout: "10s"}})
	require.NoError(t, err)
	assert.False(t, rec.got.Network, "sandbox cuts the network the manifest asks for")
	assert.EqualValues(t, 128*1000*1000, rec.got.Limits.MaxMemory, "the looser sandbox memory does not raise the manifest's")
	assert.InDelta(t, 0.5, rec.got.Limits.MaxCPU, 1e-9, "the stricter sandbox CPU wins")
	assert.Equal(t, 10*time.Second, rec.got.Timeout)
	assert.Equal(t, "img:1", rec.got.Image)
	assert.Equal(t, "false", rec.got.Env["SANDBOX_NETWORK"])
	assert.Equal(t, "container", rec.got.Env["SANDBOX_ISOLATION_LEVEL"])

	// Without a sandbox the manifest alone applies.
	rec, err = containerStep(t, f, nil)
	require.NoError(t, err)
	assert.True(t, rec.got.Network, "no sandbox: the manifest's network stands")
}

// What the runner cannot enforce or grant is an error, never ignored.
func TestStoredStepInsertRefusesWhatItCannotEnforce(t *testing.T) {
	ref := storage.StepRef{Name: "net"}
	for name, sb := range map[string]*storage.SandboxConfig{
		"process isolation":    {Enabled: true, IsolationLevel: "process"},
		"write allowed":        {Enabled: true, Filesystem: &storage.FilesystemSandboxConfig{WriteAllowed: true}},
		"limits when disabled": {ResourceLimits: &storage.ResourceLimitsConfig{MaxMemory: "1GB"}},
		"fs when disabled":     {Filesystem: &storage.FilesystemSandboxConfig{ReadOnly: true}},
		"isolation when off":   {IsolationLevel: "container"},
		"unparseable timeout":  {Enabled: true, ResourceLimits: &storage.ResourceLimitsConfig{Timeout: "soon"}},
	} {
		_, err := steps.StoredStepInsert(sb, ref)
		assert.Error(t, err, name)
	}
	for name, sb := range map[string]*storage.SandboxConfig{
		"none":     nil,
		"disabled": {},
		"read-only filesystem": {Enabled: true, IsolationLevel: "container",
			Filesystem: &storage.FilesystemSandboxConfig{ReadOnly: true}},
	} {
		_, err := steps.StoredStepInsert(sb, ref)
		assert.NoError(t, err, name)
	}
}

// A sandbox on a step with no container_image fails the build: the limits
// cannot be held without a container.
func TestStoredSandboxNeedsContainerImage(t *testing.T) {
	f := newFixture(t)
	f.install(t, "net", skill("net"), "cat")
	_, err := containerStep(t, f, &storage.SandboxConfig{Enabled: true})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "container_image")
}
