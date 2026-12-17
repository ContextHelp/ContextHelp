package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/admission"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// burst calls submit n times at one instant and counts admissions and
// refusals of scope.
func burst(t *testing.T, n int, scope string, submit func(i int) error) (admitted, refused int) {
	t.Helper()
	for i := 0; i < n; i++ {
		if err := submit(i); err != nil {
			rateLimited(t, err, scope)
			refused++
			continue
		}
		admitted++
	}
	return admitted, refused
}

// Loop: 200 distinct submits in one second from one principal → 120
// admitted, 80 refused with Retry-After; 30 s later 60 more.
func TestAdmissionPipelinesEnqueueLoop(t *testing.T) {
	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	ctx := principalCtx(t, "prn_a")
	submit := func(i int) error { _, err := svc.EnqueueSubmission(ctx, distinct(i)); return err }
	ok, no := burst(t, 200, admission.ScopePrincipal, submit)
	assert.Equal(t, PerScopePerMinute, ok)
	assert.Equal(t, 80, no)
	_, err := svc.EnqueueSubmission(ctx, distinct(999))
	rl := rateLimited(t, err, admission.ScopePrincipal)
	assert.Equal(t, PerScopePerMinute, rl.Limit)
	assert.Equal(t, time.Minute, rl.Window)
	assert.Equal(t, 500*time.Millisecond, rl.RetryAfter)
	assert.Equal(t, PerScopePerMinute, jobTotal(t, svc))

	clk.Advance(30 * time.Second)
	ok, no = burst(t, 61, admission.ScopePrincipal, func(i int) error { return submit(1000 + i) })
	assert.Equal(t, 60, ok)
	assert.Equal(t, 1, no)
}

// The instance bucket: 6 principals × 110 in one second → 600 admitted,
// 60 refused with scope instance and no counts; the owner's submits in
// the same second are admitted up to its own bucket; a system caller
// takes no instance token either.
func TestAdmissionOwnerReserveBurst(t *testing.T) {
	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	admitted, refused := 0, 0
	for p := 0; p < 6; p++ {
		ctx := principalCtx(t, fmt.Sprintf("prn_%d", p))
		for i := 0; i < 110; i++ {
			_, err := svc.EnqueueSubmission(ctx, distinct(p*1000+i))
			if err != nil {
				rl := rateLimited(t, err, admission.ScopeInstance)
				assert.Zero(t, rl.Limit)
				assert.Zero(t, rl.Pending)
				refused++
				continue
			}
			admitted++
			settle(t, svc, []string{""}) // workers keep up: only the buckets bind
		}
	}
	assert.Equal(t, InstancePerMinute, admitted)
	assert.Equal(t, 60, refused)
	for _, ctx := range []context.Context{ownerCtx(), admission.WithSystemCaller(ownerCtx(), "watcher")} {
		ok, no := burst(t, PerScopePerMinute+1, admission.ScopePrincipal, func(i int) error {
			_, err := svc.EnqueueSubmission(ctx, distinct(10000+i+len(scopeOf(ctx).String())*1000))
			return err
		})
		assert.Equal(t, PerScopePerMinute, ok, scopeOf(ctx).String())
		assert.Equal(t, 1, no)
	}
	// A refusal by the instance bucket took no token from the principal's.
	clk.Advance(6 * time.Second) // 60 instance tokens back
	ctx := principalCtx(t, "prn_5")
	ok, _ := burst(t, 60, admission.ScopeInstance, func(i int) error {
		_, err := svc.EnqueueSubmission(ctx, distinct(20000+i))
		return err
	})
	assert.Equal(t, 60, ok)
}

// The watcher at 120 a minute does not drain the owner's bucket, and
// unresolved callers share one.
func TestAdmissionBurstScopes(t *testing.T) {
	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	watcher := admission.WithSystemCaller(ownerCtx(), "watcher")
	ok, _ := burst(t, PerScopePerMinute, admission.ScopePrincipal, func(i int) error {
		_, err := svc.AnalyzeSubmission(watcher, distinct(i))
		return err
	})
	require.Equal(t, PerScopePerMinute, ok)
	_, err := svc.AnalyzeSubmission(ownerCtx(), distinct(500))
	require.NoError(t, err, "the watcher does not drain the owner")

	u1 := sharing.WithViewer(context.Background(), sharing.Viewer{})
	u2 := sharing.WithViewer(context.Background(), sharing.Viewer{})
	ok, _ = burst(t, PerScopePerMinute, admission.ScopePrincipal, func(i int) error {
		_, err := svc.SubmitAnalyze(u1, distinct(1000+i))
		return err
	})
	require.Equal(t, PerScopePerMinute, ok)
	_, err = svc.SubmitAnalyze(u2, distinct(2000))
	rateLimited(t, err, admission.ScopePrincipal)
	_, err = svc.SubmitAnalyze(principalCtx(t, "unresolved"), distinct(2001))
	require.NoError(t, err)
}

// Inbox loop: 200 distinct inbox captures in one second → 120 stored,
// 80 refused with nothing stored; none creates a pending job; at the
// instance limit the inbox still accepts (it creates no job).
func TestAdmissionInboxLoop(t *testing.T) {
	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	ctx := ownerCtx()
	before, err := svc.store.Jobs().PendingCounts(context.Background(), "", time.Now())
	require.NoError(t, err)
	ok, no := burst(t, 200, admission.ScopePrincipal, func(i int) error {
		_, err := svc.CaptureToInbox(ctx, InboxCaptureRequest{Content: fmt.Sprintf("inbox %d", i), Type: "text"})
		return err
	})
	assert.Equal(t, PerScopePerMinute, ok)
	assert.Equal(t, 80, no)
	inbox, _, err := svc.store.Objects().List(context.Background(), storage.ObjectFilter{Status: "inbox", Limit: 1000})
	require.NoError(t, err)
	assert.Len(t, inbox, PerScopePerMinute, "a refused capture stored nothing")
	after, err := svc.store.Jobs().PendingCounts(context.Background(), "", time.Now())
	require.NoError(t, err)
	assert.Equal(t, before, after, "the inbox creates no pending job")

	seedPending(t, svc, "", MaxPending)
	clk.Advance(time.Minute)
	_, err = svc.CaptureToInbox(principalCtx(t, "prn_a"), InboxCaptureRequest{Content: "at the limit", Type: "text"})
	require.NoError(t, err, "the inbox is accepted at the instance limit")
}

// Reprocess: 200 calls in one second → 120 jobs, 80 refused.
func TestAdmissionReprocess(t *testing.T) {
	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	ctx := ownerCtx()
	obj, err := svc.CaptureToInbox(ctx, InboxCaptureRequest{Content: "reprocess me", Type: "text"})
	require.NoError(t, err)
	clk.Advance(time.Minute)
	ok, no := burst(t, 200, admission.ScopePrincipal, func(int) error {
		_, err := svc.ReprocessObject(ctx, obj.ID, "tagger")
		return err
	})
	assert.Equal(t, PerScopePerMinute, ok)
	assert.Equal(t, 80, no)
	assert.Equal(t, PerScopePerMinute, pendingIn(t, svc, "owner"))
}

// Replay and retry take a token: with the bucket empty a replay through
// the idempotency key and an explicit retry are refused, the job stays
// failed with its counters unchanged.
func TestAdmissionReplayAndRetry(t *testing.T) {
	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	for name, submit := range map[string]func(context.Context, AnalyzeRequest) (string, error){
		"analyze": func(ctx context.Context, r AnalyzeRequest) (string, error) {
			res, err := svc.SubmitAnalyze(ctx, r)
			return res.JobID, err
		},
		"enqueue": func(ctx context.Context, r AnalyzeRequest) (string, error) {
			res, err := svc.EnqueueSubmission(ctx, r)
			return res.JobID, err
		},
	} {
		t.Run(name, func(t *testing.T) {
			clk.Advance(time.Hour)
			ctx := ownerCtx()
			keyed := distinct(len(name))
			keyed.IdempotencyKey = "k-" + name
			id, err := submit(ctx, keyed)
			require.NoError(t, err)
			require.NoError(t, svc.store.Jobs().Fail(context.Background(), id, "boom"))
			ok, _ := burst(t, PerScopePerMinute-1, admission.ScopePrincipal, func(i int) error {
				_, err := submit(ctx, distinct(100*len(name)+i+1000))
				return err
			})
			require.Equal(t, PerScopePerMinute-1, ok)

			_, err = submit(ctx, keyed)
			rateLimited(t, err, admission.ScopePrincipal)
			err = svc.RetryJob(ctx, id)
			rateLimited(t, err, admission.ScopePrincipal)
			j, err := svc.store.Jobs().Get(context.Background(), id)
			require.NoError(t, err)
			assert.Equal(t, storage.JobFailed, j.Status)
			assert.Zero(t, j.ReplayCount)
			assert.Zero(t, j.RetryCount)
		})
	}
}

// Importer runs, per kind, from a restricted principal at service
// level: 200 runs in one second → 120 jobs, 80 refused; 30 s later 60
// more. A dry run takes a lookup token only.
func TestAdmissionImporterRunLoop(t *testing.T) {
	reqs := map[string]ImporterRunRequest{
		ImporterSlack:   {ExportDir: "/exports/slack"},
		ImporterDiscord: {ExportFile: "/exports/discord.json"},
		ImporterDropbox: {AccessToken: "t"},
	}
	for kind, req := range reqs {
		t.Run(kind, func(t *testing.T) {
			clk := newAdmissionClock()
			svc := admittedService(t, clk)
			ctx := principalCtx(t, "prn_a")
			dry := req
			dry.DryRun = true
			for i := 0; i < 300; i++ {
				_, err := svc.RunImporter(ctx, kind, dry)
				require.NoError(t, err)
			}
			assert.Zero(t, jobTotal(t, svc), "a dry run creates no job")
			run := func(int) error { _, err := svc.RunImporter(ctx, kind, req); return err }
			ok, no := burst(t, 200, admission.ScopePrincipal, run)
			assert.Equal(t, PerScopePerMinute, ok)
			assert.Equal(t, 80, no)
			clk.Advance(30 * time.Second)
			ok, _ = burst(t, 60, admission.ScopePrincipal, run)
			assert.Equal(t, 60, ok)
		})
	}
}

// Sync all feeds with 130 active feeds and a full bucket: 120 feed.sync
// jobs, stops at the 121st with 10 not admitted and a Retry-After, one
// lookup token for the whole call. With the bucket empty nothing is
// admitted and the refusal is the error.
func TestAdmissionSyncAllFeeds(t *testing.T) {
	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	svc.Pipes.Upsert("feed.sync", &pipeline.Pipeline{PipelineName: "feed.sync"})
	ctx := ownerCtx()
	for i := 0; i < 130; i++ {
		_, err := svc.CreateFeed(ctx, fmt.Sprintf("https://example.com/feed/%d.xml", i), "rss")
		require.NoError(t, err)
	}
	res, err := svc.SyncAllFeeds(ctx)
	require.NoError(t, err)
	assert.Len(t, res.JobIDs, PerScopePerMinute)
	assert.Equal(t, 10, res.NotAdmitted)
	rl := rateLimited(t, res.Refusal, admission.ScopePrincipal)
	assert.GreaterOrEqual(t, rl.RetryAfter, 500*time.Millisecond)
	// One lookup token: LookupsPerMinute-1 more lookups pass, then none.
	for i := 0; i < LookupsPerMinute-1; i++ {
		_, err := svc.admitLookup(ctx, pathAnalyze)
		require.NoError(t, err, "lookup %d", i)
	}
	_, err = svc.admitLookup(ctx, pathAnalyze)
	rateLimited(t, err, admission.ScopePrincipalLookup)

	clk.Advance(time.Second) // lookups back, B1 at two tokens: drain them
	for i := 0; i < 2; i++ {
		_, err := svc.EnqueueSubmission(ctx, distinct(i))
		require.NoError(t, err)
	}
	none, err := svc.SyncAllFeeds(ctx)
	rateLimited(t, err, admission.ScopePrincipal)
	assert.Empty(t, none.JobIDs)
}

func jsonlRecords(from, n int) string {
	var b []byte
	for i := from; i < from+n; i++ {
		b = fmt.Appendf(b, "{\"content\":\"record %d\",\"type\":\"text\"}\n", i)
	}
	return string(b)
}

// Batch import admits records in order and stops at the first refusal:
// a 300-record batch with a full bucket enqueues 120, is partial, names
// the row to resend from and when, and marks no record failed. The row
// counts lines that failed to parse. With the bucket empty nothing is
// admitted and the refusal is the error.
func TestAdmissionBatchImport(t *testing.T) {
	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	svc.Pipes.Upsert("batch.import", &pipeline.Pipeline{PipelineName: "batch.import"})
	ctx := ownerCtx()
	content := jsonlRecords(0, 10) + "not json\n" + jsonlRecords(10, 290)
	res, err := svc.CreateBatch(ctx, content, ImportFormatJSONL)
	require.NoError(t, err)
	require.NotNil(t, res.NotAdmittedFrom)
	assert.Equal(t, PerScopePerMinute+1, *res.NotAdmittedFrom, "the row after 120 admitted records and one bad line")
	assert.Equal(t, "partial", res.Status)
	assert.Equal(t, PerScopePerMinute, res.Completed)
	assert.Equal(t, 1, res.Failed, "only the bad line failed")
	rateLimited(t, res.Refusal, admission.ScopePrincipal)
	assert.Equal(t, PerScopePerMinute, pendingIn(t, svc, "owner"))

	_, err = svc.CreateBatch(ctx, jsonlRecords(0, 5), ImportFormatJSONL)
	rateLimited(t, err, admission.ScopePrincipal)

	clk.Advance(time.Minute)
	whole, err := svc.CreateBatch(ctx, jsonlRecords(500, 100), ImportFormatJSONL)
	require.NoError(t, err)
	assert.Nil(t, whole.NotAdmittedFrom, "a batch that fits is admitted whole")
	assert.Equal(t, "completed", whole.Status)
}
