package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/runtime/domain"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

type installedMask struct{}

func (installedMask) Has(name string) bool { return name == "pii-mask" }
func (installedMask) Step(string, config.StepInsert) (pipeline.PipelineStep, error) {
	return nil, errors.New("not built in this test")
}

// newStoredService is a service over the registry the daemon runs: the
// built-ins plus the store's stored pipelines, with pii-mask installed.
func newStoredService(t *testing.T) (*Service, storage.StorageDriver, pipeline.Registry) {
	t.Helper()
	driver := storageutil.NewTestDriver(t)
	now := time.Now()
	require.NoError(t, driver.Steps().Create(context.Background(), &storage.RegisteredStep{
		Name: "pii-mask", Source: "local", Path: t.TempDir(), InstalledAt: now, UpdatedAt: now,
		Metadata: &storage.StepMetadata{Name: "pii-mask", Execution: &storage.StepExecution{
			Type: "external", Executable: "pii-mask", ExecutableSHA256: strings.Repeat("0", 64),
		}},
	}))
	opts := builtins.BuildOpts{External: installedMask{}}
	base, err := builtins.ConfiguredRegistryWithOpts(opts)
	require.NoError(t, err)
	reg := builtins.WithStored(base, builtins.StoreSource(driver.Pipelines()), opts)
	q := jobs.NewQueue(driver.Jobs())
	q.SetPipelineValidator(func(name string) error { _, err := reg.Get(name); return err })
	svc := NewWithOptions(driver, q, reg, search.NewEngine(driver), "", nil,
		[]Option{WithReservedStepNames(builtins.IsStepName)})
	return svc, driver, reg
}

func asPrincipal(scopes ...authn.Scope) context.Context {
	return authn.WithPrincipal(ownerCtx(), &authn.Principal{ID: "prn_x", Kind: "person", Scopes: scopes})
}

// A pipeline that names an installed step runs that step's code, so
// creating it takes the scope that installs steps; a built-in-only one
// keeps admin:pipelines alone. No principal (CLI, private instance) is
// the operator.
func TestCreatePipelineInstalledStepNeedsAdminSteps(t *testing.T) {
	svc, _, _ := newStoredService(t)
	installed := CreatePipelineRequest{Name: "my.masked", Steps: `[{"name":"textcleaner"},{"name":"pii-mask"}]`}
	builtin := CreatePipelineRequest{Name: "my.plain", Steps: `[{"name":"textcleaner"}]`}

	_, err := svc.CreatePipeline(asPrincipal(authn.ScopeAdminPipelines), installed)
	require.ErrorIs(t, err, ErrInstalledStepScope)
	assert.Contains(t, err.Error(), "pii-mask")
	assert.Contains(t, err.Error(), string(authn.ScopeAdminSteps))
	_, gerr := svc.GetPipeline(ownerCtx(), "my.masked")
	require.Error(t, gerr, "a refused pipeline is not stored")

	_, err = svc.CreatePipeline(asPrincipal(authn.ScopeAdminPipelines), builtin)
	require.NoError(t, err, "built-in-only keeps today's scope")

	_, err = svc.CreatePipeline(asPrincipal(authn.ScopeAdminPipelines, authn.ScopeAdminSteps), installed)
	require.NoError(t, err)

	installed.Name = "my.masked2"
	_, err = svc.CreatePipeline(ownerCtx(), installed)
	require.NoError(t, err, "no principal is the operator")
}

// Built-in step config is refused at create (config applies to installed
// steps), as is an unknown step; both with a clear error.
func TestCreatePipelineValidatesSteps(t *testing.T) {
	svc, _, _ := newStoredService(t)
	_, err := svc.CreatePipeline(ownerCtx(), CreatePipelineRequest{Name: "my.cfg", Steps: `[{"name":"noop","config":{"a":1}}]`})
	require.ErrorIs(t, err, domain.ErrValidation)
	_, err = svc.CreatePipeline(ownerCtx(), CreatePipelineRequest{Name: "my.typo", Steps: `[{"name":"nope-step"}]`})
	require.ErrorIs(t, err, domain.ErrValidation)
	assert.Contains(t, err.Error(), "nope-step")
}

// Created, enqueued by name, deleted: the registry-backed service sees a
// stored pipeline as stored (deletable, not protected) and a built-in as
// protected.
func TestStoredPipelineLifecycleThroughService(t *testing.T) {
	svc, _, reg := newStoredService(t)
	ctx := ownerCtx()
	_, err := svc.CreatePipeline(ctx, CreatePipelineRequest{Name: "my.life", Steps: `[{"name":"noop"}]`})
	require.NoError(t, err)
	_, err = reg.Get("my.life")
	require.NoError(t, err)

	id, err := svc.Enqueue(ctx, AnalyzeRequest{Content: "hello", Type: "text", Pipeline: "my.life"})
	require.NoError(t, err, "enqueue by stored name")
	require.NotEmpty(t, id)

	_, err = svc.CreatePipeline(ctx, CreatePipelineRequest{Name: "my.life", Steps: `[{"name":"noop"}]`})
	require.ErrorIs(t, err, domain.ErrConflict, "a taken stored name is a conflict, not protected")

	_, err = svc.CreatePipeline(ctx, CreatePipelineRequest{Name: "text.short", Steps: `[{"name":"noop"}]`})
	require.ErrorIs(t, err, ErrProtectedPipeline)

	require.ErrorContains(t, svc.DeletePipeline(ctx, "text.short"), "PROTECTED")
	require.NoError(t, svc.DeletePipeline(ctx, "my.life"), "a stored pipeline resolves in the registry yet is deletable")
	_, err = reg.Get("my.life")
	require.Error(t, err)
	_, err = svc.Enqueue(ctx, AnalyzeRequest{Content: "hello", Type: "text", Pipeline: "my.life"})
	require.ErrorIs(t, err, ErrPipelineNotFound)

	_, err = svc.CreatePipeline(ctx, CreatePipelineRequest{Name: "my.arch", Steps: `[{"name":"noop"}]`})
	require.NoError(t, err)
	require.NoError(t, svc.ArchivePipeline(ctx, "my.arch"))
	_, err = svc.Enqueue(ctx, AnalyzeRequest{Content: "hello", Type: "text", Pipeline: "my.arch"})
	require.Error(t, err)
}

func TestCreateDetectorValidates(t *testing.T) {
	svc, _, _ := newStoredService(t)
	ctx := ownerCtx()
	_, err := svc.CreatePipeline(ctx, CreatePipelineRequest{Name: "my.det", Steps: `[{"name":"noop"}]`})
	require.NoError(t, err)

	ok := DetectorCreateRequest{Kind: storage.DetectorKindURLPattern, Name: "n", PipelineName: "my.det", Pattern: `github\.com`, Priority: 1}
	_, err = svc.CreateDetector(ctx, ok)
	require.NoError(t, err, "a stored pipeline is a valid target")

	bad := []struct {
		name string
		mut  func(*DetectorCreateRequest)
		want string
	}{
		{"content_test kind is gone", func(r *DetectorCreateRequest) { r.Kind = "content_test" }, "content_test"},
		{"unknown kind", func(r *DetectorCreateRequest) { r.Kind = "bogus" }, "bogus"},
		{"empty kind", func(r *DetectorCreateRequest) { r.Kind = "" }, "kind"},
		{"regex does not compile", func(r *DetectorCreateRequest) { r.Pattern = "(" }, "pattern"},
		{"pipeline missing", func(r *DetectorCreateRequest) { r.PipelineName = "my.nope" }, "my.nope"},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			req := ok
			tc.mut(&req)
			_, err := svc.CreateDetector(ctx, req)
			require.ErrorIs(t, err, domain.ErrValidation)
			assert.Contains(t, err.Error(), tc.want)
		})
	}

	require.NoError(t, svc.ArchivePipeline(ctx, "my.det"))
	_, err = svc.CreateDetector(ctx, ok)
	require.ErrorIs(t, err, domain.ErrValidation, "an archived target is refused")
}
