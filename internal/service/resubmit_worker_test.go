package service

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// rsWorkerEnv is a resubmit env whose service seals with a memory key,
// and a drain that settles one job through a worker wired as dpkms
// serve wires it (key provider, job scope, run observer).
func rsWorkerEnv(t *testing.T, drv storage.StorageDriver) (*rsEnv, func(id string) *storage.Job, *jobs.WorkerPool) {
	t.Helper()
	kp, err := keys.NewMemory("k1")
	require.NoError(t, err)
	pipes := pipeline.DefaultRegistry()
	pipes.Upsert("text.short", &pipeline.Pipeline{PipelineName: "text.short"})
	svc := NewWithOptions(drv, jobs.NewQueue(drv.Jobs()), pipes, search.NewEngine(drv), "", nil, []Option{WithKeyProvider(kp)}, config.Config{})
	clk := &admissionClock{now: time.Now().UTC().Truncate(time.Second)}
	svc.SetAdmissionClock(clk.Now)
	pool := jobs.NewWorkerPool(svc.Queue, svc.Pipes, drv, 1, nil, config.JobsConfig{
		PollInterval: 20 * time.Millisecond, StaleTimeout: 30 * time.Minute, MaxRetries: 3, MaxHops: 5,
	})
	pool.SetKeyProvider(kp, nil)
	pool.SetJobScope(svc.JobScope(asSystemCtx))
	pool.SetRunObserver(svc)
	svc.SetRuntimeSources(nil, pool.RunCounters)
	drain := func(id string) *storage.Job {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		go func() {
			for ctx.Err() == nil {
				if got, _ := svc.Queue.Get(ctx, id); got != nil && (got.Status == storage.JobCompleted || got.Status == storage.JobFailed) {
					cancel()
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
		}()
		_ = pool.Start(ctx)
		got, err := svc.Queue.Get(context.Background(), id)
		require.NoError(t, err)
		require.Equal(t, storage.JobCompleted, got.Status, got.Error)
		return got
	}
	return &rsEnv{t: t, svc: svc, drv: drv, clk: clk}, drain, pool
}

// The worker applies a pending job's amendment to its result on
// completion and blanks it in the same write.
func RunResubmitWorkerApplies(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	e, drain, _ := rsWorkerEnv(t, newDriver(t))
	first := e.submit(ownerCtx(), rsBody)
	e.submit(ownerCtx(), rsWith(rsBody, func(r *AnalyzeRequest) { r.Note = "second"; r.Hints = []string{"later"} }))
	done := drain(first.JobID)
	obj := e.object(done.ResultID)
	assert.Equal(t, "first\n\nsecond", obj.InboxNote)
	assert.Subset(t, userLabels(obj.Tags), []string{"otters", "later"})
	assert.True(t, e.amendment(first.JobID).IsZero(), "completion blanks the amendment it applied")
}

// lateAmendJobs amends the job once, just before the worker's first
// conditional completion: the completion finds the sequence moved and
// applies the newer amendment.
type lateAmendJobs struct {
	storage.JobStore
	once sync.Once
}

func (j *lateAmendJobs) CompleteAmended(ctx context.Context, id, resultID string, seq int64) (bool, error) {
	j.once.Do(func() {
		a, cur, err := j.Amendment(ctx, id)
		if err == nil {
			a.Notes = append(a.Notes, "late")
			_, _ = j.Amend(ctx, id, a, cur, "")
		}
	})
	return j.JobStore.CompleteAmended(ctx, id, resultID, seq)
}

type lateAmendDriver struct {
	storage.StorageDriver
	jobs *lateAmendJobs
}

func (d lateAmendDriver) Jobs() storage.JobStore { return d.jobs }

func RunResubmitWorkerSequenceMoved(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	base := newDriver(t)
	e, drain, _ := rsWorkerEnv(t, lateAmendDriver{StorageDriver: base, jobs: &lateAmendJobs{JobStore: base.Jobs()}})
	first := e.submit(ownerCtx(), rsBody)
	e.submit(ownerCtx(), rsWith(rsBody, func(r *AnalyzeRequest) { r.Note = "second" }))
	done := drain(first.JobID)
	assert.Equal(t, "first\n\nsecond\n\nlate", e.object(done.ResultID).InboxNote)
	assert.True(t, e.amendment(first.JobID).IsZero())
}

// The worker drops an amendment when the result ends up sealed: the job
// asks for encryption, or the object it is part of was sealed after
// admission. The note stays as the request left it, the drop is
// counted, and the warning carries no content.
func RunResubmitWorkerDrops(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	e, drain, pool := rsWorkerEnv(t, newDriver(t))
	sealed := e.createKeyed(rsBody, func(j *storage.Job) { j.UserEncrypt = true })
	ok, err := e.drv.Jobs().Amend(context.Background(), sealed, storage.JobAmendment{Notes: []string{"dropped secret"}}, 0, "")
	require.NoError(t, err)
	require.True(t, ok)
	done := drain(sealed)
	obj := e.object(done.ResultID)
	assert.True(t, obj.Encrypted)
	assert.NotContains(t, obj.InboxNote, "dropped secret")
	assert.True(t, e.amendment(sealed).IsZero())
	assert.Equal(t, int64(1), pool.RunCounters().AmendmentsDropped)

	now := e.clk.Now()
	require.NoError(t, e.drv.Objects().Create(context.Background(), &storage.KnowledgeObject{ID: "page", Type: "url",
		RawContent: "the page", Source: "https://example.com/page", Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now}))
	e.clk.Advance(time.Second)
	attached := rsWith(rsBody, func(r *AnalyzeRequest) { r.AttachTo = "page"; r.Content = "an attached capture" })
	first := e.submit(ownerCtx(), attached)
	res := e.submit(ownerCtx(), rsWith(attached, func(r *AnalyzeRequest) { r.Note = "dropped secret" }))
	require.Equal(t, ResubmitUpdated, res.Resubmit)
	page := e.object("page")
	page.Encrypted = true
	require.NoError(t, e.drv.Objects().Update(context.Background(), page))
	done = drain(first.JobID)
	assert.Equal(t, "first", e.object(done.ResultID).InboxNote, "the note stays byte-identical")
	assert.True(t, e.amendment(first.JobID).IsZero())
	assert.Equal(t, int64(2), pool.RunCounters().AmendmentsDropped)

	stats, err := e.svc.JobStats(ownerCtx())
	require.NoError(t, err)
	require.NotNil(t, stats.Window1h)
	assert.Equal(t, int64(2), stats.Window1h.AmendmentsDropped)
	assert.Equal(t, int64(1), stats.Window1h.DedupUpdated)

	out := logs.String()
	assert.Contains(t, out, `"reason":"sealed"`)
	assert.Contains(t, out, sealed)
	assert.Contains(t, out, first.JobID)
	assert.NotContains(t, out, "dropped secret")
	assert.Equal(t, 2, strings.Count(out, "amendment dropped"))
}

func TestResubmitWorkerApplies(t *testing.T)       { RunResubmitWorkerApplies(t, sqliteDriver) }
func TestResubmitWorkerSequenceMoved(t *testing.T) { RunResubmitWorkerSequenceMoved(t, sqliteDriver) }
func TestResubmitWorkerDrops(t *testing.T)         { RunResubmitWorkerDrops(t, sqliteDriver) }
