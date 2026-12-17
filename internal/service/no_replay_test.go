package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// failKeyed submits req under key and fails the job it made.
func failKeyed(ctx context.Context, t *testing.T, svc *Service, req AnalyzeRequest, submit func(context.Context, AnalyzeRequest) (AnalyzeResult, error)) string {
	t.Helper()
	res, err := submit(ctx, req)
	require.NoError(t, err)
	require.NoError(t, svc.store.Jobs().Fail(context.Background(), res.JobID, "provider down"))
	return res.JobID
}

// A resend marked NoReplay whose key names a failed job gets that job as
// it is, Status failed and not re-run; a resend without it re-runs the
// job, as before. Every path keyed by idempotency key behaves alike.
func TestNoReplayKeepsFailedJob(t *testing.T) {
	for name, submit := range map[string]func(*Service) func(context.Context, AnalyzeRequest) (AnalyzeResult, error){
		"analyze": func(s *Service) func(context.Context, AnalyzeRequest) (AnalyzeResult, error) { return s.SubmitAnalyze },
		"enqueue": func(s *Service) func(context.Context, AnalyzeRequest) (AnalyzeResult, error) {
			return s.EnqueueSubmission
		},
	} {
		t.Run(name, func(t *testing.T) {
			svc := admittedService(t, newAdmissionClock())
			ctx := principalCtx(t, "prn_a")
			req := AnalyzeRequest{Content: "kept failed", Type: "text", Source: "cli", IdempotencyKey: "k1"}
			id := failKeyed(ctx, t, svc, req, submit(svc))

			again := req
			again.NoReplay = true
			res, err := submit(svc)(ctx, again)
			require.NoError(t, err)
			assert.Equal(t, id, res.JobID)
			assert.Equal(t, "failed", res.Status)
			require.NotNil(t, res.Rerun)
			assert.False(t, *res.Rerun)
			job, err := svc.store.Jobs().Get(context.Background(), id)
			require.NoError(t, err)
			assert.Equal(t, storage.JobFailed, job.Status)
			assert.Zero(t, job.ReplayCount)
			ev := svc.observed()
			assert.Zero(t, ev.window.read(ev.now()).Replays)

			res, err = submit(svc)(ctx, req)
			require.NoError(t, err)
			assert.Equal(t, id, res.JobID)
			assert.Empty(t, res.Status)
			assert.Nil(t, res.Rerun)
			job, err = svc.store.Jobs().Get(context.Background(), id)
			require.NoError(t, err)
			assert.Equal(t, storage.JobPending, job.Status)
			assert.Equal(t, 1, job.ReplayCount)
		})
	}
}

// NoReplay on a key naming a job that did not fail changes nothing: the
// job is answered as any replay is.
func TestNoReplayOnLiveJob(t *testing.T) {
	svc := admittedService(t, newAdmissionClock())
	ctx := ownerCtx()
	req := AnalyzeRequest{Content: "still pending", Type: "text", Source: "cli", IdempotencyKey: "k2"}
	first, err := svc.SubmitAnalyze(ctx, req)
	require.NoError(t, err)
	req.NoReplay = true
	res, err := svc.SubmitAnalyze(ctx, req)
	require.NoError(t, err)
	assert.Equal(t, first.JobID, res.JobID)
	assert.Empty(t, res.Status)
	assert.True(t, res.Replayed)
}

// A capture resend marked no_replay answers its failed job as it is.
func TestNoReplayCapture(t *testing.T) {
	svc := admittedService(t, newAdmissionClock())
	ctx := ownerCtx()
	w := CapturePageWire{URL: "https://example.com/p", Content: "page", CaptureSubmissionWire: CaptureSubmissionWire{IdempotencyKey: "k3"}}
	res, err := svc.SubmitCapture(ctx, w)
	require.NoError(t, err)
	require.NoError(t, svc.store.Jobs().Fail(context.Background(), res.JobID, "provider down"))
	w.NoReplay = true
	again, err := svc.SubmitCapture(ctx, w)
	require.NoError(t, err)
	assert.Equal(t, res.JobID, again.JobID)
	assert.Equal(t, "failed", again.Status)
	job, err := svc.store.Jobs().Get(context.Background(), res.JobID)
	require.NoError(t, err)
	assert.Equal(t, storage.JobFailed, job.Status)
}

// no_replay is how a request is sent, not what it asks for: it is not
// part of the content dedup key.
func TestNoReplayNotInDedupKey(t *testing.T) {
	req := AnalyzeRequest{Content: "same", Type: "text", Source: "cli"}
	a, ok := dedupKeyAnalyze(dedupKindAnalyze, req)
	require.True(t, ok)
	req.NoReplay = true
	b, ok := dedupKeyAnalyze(dedupKindAnalyze, req)
	require.True(t, ok)
	assert.Equal(t, a, b)

	body := CapturePageWire{URL: "https://example.com/p", Content: "page"}
	k1 := captureDedupKey(body)
	body.NoReplay = true
	assert.Equal(t, k1, captureDedupKey(body))
}

// An item capture's no_replay resend of a failed job carries Status
// "failed" too, and is not reported as accepted.
func TestNoReplayItemCapture(t *testing.T) {
	svc := admittedService(t, newAdmissionClock())
	ctx := ownerCtx()
	w := CaptureItemWire{Content: "an item", List: &ItemList{URL: "https://example.com/l"},
		CaptureSubmissionWire: CaptureSubmissionWire{IdempotencyKey: "k-item"}}
	res, err := svc.CaptureItem(ctx, w)
	require.NoError(t, err)
	require.True(t, res.Accepted())
	require.NoError(t, svc.store.Jobs().Fail(context.Background(), res.JobID, "provider down"))
	w.NoReplay = true
	again, err := svc.CaptureItem(ctx, w)
	require.NoError(t, err)
	assert.Equal(t, res.JobID, again.JobID)
	assert.Equal(t, "failed", again.Status)
	assert.False(t, again.Accepted())
	job, err := svc.store.Jobs().Get(context.Background(), res.JobID)
	require.NoError(t, err)
	assert.Equal(t, storage.JobFailed, job.Status)
}
