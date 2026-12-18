package service

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/admission"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// admissionClock is a settable clock for admission tests.
type admissionClock struct {
	mu  sync.Mutex
	now time.Time
}

func newAdmissionClock() *admissionClock {
	return &admissionClock{now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
}

func (c *admissionClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *admissionClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// admittedService is a test service whose admission runs on clk.
func admittedService(t *testing.T, clk *admissionClock) *Service {
	t.Helper()
	svc := newTestService(t)
	svc.SetAdmissionClock(clk.Now)
	return svc
}

func rateLimited(t *testing.T, err error, scope string) *admission.RateLimitedError {
	t.Helper()
	var rl *admission.RateLimitedError
	require.ErrorAs(t, err, &rl)
	assert.Equal(t, scope, rl.Scope)
	assert.GreaterOrEqual(t, rl.RetryAfter, time.Millisecond)
	return rl
}

func distinct(i int) AnalyzeRequest {
	return AnalyzeRequest{Content: fmt.Sprintf("item %d", i), Type: "text", Source: "cli", Force: true}
}

// A gate never accepts a ticket admitLookup did not make: the zero
// ticket is refused by every gate and nothing is enqueued.
func TestAdmissionZeroTicketRefused(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	job := &storage.Job{ID: "j1", Type: "ingest:text", Pipeline: "text.short", Status: storage.JobPending, MaxRetries: 3}
	assert.ErrorIs(t, svc.enqueueAdmitted(ctx, admitTicket{}, job), errZeroTicket)
	_, err := svc.rerunAdmitted(ctx, admitTicket{}, "j1", rerunRetry)
	assert.ErrorIs(t, err, errZeroTicket)
	_, err = svc.enqueueReprocessAdmitted(ctx, admitTicket{}, "obj", "tags")
	assert.ErrorIs(t, err, errZeroTicket)
	assert.ErrorIs(t, svc.admitStore(ctx, admitTicket{}), errZeroTicket)
	_, err = svc.analyzeAdmitted(ctx, admitTicket{}, distinct(1))
	assert.ErrorIs(t, err, errZeroTicket)
	_, total, err := svc.ListJobs(ctx, storage.JobFilter{})
	require.NoError(t, err)
	assert.Zero(t, total)
}

// Scope keys are (class, id) pairs: the owner, a system caller, the
// unresolved callers and a principal whose ID is the text "unresolved"
// each hold their own lookup bucket; a restricted viewer carrying a
// system mark keeps its principal key.
func TestAdmissionScopeKeys(t *testing.T) {
	unresolved := sharing.WithViewer(context.Background(), sharing.Viewer{})
	cases := map[string]struct {
		ctx  context.Context
		want string
	}{
		"owner":                  {ownerCtx(), "owner"},
		"no viewer":              {context.Background(), "owner"},
		"system":                 {admission.WithSystemCaller(ownerCtx(), "watcher"), "system:watcher"},
		"unresolved":             {unresolved, "unresolved"},
		"principal unresolved":   {principalCtx(t, "unresolved"), "principal:unresolved"},
		"principal":              {principalCtx(t, "prn_a"), "principal:prn_a"},
		"restricted with a mark": {admission.WithSystemCaller(principalCtx(t, "prn_a"), "watcher"), "principal:prn_a"},
	}
	for name, c := range cases {
		assert.Equal(t, c.want, scopeOf(c.ctx).String(), name)
	}

	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	order := []string{"owner", "system", "unresolved", "principal unresolved"}
	// Drain the owner's lookups: the other three are not touched.
	for i := 0; i < LookupsPerMinute; i++ {
		_, err := svc.admitLookup(cases["owner"].ctx, pathAnalyze)
		require.NoError(t, err)
	}
	_, err := svc.admitLookup(cases["owner"].ctx, pathAnalyze)
	rateLimited(t, err, admission.ScopePrincipalLookup)
	for _, name := range order[1:] {
		tk, err := svc.admitLookup(cases[name].ctx, pathAnalyze)
		require.NoError(t, err, name)
		assert.Equal(t, cases[name].want, tk.scope.String(), name)
	}
}

// Every admitted job records its caller's scope key.
func TestAdmissionScopeRecordedOnJobs(t *testing.T) {
	svc := newTestService(t)
	for ctx, want := range map[context.Context]string{
		ownerCtx():               "owner",
		principalCtx(t, "prn_a"): "principal:prn_a",
		admission.WithSystemCaller(ownerCtx(), "watcher"): "system:watcher",
	} {
		id, err := svc.Analyze(ctx, distinct(len(want)))
		require.NoError(t, err)
		job, err := svc.store.Jobs().Get(context.Background(), id)
		require.NoError(t, err)
		assert.Equal(t, want, job.AdmissionScope)
	}
}

// The lookup rule: every call to a job-creating path takes a token at
// its entry; at 600 a minute the 601st call is refused before anything
// is looked up, and tokens come back with time.
func TestAdmissionLookupBucket(t *testing.T) {
	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	ctx := principalCtx(t, "prn_a")
	req := AnalyzeRequest{Content: "same", Type: "text", Source: "cli", IdempotencyKey: "k", Force: true}
	first, err := svc.Enqueue(ctx, req)
	require.NoError(t, err)
	for i := 1; i < LookupsPerMinute; i++ {
		id, err := svc.Enqueue(ctx, req)
		require.NoError(t, err)
		require.Equal(t, first, id)
	}
	refused := 0
	for i := 0; i < 400; i++ {
		_, err := svc.Enqueue(ctx, req)
		rl := rateLimited(t, err, admission.ScopePrincipalLookup)
		assert.Equal(t, LookupsPerMinute, rl.Limit)
		refused++
	}
	assert.Equal(t, 400, refused)
	clk.Advance(30 * time.Second)
	for i := 0; i < LookupsPerMinute/2; i++ {
		_, err := svc.Enqueue(ctx, req)
		require.NoError(t, err, "token %d after 30 s", i)
	}
	_, err = svc.Enqueue(ctx, req)
	rateLimited(t, err, admission.ScopePrincipalLookup)
}

// Each job-creating entry takes the lookup token first: with the bucket
// empty, every one is refused and nothing is created or read.
func TestAdmissionEveryEntryTakesALookup(t *testing.T) {
	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	ctx := ownerCtx()
	for i := 0; i < LookupsPerMinute; i++ {
		_, err := svc.admitLookup(ctx, pathAnalyze)
		require.NoError(t, err)
	}
	entries := map[string]func() error{
		"analyze": func() error { _, err := svc.AnalyzeSubmission(ctx, distinct(1)); return err },
		"enqueue": func() error { _, err := svc.Enqueue(ctx, distinct(2)); return err },
		"capture": func() error {
			_, err := svc.SubmitCapture(ctx, CapturePageWire{URL: "https://example.com/p", Content: "x"})
			return err
		},
		"item": func() error {
			_, err := svc.CaptureItem(ctx, CaptureItemWire{Content: "x", List: &ItemList{URL: "https://example.com/l"}})
			return err
		},
		"inbox":     func() error { _, err := svc.CaptureToInbox(ctx, InboxCaptureRequest{Content: "x"}); return err },
		"triage":    func() error { _, err := svc.TriageInbox(ctx, "missing", TriageRequest{}); return err },
		"reprocess": func() error { _, err := svc.ReprocessObject(ctx, "missing", "tags"); return err },
		"retry":     func() error { return svc.RetryJob(ctx, "missing") },
		"feed sync": func() error { _, err := svc.SyncFeed(ctx, "missing"); return err },
		"feeds":     func() error { _, err := svc.SyncAllFeeds(ctx); return err },
		"batch":     func() error { _, err := svc.CreateBatch(ctx, `{"content":"x","type":"text"}`, "jsonl"); return err },
		"importer": func() error {
			_, err := svc.RunImporter(ctx, ImporterSlack, ImporterRunRequest{ExportDir: "/x", DryRun: true})
			return err
		},
	}
	for name, call := range entries {
		err := call()
		var rl *admission.RateLimitedError
		if assert.True(t, errors.As(err, &rl), "%s: %v", name, err) {
			assert.Equal(t, admission.ScopePrincipalLookup, rl.Scope, name)
		}
	}
	_, total, err := svc.ListJobs(ctx, storage.JobFilter{})
	require.NoError(t, err)
	assert.Zero(t, total)
}
