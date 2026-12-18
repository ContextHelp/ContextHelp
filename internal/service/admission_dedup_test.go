package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/admission"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// serviceOn is newTestService over driver.
func serviceOn(t *testing.T, driver storage.StorageDriver) *Service {
	t.Helper()
	pipes := pipeline.DefaultRegistry()
	pipes.Upsert("text.short", &pipeline.Pipeline{PipelineName: "text.short"})
	svc := New(driver, jobs.NewQueue(driver.Jobs()), pipes, search.NewEngine(driver), "", nil)
	svc.Installer.Reserved = builtins.IsStepName
	return svc
}

func sqliteDriver(t *testing.T) storage.StorageDriver { return storageutil.NewTestDriver(t) }

func jobTotal(t *testing.T, svc *Service) int {
	t.Helper()
	_, total, err := svc.ListJobs(ownerCtx(), storage.JobFilter{})
	require.NoError(t, err)
	return total
}

func keyed(i int, req AnalyzeRequest) AnalyzeRequest {
	req.IdempotencyKey = fmt.Sprintf("idem-%d", i)
	return req
}

var sameBody = AnalyzeRequest{Content: "the same text", Type: "text", Source: "cli"}

// Dup storm: 50 identical submits with 50 fresh idempotency keys make
// one job; the other 49 are answered with it. A different note is a new
// job, a failed job in the window is answered failed and not re-run,
// and from the window's end an identical request runs again.
func TestAdmissionDupStorm(t *testing.T) {
	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	ctx := principalCtx(t, "prn_a")
	first, err := svc.SubmitAnalyze(ctx, keyed(0, sameBody))
	require.NoError(t, err)
	require.Empty(t, first.Deduplicated)
	clk.Advance(2 * time.Minute)
	for i := 1; i < 50; i++ {
		res, err := svc.SubmitAnalyze(ctx, keyed(i, sameBody))
		require.NoError(t, err)
		assert.Equal(t, first.JobID, res.JobID)
		assert.Equal(t, DeduplicatedContent, res.Deduplicated)
		assert.Equal(t, 120, res.DuplicateAgeS)
	}
	assert.Equal(t, 1, jobTotal(t, svc))

	noted := sameBody
	noted.Note = "another note"
	other, err := svc.SubmitAnalyze(ctx, keyed(100, noted))
	require.NoError(t, err)
	assert.Empty(t, other.Deduplicated)
	assert.NotEqual(t, first.JobID, other.JobID)

	forced := sameBody
	forced.Force = true
	f, err := svc.SubmitAnalyze(ctx, keyed(101, forced))
	require.NoError(t, err)
	assert.Empty(t, f.Deduplicated, "--no-dedup runs it")

	// A failed job in the window is the answer, as it is.
	require.NoError(t, svc.store.Jobs().Fail(context.Background(), first.JobID, "boom"))
	res, err := svc.SubmitAnalyze(ctx, keyed(102, sameBody))
	require.NoError(t, err)
	assert.Equal(t, first.JobID, res.JobID)
	job, err := svc.store.Jobs().Get(context.Background(), first.JobID)
	require.NoError(t, err)
	assert.Equal(t, storage.JobFailed, job.Status)
	assert.Zero(t, job.ReplayCount)

	clk.Advance(7*time.Minute + 59*time.Second) // 9:59 after the first
	res, err = svc.SubmitAnalyze(ctx, keyed(103, sameBody))
	require.NoError(t, err)
	assert.Equal(t, first.JobID, res.JobID)
	clk.Advance(time.Second) // 10:00
	res, err = svc.SubmitAnalyze(ctx, keyed(104, sameBody))
	require.NoError(t, err)
	assert.Empty(t, res.Deduplicated)
	assert.NotEqual(t, first.JobID, res.JobID)
}

// Two unresolved callers sending identical content get two jobs, and
// neither answer names the other's job.
func TestAdmissionDedupUnresolvedCallers(t *testing.T) {
	svc := newTestService(t)
	a := sharing.WithViewer(context.Background(), sharing.Viewer{})
	b := sharing.WithViewer(context.Background(), sharing.Viewer{})
	ra, err := svc.SubmitAnalyze(a, sameBody)
	require.NoError(t, err)
	rb, err := svc.SubmitAnalyze(b, sameBody)
	require.NoError(t, err)
	assert.NotEqual(t, ra.JobID, rb.JobID)
	assert.Empty(t, rb.Deduplicated)
	assert.Equal(t, 2, jobTotal(t, svc))
}

// Another principal's identical request is never the answer.
func TestAdmissionDedupPerPrincipal(t *testing.T) {
	svc := newTestService(t)
	ra, err := svc.SubmitAnalyze(principalCtx(t, "prn_a"), sameBody)
	require.NoError(t, err)
	rb, err := svc.SubmitAnalyze(principalCtx(t, "prn_b"), sameBody)
	require.NoError(t, err)
	assert.NotEqual(t, ra.JobID, rb.JobID)
	assert.Empty(t, rb.Deduplicated)
}

// enqueue is its own kind: the same body to analyze then to enqueue is
// two jobs; to enqueue twice is one.
func TestAdmissionPipelinesEnqueueDedupKind(t *testing.T) {
	svc := newTestService(t)
	ctx := principalCtx(t, "prn_a")
	a, err := svc.SubmitAnalyze(ctx, sameBody)
	require.NoError(t, err)
	e1, err := svc.EnqueueSubmission(ctx, sameBody)
	require.NoError(t, err)
	assert.NotEqual(t, a.JobID, e1.JobID)
	assert.Empty(t, e1.Deduplicated)
	e2, err := svc.EnqueueSubmission(ctx, sameBody)
	require.NoError(t, err)
	assert.Equal(t, e1.JobID, e2.JobID)
	assert.Equal(t, DeduplicatedContent, e2.Deduplicated)
	assert.Equal(t, 2, jobTotal(t, svc))
}

// No key for data, metadata or force: two identical requests are two
// jobs. In-process callers compute no key either: two syncs of one feed
// are two jobs.
func TestAdmissionDedupOff(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	for name, req := range map[string]AnalyzeRequest{
		"data":     {Content: "d", Type: "text", Source: "cli", Data: map[string]any{"k": 1}},
		"metadata": {Content: "m", Type: "text", Source: "cli", Metadata: map[string]any{"k": 1}},
		"force":    {Content: "f", Type: "text", Source: "cli", Force: true},
	} {
		r1, err := svc.EnqueueSubmission(ctx, req)
		require.NoError(t, err, name)
		r2, err := svc.EnqueueSubmission(ctx, req)
		require.NoError(t, err, name)
		assert.NotEqual(t, r1.JobID, r2.JobID, name)
	}
	r1, err := svc.AnalyzeSubmission(ctx, sameBody)
	require.NoError(t, err)
	r2, err := svc.AnalyzeSubmission(ctx, sameBody)
	require.NoError(t, err)
	assert.NotEqual(t, r1.JobID, r2.JobID, "in-process callers are not deduplicated")
}

// Captures: an identical page is answered; adding or changing expires_at
// is a new job; two items with the same content and different sources
// are two jobs.
func TestAdmissionDedupCaptures(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	page := CapturePageWire{URL: "https://example.com/p", Content: "page text"}
	p1, err := svc.SubmitCapture(ctx, page)
	require.NoError(t, err)
	p2, err := svc.SubmitCapture(ctx, page)
	require.NoError(t, err)
	assert.Equal(t, p1.JobID, p2.JobID)
	assert.Equal(t, DeduplicatedContent, p2.Deduplicated)

	exp := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	withExpiry := page
	withExpiry.ExpiresAt = &exp
	p3, err := svc.SubmitCapture(ctx, withExpiry)
	require.NoError(t, err)
	assert.Empty(t, p3.Deduplicated)
	sameWindow := exp.Add(time.Minute)
	withExpiry.ExpiresAt = &sameWindow
	p4, err := svc.SubmitCapture(ctx, withExpiry)
	require.NoError(t, err)
	assert.Equal(t, p3.JobID, p4.JobID, "an expiry in the same dedup window keys alike")
	nextWindow := exp.Add(DedupWindow)
	withExpiry.ExpiresAt = &nextWindow
	p5, err := svc.SubmitCapture(ctx, withExpiry)
	require.NoError(t, err)
	assert.Empty(t, p5.Deduplicated)
	assert.NotEqual(t, p3.JobID, p5.JobID)

	list := &ItemList{URL: "https://example.com/list"}
	i1, err := svc.CaptureItem(ctx, CaptureItemWire{Content: "item text", Source: "https://example.com/i/1", List: list})
	require.NoError(t, err)
	i2, err := svc.CaptureItem(ctx, CaptureItemWire{Content: "item text", Source: "https://example.com/i/2", List: list})
	require.NoError(t, err)
	assert.NotEqual(t, i1.JobID, i2.JobID)
	assert.True(t, i2.Accepted())
	i3, err := svc.CaptureItem(ctx, CaptureItemWire{Content: "item text", Source: "https://example.com/i/2", List: list})
	require.NoError(t, err)
	assert.Equal(t, i2.JobID, i3.JobID)
	assert.False(t, i3.Accepted(), "a dedup answer is a 200")
}

// The key is computed after the lookup token: 1000 page captures in one
// second compute at most 600 keys.
func TestAdmissionHashAfterH1(t *testing.T) {
	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	var computed atomic.Int64
	orig := captureDedupKey
	captureDedupKey = func(w any) string { computed.Add(1); return orig(w) }
	t.Cleanup(func() { captureDedupKey = orig })
	ctx := principalCtx(t, "prn_a")
	refused := 0
	for i := 0; i < 1000; i++ {
		_, err := svc.SubmitCapture(ctx, CapturePageWire{URL: "https://example.com/p", Content: "same page"})
		if err != nil {
			rateLimited(t, err, admission.ScopePrincipalLookup)
			refused++
		}
	}
	assert.Equal(t, 400, refused)
	assert.LessOrEqual(t, computed.Load(), int64(LookupsPerMinute))
}

// countingDriver counts the job lookups a submission makes.
type countingDriver struct {
	storage.StorageDriver
	lookups *atomic.Int64
}

func (d countingDriver) Jobs() storage.JobStore {
	return countingJobs{JobStore: d.StorageDriver.Jobs(), lookups: d.lookups}
}

type countingJobs struct {
	storage.JobStore
	lookups *atomic.Int64
}

func (j countingJobs) GetByIdempotencyKey(ctx context.Context, principal, key string) (*storage.Job, error) {
	j.lookups.Add(1)
	return j.JobStore.GetByIdempotencyKey(ctx, principal, key)
}

func (j countingJobs) FindByDedupKey(ctx context.Context, principal, key string, since time.Time) (*storage.Job, error) {
	j.lookups.Add(1)
	return j.JobStore.FindByDedupKey(ctx, principal, key, since)
}

// Repeat loop: 1000 identical submits with fresh idempotency keys in one
// second make one job, 599 dedup answers and 400 lookup refusals, and
// only the 600 admitted calls look anything up; 30 s later 300 more are
// answered.
func TestAdmissionPipelinesEnqueueRepeat(t *testing.T) {
	var lookups atomic.Int64
	clk := newAdmissionClock()
	svc := serviceOn(t, countingDriver{StorageDriver: sqliteDriver(t), lookups: &lookups})
	svc.SetAdmissionClock(clk.Now)
	ctx := principalCtx(t, "prn_a")
	var jobID string
	dedup, refused := 0, 0
	for i := 0; i < 1000; i++ {
		res, err := svc.EnqueueSubmission(ctx, keyed(i, sameBody))
		switch {
		case err != nil:
			rateLimited(t, err, admission.ScopePrincipalLookup)
			refused++
		case res.Deduplicated != "":
			assert.Equal(t, jobID, res.JobID)
			dedup++
		default:
			require.Empty(t, jobID, "a second job")
			jobID = res.JobID
		}
	}
	assert.Equal(t, 599, dedup)
	assert.Equal(t, 400, refused)
	assert.Equal(t, 1, jobTotal(t, svc))
	// Each admitted call: one idempotency lookup and one dedup lookup.
	assert.Equal(t, int64(2*LookupsPerMinute), lookups.Load())
	clk.Advance(30 * time.Second)
	for i := 0; i < 300; i++ {
		res, err := svc.EnqueueSubmission(ctx, keyed(2000+i, sameBody))
		require.NoError(t, err)
		assert.Equal(t, jobID, res.JobID)
	}
}

// RunDedupStorage runs the content-dedup scenarios that need store
// parity: the stored key is the HMAC under the process key, a new key
// runs an identical request again, concurrent identical submits make one
// job, and the sweep clears keys past the window.
func RunDedupStorage(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	t.Run("stored as HMAC", func(t *testing.T) {
		svc := serviceOn(t, newDriver(t))
		k := []byte("0123456789abcdef0123456789abcdef")
		svc.setDedupHMACKey(k)
		ctx := principalCtx(t, "prn_a")
		res, err := svc.SubmitAnalyze(ctx, sameBody)
		require.NoError(t, err)
		plain, ok := dedupKeyAnalyze(dedupKindAnalyze, sameBody)
		require.True(t, ok)
		m := hmac.New(sha256.New, k)
		m.Write([]byte(plain))
		since := time.Now().Add(-time.Hour)
		got, err := svc.store.Jobs().FindByDedupKey(context.Background(), "prn_a", hex.EncodeToString(m.Sum(nil)), since)
		require.NoError(t, err)
		require.NotNil(t, got, "stored value is HMAC(k, key)")
		assert.Equal(t, res.JobID, got.ID)
		got, err = svc.store.Jobs().FindByDedupKey(context.Background(), "prn_a", plain, since)
		require.NoError(t, err)
		assert.Nil(t, got, "the plain key is never stored")
		svc.setDedupHMACKey([]byte("another process key, 32 bytes!!"))
		again, err := svc.SubmitAnalyze(ctx, sameBody)
		require.NoError(t, err)
		assert.Empty(t, again.Deduplicated, "a new process key runs it again")
	})
	t.Run("concurrent", func(t *testing.T) {
		// Each lookup answers only after a wait, so every submit has read
		// the store before any inserts unless the lookups are serialized.
		svc := serviceOn(t, slowLookupDriver{StorageDriver: newDriver(t)})
		ctx := principalCtx(t, "prn_a")
		var wg sync.WaitGroup
		ids := make([]string, 20)
		errs := make([]error, 20)
		for i := range ids {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				res, err := svc.SubmitAnalyze(ctx, keyed(i, sameBody))
				ids[i], errs[i] = res.JobID, err
			}(i)
		}
		wg.Wait()
		for i := range ids {
			require.NoError(t, errs[i])
			assert.Equal(t, ids[0], ids[i])
		}
		assert.Equal(t, 1, jobTotal(t, svc))
	})
	t.Run("retention", func(t *testing.T) {
		svc := serviceOn(t, newDriver(t))
		clk := &admissionClock{now: time.Now().UTC().Truncate(time.Second)}
		svc.SetAdmissionClock(clk.Now)
		ctx := principalCtx(t, "prn_a")
		_, err := svc.SubmitAnalyze(ctx, sameBody)
		require.NoError(t, err)
		stored := svc.admit().storedDedupKey(mustKey(t, sameBody))
		clk.Advance(DedupWindow - time.Second)
		_, err = svc.SweepDedupKeys(context.Background())
		require.NoError(t, err)
		got, err := svc.store.Jobs().FindByDedupKey(context.Background(), "prn_a", stored, time.Time{})
		require.NoError(t, err)
		require.NotNil(t, got, "inside the window the key stays")
		clk.Advance(2 * time.Second)
		n, err := svc.SweepDedupKeys(context.Background())
		require.NoError(t, err)
		assert.Equal(t, int64(1), n)
		got, err = svc.store.Jobs().FindByDedupKey(context.Background(), "prn_a", stored, time.Time{})
		require.NoError(t, err)
		assert.Nil(t, got, "past the window the sweep clears the key")
	})
}

// slowLookupDriver delays each dedup lookup's answer: the lookup has
// read the store before the wait, so without the per-key lock every
// concurrent submit reads its miss before any of them inserts.
type slowLookupDriver struct{ storage.StorageDriver }

func (d slowLookupDriver) Jobs() storage.JobStore { return slowLookupJobs{d.StorageDriver.Jobs()} }

type slowLookupJobs struct{ storage.JobStore }

func (j slowLookupJobs) FindByDedupKey(ctx context.Context, principal, key string, since time.Time) (*storage.Job, error) {
	got, err := j.JobStore.FindByDedupKey(ctx, principal, key, since)
	time.Sleep(20 * time.Millisecond)
	return got, err
}

func mustKey(t *testing.T, req AnalyzeRequest) string {
	t.Helper()
	k, ok := dedupKeyAnalyze(dedupKindAnalyze, req)
	require.True(t, ok)
	return k
}

func TestDedupKeyStoredAsHMAC(t *testing.T) { RunDedupStorage(t, sqliteDriver) }
