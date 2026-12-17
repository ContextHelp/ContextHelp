package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/admission"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// embedNeed is a step that needs the embedder.
type embedNeed struct{ pipeline.BaseContract }

func (embedNeed) Name() string { return "test_embed_need" }
func (embedNeed) Run(_ context.Context, d *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	return d, nil
}

// openEmbedder fails embedder calls until b's embedder breaker opens.
func openEmbedder(t *testing.T, b *providers.Breakers) {
	t.Helper()
	for i := 0; i < 50 && b.Embedder().Snapshot().State != providers.BreakerOpen; i++ {
		ctx := providers.WithRunGuard(context.Background(), b.NewRun())
		_ = providers.GuardEmbed(ctx, func(context.Context) error { return errors.New("connection refused") })
	}
	require.Equal(t, providers.BreakerOpen, b.Embedder().Snapshot().State)
}

// A replay of a failed job whose embedder breaker is open is refused
// (provider unavailable, Retry-After the cooldown left, at most 30 s)
// and the job stays failed: ten replays re-run it zero times. Once the
// breaker closes, one replay re-runs it.
func TestReplayWhileProviderDown(t *testing.T) {
	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	svc.Pipes.Upsert("embed.test", &pipeline.Pipeline{PipelineName: "embed.test", Steps: []pipeline.PipelineStep{
		embedNeed{pipeline.NewBaseContract(pipeline.StepContract{Resources: []string{pipeline.ResourceEmbedding}})},
	}})
	bclk := &breakerClock{now: clk.Now()}
	b := providers.NewBreakers(providers.BreakersOptions{Clock: bclk})
	t.Cleanup(b.Close)
	svc.SetRuntimeSources(b, nil)

	ctx := ownerCtx()
	req := AnalyzeRequest{Content: "needs vectors", Type: "text", Source: "cli", Pipeline: "embed.test", IdempotencyKey: "r3"}
	first, err := svc.SubmitAnalyze(ctx, req)
	require.NoError(t, err)
	require.NoError(t, svc.store.Jobs().Fail(context.Background(), first.JobID, "embedder down"))
	openEmbedder(t, b)
	openUntil := b.Embedder().Snapshot().OpenUntil

	for i := 0; i < 10; i++ {
		_, err := svc.SubmitAnalyze(ctx, req)
		var pu *admission.ProviderUnavailableError
		require.ErrorAs(t, err, &pu, "replay %d", i)
		assert.True(t, admission.Refused(err))
		assert.Equal(t, providers.BreakerEmbedder, pu.Provider)
		assert.True(t, pu.OpenUntil.Equal(openUntil.UTC()))
		assert.Greater(t, pu.RetryAfter, time.Duration(0))
		assert.LessOrEqual(t, pu.RetryAfter, ReplayProviderWait)
	}
	job, err := svc.store.Jobs().Get(context.Background(), first.JobID)
	require.NoError(t, err)
	assert.Equal(t, storage.JobFailed, job.Status)
	assert.Zero(t, job.ReplayCount)
	stats, err := svc.JobStats(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 10, stats.Window1h.ReplaysDeferred)
	assert.Zero(t, stats.Window1h.Replays)

	// However far off the breaker half-opens, the wait asked is 30 s at
	// most.
	clk.Advance(-2 * time.Minute)
	_, err = svc.SubmitAnalyze(ctx, req)
	var far *admission.ProviderUnavailableError
	require.ErrorAs(t, err, &far)
	assert.Equal(t, ReplayProviderWait, far.RetryAfter)
	clk.Advance(2 * time.Minute)

	// A job of a pipeline that needs no provider replays meanwhile.
	plain := AnalyzeRequest{Content: "no vectors", Type: "text", Source: "cli", Pipeline: "text.short", IdempotencyKey: "r3-plain"}
	p, err := svc.SubmitAnalyze(ctx, plain)
	require.NoError(t, err)
	require.NoError(t, svc.store.Jobs().Fail(context.Background(), p.JobID, "x"))
	_, err = svc.SubmitAnalyze(ctx, plain)
	require.NoError(t, err)

	bclk.advance(time.Hour) // past the cooldown: half-open, the probe free
	_, err = svc.SubmitAnalyze(ctx, req)
	require.NoError(t, err)
	job, err = svc.store.Jobs().Get(context.Background(), first.JobID)
	require.NoError(t, err)
	assert.Equal(t, storage.JobPending, job.Status)
	assert.Equal(t, 1, job.ReplayCount)
}

// Outside a running server (no breakers lent) a replay is never held
// back for providers.
func TestReplayNoBreakersOutsideServer(t *testing.T) {
	svc := admittedService(t, newAdmissionClock())
	assert.NoError(t, svc.providersReadyFor(ownerCtx(), "missing"))
}

// jobGetFailDriver answers every job lookup by id with err.
type jobGetFailDriver struct {
	storage.StorageDriver
	err error
}

func (d jobGetFailDriver) Jobs() storage.JobStore {
	return jobGetFailJobs{JobStore: d.StorageDriver.Jobs(), err: d.err}
}

type jobGetFailJobs struct {
	storage.JobStore
	err error
}

func (j jobGetFailJobs) Get(context.Context, string) (*storage.Job, error) { return nil, j.err }

// In a running server, a replay whose job is gone is not held back for
// providers (the re-run answers the missing job), but a failing job
// lookup refuses it with that error rather than re-running blind.
func TestReplayProviderCheckLookupErrors(t *testing.T) {
	b := providers.NewBreakers(providers.BreakersOptions{})
	t.Cleanup(b.Close)

	svc := admittedService(t, newAdmissionClock())
	svc.SetRuntimeSources(b, nil)
	assert.NoError(t, svc.providersReadyFor(ownerCtx(), "missing"))

	boom := errors.New("disk I/O error")
	failing := serviceOn(t, jobGetFailDriver{StorageDriver: sqliteDriver(t), err: boom})
	failing.SetRuntimeSources(b, nil)
	err := failing.providersReadyFor(ownerCtx(), "any")
	require.ErrorIs(t, err, boom)
	assert.False(t, admission.Refused(err))
}

// breakerClock is a settable clock for the provider breakers.
type breakerClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *breakerClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *breakerClock) advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// An explicit retry of a failed job is not refused while the job's
// provider is down: the job goes back to pending at once and the worker's
// breaker defers it at start. Only a replay by idempotency key is held
// back.
func TestRetryJobWhileProviderDown(t *testing.T) {
	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	svc.Pipes.Upsert("embed.test", &pipeline.Pipeline{PipelineName: "embed.test", Steps: []pipeline.PipelineStep{
		embedNeed{pipeline.NewBaseContract(pipeline.StepContract{Resources: []string{pipeline.ResourceEmbedding}})},
	}})
	b := providers.NewBreakers(providers.BreakersOptions{Clock: &breakerClock{now: clk.Now()}})
	t.Cleanup(b.Close)
	svc.SetRuntimeSources(b, nil)

	ctx := ownerCtx()
	req := AnalyzeRequest{Content: "needs vectors", Type: "text", Source: "cli", Pipeline: "embed.test", IdempotencyKey: "retry-down"}
	first, err := svc.SubmitAnalyze(ctx, req)
	require.NoError(t, err)
	require.NoError(t, svc.store.Jobs().Fail(context.Background(), first.JobID, "embedder down"))
	openEmbedder(t, b)

	_, err = svc.SubmitAnalyze(ctx, req)
	var pu *admission.ProviderUnavailableError
	require.ErrorAs(t, err, &pu, "a replay is refused")

	require.NoError(t, svc.RetryJob(ctx, first.JobID), "an explicit retry is not")
	job, err := svc.store.Jobs().Get(context.Background(), first.JobID)
	require.NoError(t, err)
	assert.Equal(t, storage.JobPending, job.Status)
	stats, err := svc.JobStats(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 1, stats.Window1h.ReplaysDeferred, "only the replay was deferred")
}
