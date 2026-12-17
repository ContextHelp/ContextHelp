package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/admission"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// seedPending stores n pending jobs admitted under scope ("" for jobs
// created outside admission), as a paused worker would leave them.
func seedPending(t *testing.T, svc *Service, scope string, n int) []string {
	t.Helper()
	now := time.Now().UTC()
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("seed-%s-%d-%d", scope, i, now.UnixNano())
		require.NoError(t, svc.store.Jobs().Create(context.Background(), &storage.Job{
			ID: ids[i], Type: "ingest:text", Status: storage.JobPending, Payload: "p", Pipeline: "text.short",
			MaxRetries: 3, CreatedAt: now, UpdatedAt: now, AdmissionScope: scope,
		}))
	}
	return ids
}

// settle completes len(ids) pending jobs, oldest first, as a worker
// draining the queue.
func settle(t *testing.T, svc *Service, ids []string) {
	t.Helper()
	for range ids {
		job, err := svc.store.Jobs().AcquireNext(context.Background())
		require.NoError(t, err)
		require.NotNil(t, job)
		require.NoError(t, svc.store.Jobs().Complete(context.Background(), job.ID, ""))
	}
}

// fill submits n distinct requests through /pipelines/enqueue's service
// entry under ctx, half a second apart.
func fill(ctx context.Context, t *testing.T, svc *Service, clk *admissionClock, from, n int) {
	t.Helper()
	for i := from; i < from+n; i++ {
		_, err := svc.EnqueueSubmission(ctx, distinct(i))
		require.NoError(t, err, "submit %d", i)
		clk.Advance(500 * time.Millisecond)
	}
}

func principalPending(t *testing.T, err error, pending int) {
	t.Helper()
	rl := rateLimited(t, err, admission.ScopePrincipalPending)
	assert.Equal(t, PrincipalMaxPending, rl.Limit)
	assert.Equal(t, pending, rl.Pending)
	assert.Equal(t, PendingRetryAfter, rl.RetryAfter)
}

func overloaded(t *testing.T, err error) {
	t.Helper()
	var ov *admission.OverloadedError
	require.ErrorAs(t, err, &ov)
	assert.Equal(t, PendingRetryAfter, ov.RetryAfter)
	assert.Equal(t, MaxPending, ov.MaxPending)
}

// One principal at its share is refused; another is not, and the
// instance is still below its limit. Two principals at their share fill
// the instance: a third is refused with 503, the owner and the watcher
// are not.
func TestAdmissionPipelinesEnqueueSecondPrincipal(t *testing.T) {
	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	a, b, c := principalCtx(t, "prn_a"), principalCtx(t, "prn_b"), principalCtx(t, "prn_c")
	fill(a, t, svc, clk, 0, PrincipalMaxPending)
	_, err := svc.EnqueueSubmission(a, distinct(1000))
	principalPending(t, err, PrincipalMaxPending)

	_, err = svc.EnqueueSubmission(b, distinct(1001))
	require.NoError(t, err, "another principal is admitted")
	fill(b, t, svc, clk, 2000, PrincipalMaxPending-1)
	assert.Equal(t, MaxPending, jobTotal(t, svc))

	_, err = svc.EnqueueSubmission(c, distinct(3000))
	overloaded(t, err)
	_, err = svc.EnqueueSubmission(ownerCtx(), distinct(3001))
	require.NoError(t, err, "the owner is not refused by the instance limit")
	_, err = svc.EnqueueSubmission(admission.WithSystemCaller(ownerCtx(), "watcher"), distinct(3002))
	require.NoError(t, err, "a system caller is not refused by the instance limit")
}

// Overload has hysteresis: refused from 500 pending until the count
// drops below 400. Jobs created outside admission count toward it.
// Dedup and idempotency answers are still served while overloaded.
func TestAdmissionOverloadRecovery(t *testing.T) {
	svc := newTestService(t)
	c := principalCtx(t, "prn_c")
	keyedReq := distinct(1)
	keyedReq.IdempotencyKey = "k-1"
	first, err := svc.EnqueueSubmission(c, keyedReq)
	require.NoError(t, err)
	dup, err := svc.EnqueueSubmission(c, sameBody)
	require.NoError(t, err)

	ids := seedPending(t, svc, "", MaxPending-2)
	_, err = svc.EnqueueSubmission(c, distinct(2))
	overloaded(t, err)

	again, err := svc.EnqueueSubmission(c, keyedReq)
	require.NoError(t, err, "an idempotency answer is served under overload")
	assert.Equal(t, first.JobID, again.JobID)
	res, err := svc.EnqueueSubmission(c, sameBody)
	require.NoError(t, err, "a dedup answer is served under overload")
	assert.Equal(t, dup.JobID, res.JobID)

	settle(t, svc, ids[:MaxPending-RecoverPending]) // 400 pending
	_, err = svc.EnqueueSubmission(c, distinct(3))
	overloaded(t, err)
	settle(t, svc, ids[:1]) // 399
	_, err = svc.EnqueueSubmission(c, distinct(4))
	require.NoError(t, err, "below the recovery mark the instance admits again")
	_, err = svc.EnqueueSubmission(c, distinct(5))
	require.NoError(t, err, "still recovered at 400 until it reaches 500 again")
}

// Every job-creating path checks the caller's share: at 250 pending
// under its scope, each is refused with 429 principal_pending, and the
// refusal leaves nothing behind (triage puts the item back, a failed job
// stays failed with its counters).
func TestAdmissionPendingShareEveryPath(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	obj, err := svc.CaptureToInbox(ctx, InboxCaptureRequest{Content: "an inbox item", Type: "text"})
	require.NoError(t, err)
	stored, err := svc.CaptureToInbox(ctx, InboxCaptureRequest{Content: "an object to reprocess", Type: "text"})
	require.NoError(t, err)
	keyed := distinct(1)
	keyed.IdempotencyKey = "k-replay"
	failed, err := svc.EnqueueSubmission(ctx, keyed)
	require.NoError(t, err)
	job, err := svc.store.Jobs().AcquireNext(context.Background())
	require.NoError(t, err)
	require.NoError(t, svc.store.Jobs().Fail(context.Background(), job.ID, "boom"))
	require.Equal(t, failed.JobID, job.ID)

	seedPending(t, svc, "owner", PrincipalMaxPending)
	paths := map[string]func() error{
		"analyze": func() error { _, err := svc.SubmitAnalyze(ctx, distinct(2)); return err },
		"enqueue": func() error { _, err := svc.EnqueueSubmission(ctx, distinct(3)); return err },
		"capture": func() error {
			_, err := svc.SubmitCapture(ctx, CapturePageWire{URL: "https://example.com/p", Content: "x"})
			return err
		},
		"importer": func() error {
			_, err := svc.RunImporter(ctx, ImporterSlack, ImporterRunRequest{ExportDir: "/x"})
			return err
		},
		"triage":    func() error { _, err := svc.TriageInbox(ctx, obj.ID, TriageRequest{}); return err },
		"reprocess": func() error { _, err := svc.ReprocessObject(ctx, stored.ID, "tagger"); return err },
		"retry":     func() error { return svc.RetryJob(ctx, failed.JobID) },
		"replay":    func() error { _, err := svc.EnqueueSubmission(ctx, keyed); return err },
	}
	for name, call := range paths {
		err := call()
		t.Run(name, func(t *testing.T) { principalPending(t, err, PrincipalMaxPending) })
	}
	got, err := svc.store.Objects().Get(context.Background(), obj.ID)
	require.NoError(t, err)
	assert.Equal(t, "inbox", got.Status, "a refused triage puts the item back")
	j, err := svc.store.Jobs().Get(context.Background(), failed.JobID)
	require.NoError(t, err)
	assert.Equal(t, storage.JobFailed, j.Status)
	assert.Zero(t, j.ReplayCount)
	assert.Zero(t, j.RetryCount)
	assert.Equal(t, PrincipalMaxPending, pendingIn(t, svc, "owner"), "nothing was enqueued")
}

func pendingIn(t *testing.T, svc *Service, scope string) int {
	t.Helper()
	c, err := svc.store.Jobs().PendingCounts(context.Background(), scope, time.Now())
	require.NoError(t, err)
	return c.InScope
}

// Shares are per scope key: unresolved callers share one; a principal
// whose ID is the text "unresolved" has its own; an admitted triage job
// counts toward its caller's share.
func TestAdmissionPendingShareScopes(t *testing.T) {
	svc := newTestService(t)
	seedPending(t, svc, "unresolved", PrincipalMaxPending)
	u1 := sharing.WithViewer(context.Background(), sharing.Viewer{})
	_, err := svc.SubmitAnalyze(u1, distinct(1))
	principalPending(t, err, PrincipalMaxPending)
	_, err = svc.SubmitAnalyze(principalCtx(t, "unresolved"), distinct(2))
	require.NoError(t, err)

	obj, err := svc.CaptureToInbox(ownerCtx(), InboxCaptureRequest{Content: "triage me", Type: "text"})
	require.NoError(t, err)
	before := pendingIn(t, svc, "owner")
	_, err = svc.TriageInbox(ownerCtx(), obj.ID, TriageRequest{})
	require.NoError(t, err)
	assert.Equal(t, before+1, pendingIn(t, svc, "owner"))
}
