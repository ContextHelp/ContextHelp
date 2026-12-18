package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// settleJob moves job id to status: failed or cancelled.
func settleJob(t *testing.T, svc *Service, id string, status storage.JobStatus) {
	t.Helper()
	ctx := context.Background()
	switch status {
	case storage.JobFailed:
		require.NoError(t, svc.store.Jobs().Fail(ctx, id, "boom"))
	case storage.JobCancelled:
		require.NoError(t, svc.store.Jobs().Cancel(ctx, id))
	default:
		t.Fatalf("settleJob: %s", status)
	}
}

// A dedup answer naming a failed or cancelled job says so: the status is
// on the answer, replayed is false, and the job is not re-run. A live
// job's dedup answer carries no status.
func TestDedupHitOnEndedJobCarriesItsStatus(t *testing.T) {
	for _, status := range []storage.JobStatus{storage.JobFailed, storage.JobCancelled} {
		t.Run(string(status), func(t *testing.T) {
			svc := newTestService(t)
			ctx := ownerCtx()

			first, err := svc.SubmitAnalyze(ctx, sameBody)
			require.NoError(t, err)
			live, err := svc.SubmitAnalyze(ctx, sameBody)
			require.NoError(t, err)
			assert.Equal(t, DeduplicatedContent, live.Deduplicated)
			assert.Empty(t, live.Status, "a pending job's dedup answer has no status")
			assert.Nil(t, live.Rerun)

			settleJob(t, svc, first.JobID, status)
			res, err := svc.SubmitAnalyze(ctx, sameBody)
			require.NoError(t, err)
			assert.Equal(t, first.JobID, res.JobID)
			assert.Equal(t, DeduplicatedContent, res.Deduplicated)
			assert.Equal(t, string(status), res.Status)
			require.NotNil(t, res.Rerun)
			assert.False(t, *res.Rerun)
			job, err := svc.store.Jobs().Get(context.Background(), first.JobID)
			require.NoError(t, err)
			assert.Equal(t, status, job.Status, "not re-run")
			assert.Zero(t, job.ReplayCount)

			page := CapturePageWire{URL: "https://example.com/p", Content: "page " + string(status)}
			p1, err := svc.SubmitCapture(ctx, page)
			require.NoError(t, err)
			settleJob(t, svc, p1.JobID, status)
			p2, err := svc.SubmitCapture(ctx, page)
			require.NoError(t, err)
			assert.Equal(t, p1.JobID, p2.JobID)
			assert.Equal(t, string(status), p2.Status)

			item := CaptureItemWire{Content: "item " + string(status), Source: "https://example.com/i/1", List: &ItemList{URL: "https://example.com/list"}}
			i1, err := svc.CaptureItem(ctx, item)
			require.NoError(t, err)
			settleJob(t, svc, i1.JobID, status)
			i2, err := svc.CaptureItem(ctx, item)
			require.NoError(t, err)
			assert.Equal(t, i1.JobID, i2.JobID)
			assert.Equal(t, string(status), i2.Status)
			assert.False(t, i2.Accepted())

			enq := sameBody
			enq.Content = "enqueued " + string(status)
			e1, err := svc.EnqueueSubmission(ctx, enq)
			require.NoError(t, err)
			settleJob(t, svc, e1.JobID, status)
			e2, err := svc.EnqueueSubmission(ctx, enq)
			require.NoError(t, err)
			assert.Equal(t, e1.JobID, e2.JobID)
			assert.Equal(t, string(status), e2.Status)
		})
	}
}
