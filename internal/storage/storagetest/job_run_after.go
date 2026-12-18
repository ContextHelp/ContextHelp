package storagetest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// JobRunAfterConformance pins the job wait: a pending job whose RunAfter
// is after the claim time is not claimed; RequeueAt spends a retry and
// sets RunAfter; Defer re-pends a claimed job until RunAfter without
// spending a retry, only under the held claim; a claim clears RunAfter,
// and an operator retry or a replay clears it too.
func JobRunAfterConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	h := &jobRetryHarness{t: t, jobs: drv.Jobs()}
	ctx := context.Background()
	base := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	t.Run("requeue at holds the job until its time", func(t *testing.T) { runAfterRequeueAt(ctx, t, h, base) })
	t.Run("defer spends no retry and needs the claim", func(t *testing.T) { runAfterDefer(ctx, t, h, base) })
	t.Run("retry and replay clear the wait", func(t *testing.T) { runAfterRetryReplay(ctx, t, h, base) })
	t.Run("annotate sets the log line and keeps the state", func(t *testing.T) { runAfterAnnotate(ctx, t, h) })
	t.Run("admission scope round-trips", func(t *testing.T) { runAfterAdmissionScope(ctx, t, h) })
}

func runAfterRequeueAt(ctx context.Context, t *testing.T, h *jobRetryHarness, base time.Time) {
	h.mk("ra-requeue", 3)
	j, err := h.jobs.AcquireNextAt(ctx, base)
	if err != nil || j == nil || j.ID != "ra-requeue" {
		t.Fatalf("AcquireNextAt = %+v, %v", j, err)
	}
	at := base.Add(7 * time.Second)
	if err := h.jobs.RequeueAt(ctx, j.ID, j.Claim, at); err != nil {
		t.Fatalf("RequeueAt: %v", err)
	}
	got, _ := h.jobs.Get(ctx, j.ID)
	if got.Status != storage.JobPending || got.RetryCount != 1 {
		t.Fatalf("after RequeueAt: status %s retries %d, want pending 1", got.Status, got.RetryCount)
	}
	if got.RunAfter == nil || !got.RunAfter.Equal(at) {
		t.Fatalf("RunAfter = %v, want %v", got.RunAfter, at)
	}
	if early, err := h.jobs.AcquireNextAt(ctx, at.Add(-time.Millisecond)); err != nil || early != nil {
		t.Fatalf("claimed before its time: %+v, %v", early, err)
	}
	due, err := h.jobs.AcquireNextAt(ctx, at)
	if err != nil || due == nil || due.ID != j.ID {
		t.Fatalf("not claimed at its time: %+v, %v", due, err)
	}
	if due.RunAfter != nil {
		t.Fatalf("claim kept RunAfter %v", due.RunAfter)
	}
	h.must(h.jobs.FailClaimed(ctx, due.ID, due.Claim, "done"))
}

func runAfterDefer(ctx context.Context, t *testing.T, h *jobRetryHarness, base time.Time) {
	h.mk("ra-defer", 3)
	j, err := h.jobs.AcquireNextAt(ctx, base)
	if err != nil || j == nil || j.ID != "ra-defer" {
		t.Fatalf("AcquireNextAt = %+v, %v", j, err)
	}
	at := base.Add(30 * time.Second)
	if err := h.jobs.Defer(ctx, j.ID, "not-the-claim", at); !errors.Is(err, storage.ErrClaimLost) {
		t.Fatalf("Defer under a foreign claim: %v, want ErrClaimLost", err)
	}
	if err := h.jobs.Defer(ctx, j.ID, j.Claim, at); err != nil {
		t.Fatalf("Defer: %v", err)
	}
	got, _ := h.jobs.Get(ctx, j.ID)
	if got.Status != storage.JobPending || got.RetryCount != 0 || got.RunAfter == nil || !got.RunAfter.Equal(at) {
		t.Fatalf("after Defer: %s retries %d run_after %v", got.Status, got.RetryCount, got.RunAfter)
	}
	if early, _ := h.jobs.AcquireNextAt(ctx, base.Add(29*time.Second)); early != nil {
		t.Fatalf("deferred job claimed early: %s", early.ID)
	}
	due, _ := h.jobs.AcquireNextAt(ctx, at)
	if due == nil || due.ID != j.ID {
		t.Fatalf("deferred job not claimed at its time: %+v", due)
	}
	h.must(h.jobs.FailClaimed(ctx, due.ID, due.Claim, "boom"))
}

func runAfterRetryReplay(ctx context.Context, t *testing.T, h *jobRetryHarness, base time.Time) {
	got, _ := h.jobs.Get(ctx, "ra-defer")
	if got.Status != storage.JobFailed {
		t.Fatalf("setup: %s", got.Status)
	}
	h.must(h.jobs.Retry(ctx, "ra-defer", ""))
	got, _ = h.jobs.Get(ctx, "ra-defer")
	if got.RunAfter != nil {
		t.Fatalf("Retry kept RunAfter %v", got.RunAfter)
	}
	j, _ := h.jobs.AcquireNextAt(ctx, base)
	if j == nil {
		t.Fatal("retried job not claimable")
	}
	h.must(h.jobs.RequeueAt(ctx, j.ID, j.Claim, base.Add(time.Hour)))
	j, _ = h.jobs.AcquireNextAt(ctx, base.Add(time.Hour))
	h.must(h.jobs.FailClaimed(ctx, j.ID, j.Claim, "boom"))
	if moved, err := h.jobs.Replay(ctx, j.ID, ""); err != nil || !moved {
		t.Fatalf("Replay: %v %v", moved, err)
	}
	got, _ = h.jobs.Get(ctx, j.ID)
	if got.RunAfter != nil {
		t.Fatalf("Replay kept RunAfter %v", got.RunAfter)
	}
}

func runAfterAnnotate(ctx context.Context, t *testing.T, h *jobRetryHarness) {
	h.mk("ra-note", 3)
	h.must(h.jobs.Annotate(ctx, "ra-note", "llm unavailable: 2 calls refused or failed; enrichment incomplete"))
	got, _ := h.jobs.Get(ctx, "ra-note")
	if got.Status != storage.JobPending || got.Error != "llm unavailable: 2 calls refused or failed; enrichment incomplete" {
		t.Fatalf("after Annotate: %s %q", got.Status, got.Error)
	}
}

func runAfterAdmissionScope(ctx context.Context, t *testing.T, h *jobRetryHarness) {
	now := fixtureTime()
	h.must(h.jobs.Create(ctx, &storage.Job{
		ID: "ra-scope", Type: "ingest:text", Status: storage.JobCompleted, Payload: "x",
		Pipeline: "text.short", Source: "cli", CreatedAt: now, UpdatedAt: now,
		AdmissionScope: "principal:p1", DedupKey: "abc",
	}))
	got, _ := h.jobs.Get(ctx, "ra-scope")
	if got.AdmissionScope != "principal:p1" {
		t.Fatalf("AdmissionScope = %q", got.AdmissionScope)
	}
	if got.DedupKey != "" {
		t.Fatalf("DedupKey read back: %q", got.DedupKey)
	}
}
