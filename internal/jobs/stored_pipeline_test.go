package jobs

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// stampStep stands for an installed step: it marks the object.
type stampStep struct{ pipeline.BaseContract }

func (stampStep) Name() string { return "stamp" }
func (stampStep) Run(_ context.Context, d *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	if d.Metadata == nil {
		d.Metadata = map[string]any{}
	}
	d.Metadata["stamped"] = true
	return d, nil
}

type stampExternal struct{}

func (stampExternal) Has(name string) bool { return name == "stamp" }
func (stampExternal) Step(string, config.StepInsert) (pipeline.PipelineStep, error) {
	return stampStep{}, nil
}

func storedRegistryFor(t *testing.T, driver storage.StorageDriver) pipeline.Registry {
	t.Helper()
	opts := builtins.BuildOpts{Factory: providers.NewFactory(config.ProvidersConfig{}, nil), External: stampExternal{}}
	base, err := builtins.ConfiguredRegistryWithOpts(opts)
	require.NoError(t, err)
	return builtins.WithStored(base, builtins.StoreSource(driver.Pipelines()), opts)
}

func putStored(t *testing.T, driver storage.StorageDriver, name string, steps ...string) {
	t.Helper()
	now := time.Now().Truncate(time.Second)
	refs := make([]storage.StepRef, len(steps))
	for i, s := range steps {
		refs[i] = storage.StepRef{Name: s}
	}
	require.NoError(t, driver.Pipelines().Create(context.Background(), &storage.Pipeline{
		ID: "id-" + name, Name: name, Steps: refs, CreatedAt: now, UpdatedAt: now,
	}))
}

// A stored pipeline is enqueued by name and a worker runs its steps,
// installed one included, stamping the object with the stored
// pipeline's own derivation signature. Archiving or deleting it stops
// both.
func TestWorkerRunsStoredPipeline(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	reg := storedRegistryFor(t, driver)
	q := NewQueue(driver.Jobs())
	q.SetPipelineValidator(func(name string) error { _, err := reg.Get(name); return err })

	putStored(t, driver, "my.stamp", "textcleaner", "stamp")
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	job := &storage.Job{ID: "job-stored", Type: "ingest:text", Pipeline: "my.stamp", Payload: "some  note text", Source: "test", MaxRetries: 1, CreatedAt: now, UpdatedAt: now}
	require.NoError(t, q.Enqueue(ctx, job), "enqueue by stored name")

	pool := NewWorkerPool(q, reg, driver, 1, nil, config.JobsConfig{PollInterval: 20 * time.Millisecond, StaleTimeout: 5 * time.Minute, MaxRetries: 1, MaxHops: 5})
	runCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { _ = pool.Start(runCtx); close(done) }()
	require.Eventually(t, func() bool {
		j, err := q.Get(ctx, "job-stored")
		return err == nil && j.Status == storage.JobCompleted
	}, 15*time.Second, 50*time.Millisecond)
	cancel()
	<-done

	j, err := q.Get(ctx, "job-stored")
	require.NoError(t, err)
	obj, err := driver.Objects().Get(ctx, j.ResultID)
	require.NoError(t, err)
	assert.Equal(t, "my.stamp", obj.Pipeline)
	assert.Equal(t, true, obj.Metadata["stamped"], "the installed step ran")
	p, err := reg.Get("my.stamp")
	require.NoError(t, err)
	require.NotEmpty(t, p.Signature)
	ds, ok := driver.Objects().(storage.DerivationStore)
	require.True(t, ok)
	stale, err := ds.CountStaleDerivations(ctx, []string{p.Signature})
	require.NoError(t, err)
	assert.Zero(t, stale, "the object carries the stored pipeline's signature")
	stale, err = ds.CountStaleDerivations(ctx, []string{"my.stamp#other"})
	require.NoError(t, err)
	assert.Equal(t, 1, stale, "a changed signature makes it stale")

	// Archived: no longer resolves, enqueue refuses.
	require.NoError(t, driver.Pipelines().Archive(ctx, "my.stamp"))
	err = q.Enqueue(ctx, &storage.Job{ID: "job-arch", Type: "ingest:text", Pipeline: "my.stamp", Payload: "x", Source: "t"})
	require.ErrorIs(t, err, ErrPipelineNotFound)
	require.NoError(t, driver.Pipelines().Unarchive(ctx, "my.stamp"))
	require.NoError(t, q.Enqueue(ctx, &storage.Job{ID: "job-unarch", Type: "ingest:text", Pipeline: "my.stamp", Payload: "x", Source: "t"}))

	// Deleted: gone.
	require.NoError(t, driver.Pipelines().Delete(ctx, "my.stamp"))
	err = q.Enqueue(ctx, &storage.Job{ID: "job-del", Type: "ingest:text", Pipeline: "my.stamp", Payload: "x", Source: "t"})
	require.ErrorIs(t, err, ErrPipelineNotFound)
}

// A job already queued for a stored pipeline that is archived before a
// worker takes it fails, as it does for any archived pipeline.
func TestWorkerRefusesArchivedStoredPipelineJob(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	reg := storedRegistryFor(t, driver)
	q := NewQueue(driver.Jobs())
	putStored(t, driver, "my.later", "noop")
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	require.NoError(t, q.Enqueue(ctx, &storage.Job{ID: "job-q", Type: "ingest:text", Pipeline: "my.later", Payload: "x", Source: "t", MaxRetries: 1, CreatedAt: now, UpdatedAt: now}))
	require.NoError(t, driver.Pipelines().Archive(ctx, "my.later"))

	pool := NewWorkerPool(q, reg, driver, 1, nil, config.JobsConfig{PollInterval: 20 * time.Millisecond, StaleTimeout: 5 * time.Minute, MaxRetries: 1, MaxHops: 5})
	runCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { _ = pool.Start(runCtx); close(done) }()
	require.Eventually(t, func() bool {
		j, err := q.Get(ctx, "job-q")
		return err == nil && j.Status == storage.JobFailed
	}, 15*time.Second, 50*time.Millisecond)
	cancel()
	<-done
}
