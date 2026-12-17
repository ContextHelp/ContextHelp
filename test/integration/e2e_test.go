package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	gohttp "net/http"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"

	uri "hop.top/cite/scheme"

	"github.com/ideacrafterslabs/ctxt/internal/backoff"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/safefetch"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	httpserver "github.com/ideacrafterslabs/ctxt/internal/server/http"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// testEnv bundles a running in-process dpkms server for E2E testing.
type testEnv struct {
	URL string
	svc *service.Service
	// driver is the unscoped store the tests seed and inspect directly.
	driver storage.StorageDriver
	cancel context.CancelFunc
	done   chan error
}

func startTestEnv(t *testing.T) *testEnv {
	t.Helper()
	return startTestEnvWith(t, nil)
}

// startTestEnvWith is startTestEnv with a hook to adjust the builtin
// registry options, e.g. to supply a providers.Factory so provider-backed
// pipelines register.
func startTestEnvWith(t *testing.T, tune func(*builtins.BuildOpts)) *testEnv {
	t.Helper()

	driver := storageutil.NewTestDriver(t)
	queue := jobs.NewQueue(driver.Jobs())
	// The mock feed and page servers bind loopback, which the default
	// fetch guard refuses, as fetch.allow_private: true would allow.
	opts := builtins.BuildOpts{
		FetchGuard: safefetch.New(safefetch.Options{Policy: safefetch.Policy{AllowPrivate: true}}),
	}
	if tune != nil {
		tune(&opts)
	}
	pipes, regErr := builtins.ConfiguredRegistryWithOpts(opts)
	if regErr != nil {
		t.Fatal(regErr)
	}
	queue.SetPipelineValidator(func(name string) error {
		// Check in-memory registry first, then DB-stored pipelines.
		if _, err := pipes.Get(name); err == nil {
			return nil
		}
		if _, err := driver.Pipelines().Get(ownerCtx(), name); err == nil {
			return nil
		}
		return fmt.Errorf("pipeline %q not found", name)
	})
	engine := search.NewEngine(driver)
	svc := service.New(driver, queue, pipes, engine, "", nil)
	svc.Installer.Reserved = builtins.IsStepName // as the stack wires it: pipeline create validates step names
	router := httpserver.NewRouter(svc, false, nil)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()

	httpSrv := &gohttp.Server{Handler: router}
	pool := jobs.NewWorkerPool(queue, pipes, driver, 2, nil, config.JobsConfig{PollInterval: 50 * time.Millisecond, StaleTimeout: 30 * time.Minute, MaxRetries: 3, MaxHops: 5})
	pool.SetRetryBackoff(noRetryWait())

	ctx, cancel := context.WithCancel(ownerCtx())
	g, ctx := errgroup.WithContext(ctx)

	g.Go(func() error {
		if err := httpSrv.Serve(ln); err != nil && err != gohttp.ErrServerClosed {
			return err
		}
		return nil
	})
	g.Go(func() error { return pool.Start(ctx) })
	g.Go(func() error {
		<-ctx.Done()
		return httpSrv.Shutdown(ownerCtx())
	})

	// Wait for server ready.
	for i := 0; i < 50; i++ {
		resp, err := gohttp.Get(fmt.Sprintf("http://%s/health", addr))
		if err == nil {
			resp.Body.Close()
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	done := make(chan error, 1)
	go func() { done <- g.Wait() }()

	return &testEnv{
		driver: driver,
		URL:    "http://" + addr,
		svc:    svc,
		cancel: cancel,
		done:   done,
	}
}

func (e *testEnv) stop(t *testing.T) {
	t.Helper()
	// http.Server.Shutdown waits on a connection that never sent a request
	// (state new) for 5s before treating it as idle. The shared client can
	// park exactly such a connection: a dial that lost the race to a freed
	// pooled one completes later and sits idle, unused. Drop the client's
	// idle connections so the server sees EOF, and keep dropping while it
	// drains to cover a dial still in flight.
	gohttp.DefaultClient.CloseIdleConnections()
	e.cancel()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case err := <-e.done:
			if err != nil {
				t.Errorf("shutdown: %v", err)
			}
			return
		case <-tick.C:
			gohttp.DefaultClient.CloseIdleConnections()
		case <-timeout:
			t.Error("server did not shut down in time")
			return
		}
	}
}

func postAnalyze(t *testing.T, url, content string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]string{
		"content": content,
		"type":    "text",
		"source":  "e2e-test",
	})

	resp, err := gohttp.Post(url+"/api/v1/analyze", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("POST /analyze: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != gohttp.StatusAccepted {
		t.Fatalf("analyze status: got %d, want 202", resp.StatusCode)
	}

	var result map[string]string
	json.NewDecoder(resp.Body).Decode(&result)
	return result["job_id"]
}

// Default wall-clock budgets for the polling helpers below. Shared CI
// runners schedule the worker pool and Postgres against every other job
// on the box, so a job that takes milliseconds locally can sit pending
// for tens of seconds under contention. The CI defaults are deliberately
// generous: a real defect is caught by the fail-fast terminal-state
// check, not by the deadline.
const (
	defaultJobWaitLocal = 30 * time.Second
	defaultJobWaitCI    = 3 * time.Minute
	defaultPollLocal    = 10 * time.Second
	defaultPollCI       = 60 * time.Second
	pollInterval        = 50 * time.Millisecond
)

// testTimeout resolves a polling budget from the environment, falling
// back to ciDefault on hosted runners and localDefault elsewhere.
// envKey accepts any time.ParseDuration string (e.g. "90s", "2m").
func testTimeout(t *testing.T, envKey string, localDefault, ciDefault time.Duration) time.Duration {
	t.Helper()
	if raw := os.Getenv(envKey); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil {
			t.Fatalf("%s=%q: %v", envKey, raw, err)
		}
		if d <= 0 {
			t.Fatalf("%s=%q: must be positive", envKey, raw)
		}
		return d
	}
	if os.Getenv("CI") != "" {
		return ciDefault
	}
	return localDefault
}

// jobWaitTimeout is the budget used by waitForJob. Override with
// CTXT_TEST_JOB_TIMEOUT (e.g. CTXT_TEST_JOB_TIMEOUT=5m).
func jobWaitTimeout(t *testing.T) time.Duration {
	t.Helper()
	return testTimeout(t, "CTXT_TEST_JOB_TIMEOUT", defaultJobWaitLocal, defaultJobWaitCI)
}

// pollTimeout is the budget used by pollUntil. Override with
// CTXT_TEST_POLL_TIMEOUT.
func pollTimeout(t *testing.T) time.Duration {
	t.Helper()
	return testTimeout(t, "CTXT_TEST_POLL_TIMEOUT", defaultPollLocal, defaultPollCI)
}

// jobTerminal reports whether status is a state the worker never leaves
// on its own. Retries re-enter "pending"; they never pass through
// "failed", so "failed" is genuinely terminal.
func jobTerminal(status storage.JobStatus) bool {
	return status == storage.JobCompleted || status == storage.JobFailed
}

// waitForJob polls GET /jobs/{id} until the job reaches wantStatus.
//
// It fails immediately when the job settles in a different terminal
// state (so a genuinely broken job reports in milliseconds with its
// error text rather than burning the whole budget), and otherwise waits
// out a load-dependent budget from jobWaitTimeout.
func waitForJob(t *testing.T, url, jobID string, wantStatus storage.JobStatus) *storage.Job {
	t.Helper()
	return waitForJobTimeout(t, url, jobID, wantStatus, jobWaitTimeout(t))
}

// getObject fetches GET /objects/{id}, requires 200 OK (msgAndArgs label
// a failure) and returns the decoded object. The body is closed before it
// returns, so callers can fetch in a loop.
func getObject(t *testing.T, url, id string, msgAndArgs ...any) storage.KnowledgeObject {
	t.Helper()
	resp, err := gohttp.Get(fmt.Sprintf("%s/api/v1/objects/%s", url, id))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, gohttp.StatusOK, resp.StatusCode, msgAndArgs...)

	var obj storage.KnowledgeObject
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&obj))
	return obj
}

// postForJobID POSTs body as JSON to url, requires 202 Accepted and
// returns the job_id the response names. The body is closed before it
// returns, so callers can post in a loop.
func postForJobID(t *testing.T, url string, body []byte) string {
	t.Helper()
	resp, err := gohttp.Post(url, "application/json", bytes.NewReader(body))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, gohttp.StatusAccepted, resp.StatusCode)

	var result map[string]string
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
	return result["job_id"]
}

// waitForJobTimeout is waitForJob with an explicit budget, for the rare
// test that knows its own bound.
func waitForJobTimeout(t *testing.T, url, jobID string, wantStatus storage.JobStatus, timeout time.Duration) *storage.Job {
	t.Helper()

	var (
		start    = time.Now()
		deadline = start.Add(timeout)
		polls    int
		lastJob  storage.Job
		lastErr  error
		seen     bool
	)

	for time.Now().Before(deadline) {
		polls++

		resp, err := gohttp.Get(fmt.Sprintf("%s/api/v1/jobs/%s", url, jobID))
		if err != nil {
			lastErr = err
			time.Sleep(pollInterval)
			continue
		}

		var job storage.Job
		decErr := json.NewDecoder(resp.Body).Decode(&job)
		resp.Body.Close()
		if decErr != nil {
			lastErr = decErr
			time.Sleep(pollInterval)
			continue
		}
		lastErr = nil
		lastJob, seen = job, true

		if job.Status == wantStatus {
			return &job
		}

		// Settled in the wrong terminal state: no amount of extra
		// waiting changes it, so report now with the job's own error.
		if jobTerminal(job.Status) && jobTerminal(wantStatus) {
			t.Fatalf("job %s settled in terminal status %q, want %q (after %s, %d polls): %s",
				jobID, job.Status, wantStatus, time.Since(start).Round(time.Millisecond), polls, jobDetail(&job))
		}

		time.Sleep(pollInterval)
	}

	switch {
	case !seen:
		t.Fatalf("job %s never observed after %s (%d polls, timeout %s); last transport error: %v",
			jobID, time.Since(start).Round(time.Millisecond), polls, timeout, lastErr)
	default:
		t.Fatalf("job %s never reached status %q: last status %q after %s (%d polls, timeout %s, last error: %v): %s",
			jobID, wantStatus, lastJob.Status, time.Since(start).Round(time.Millisecond),
			polls, timeout, lastErr, jobDetail(&lastJob))
	}
	return nil
}

// jobDetail renders the diagnostic fields of a job for failure messages.
func jobDetail(job *storage.Job) string {
	return fmt.Sprintf("pipeline=%q retries=%d/%d result_id=%q err=%q",
		job.Pipeline, job.RetryCount, job.MaxRetries, job.ResultID, job.Error)
}

// pollUntil polls cond until it returns true or the budget from
// pollTimeout expires. It reports whether cond ever held, leaving the
// assertion to the caller so existing failure messages stay intact.
func pollUntil(t *testing.T, cond func() bool) bool {
	t.Helper()
	return pollUntilTimeout(t, pollTimeout(t), cond)
}

// pollUntilTimeout is pollUntil with an explicit budget.
func pollUntilTimeout(t *testing.T, timeout time.Duration, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(pollInterval)
	}
}

// TestFullWritePath: POST /analyze with text → wait for job completion → GET /objects returns the ingested object.
func TestFullWritePath(t *testing.T) {
	env := startTestEnv(t)
	defer env.stop(t)

	jobID := postAnalyze(t, env.URL, "short text content for testing")
	job := waitForJob(t, env.URL, jobID, storage.JobCompleted)

	if job.ResultID == "" {
		t.Fatal("result_id should be set on completed job")
	}

	// Verify object exists via API.
	resp, err := gohttp.Get(fmt.Sprintf("%s/api/v1/objects/%s", env.URL, job.ResultID))
	if err != nil {
		t.Fatalf("GET object: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != gohttp.StatusOK {
		t.Fatalf("object status: got %d, want 200", resp.StatusCode)
	}

	var obj storage.KnowledgeObject
	json.NewDecoder(resp.Body).Decode(&obj)
	if obj.ID != job.ResultID {
		t.Errorf("object ID: got %q, want %q", obj.ID, job.ResultID)
	}
	if obj.Pipeline != "text.short" {
		t.Errorf("pipeline: got %q, want text.short", obj.Pipeline)
	}
	if obj.Source != "e2e-test" {
		t.Errorf("source: got %q, want e2e-test", obj.Source)
	}
}

// TestFullReadPath: seed objects, GET /search?q=type==article returns correct results.
func TestFullReadPath(t *testing.T) {
	env := startTestEnv(t)
	defer env.stop(t)

	ctx := ownerCtx()
	now := time.Now().Truncate(time.Second)
	env.driver.Objects().Create(ctx, &storage.KnowledgeObject{
		ID: "obj-1", Type: "article", CreatedAt: now, UpdatedAt: now,
	})
	env.driver.Objects().Create(ctx, &storage.KnowledgeObject{
		ID: "obj-2", Type: "note", CreatedAt: now, UpdatedAt: now,
	})
	env.driver.Objects().Create(ctx, &storage.KnowledgeObject{
		ID: "obj-3", Type: "article", CreatedAt: now, UpdatedAt: now,
	})

	resp, err := gohttp.Get(env.URL + "/api/v1/search?q=type==article")
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	defer resp.Body.Close()

	var body struct {
		Data  []storage.KnowledgeObject `json:"data"`
		Total int                       `json:"total"`
	}
	json.NewDecoder(resp.Body).Decode(&body)

	if body.Total != 2 {
		t.Errorf("total: got %d, want 2", body.Total)
	}
	if len(body.Data) != 2 {
		t.Errorf("data len: got %d, want 2", len(body.Data))
	}
}

// TestJobRetry: POST /analyze with a pipeline whose step always fails → job fails → retry → re-processing.
func TestJobRetry(t *testing.T) {
	env := startTestEnv(t)
	defer env.stop(t)

	// Register a pipeline with a step that always fails.
	env.svc.Pipes.Upsert("test.alwaysfail", &pipeline.Pipeline{
		PipelineName: "test.alwaysfail",
		Steps:        []pipeline.PipelineStep{&alwaysFailStep{}},
	})

	// Enqueue a job using the always-failing pipeline.
	jobID, err := env.svc.Analyze(ownerCtx(), service.AnalyzeRequest{
		Content:  "test retry content",
		Type:     "text",
		Pipeline: "test.alwaysfail",
		Source:   "e2e-test",
	})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}

	// Wait for the job to fail.
	job := waitForJob(t, env.URL, jobID, storage.JobFailed)
	if job.Error == "" {
		t.Error("expected error message on failed job")
	}

	// Retry via API.
	req, _ := gohttp.NewRequest(gohttp.MethodPost, fmt.Sprintf("%s/api/v1/jobs/%s/retry", env.URL, jobID), nil)
	resp, err := gohttp.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	resp.Body.Close()

	if resp.StatusCode != gohttp.StatusOK {
		t.Fatalf("retry status: got %d, want 200", resp.StatusCode)
	}

	// Job should go back to pending, then fail again (same always-failing step).
	waitForJob(t, env.URL, jobID, storage.JobFailed)
}

// TestEdgesCreated: analyze content with mentions → verify edges → verify /entities/{slug}/backlinks.
func TestEdgesCreated(t *testing.T) {
	env := startTestEnv(t)
	defer env.stop(t)

	// Register a custom pipeline that adds mentions.
	env.svc.Pipes.Upsert("test.mentions", &pipeline.Pipeline{
		PipelineName: "test.mentions",
		Steps:        []pipeline.PipelineStep{&mentionStep{}},
	})

	// Enqueue with the custom pipeline.
	jobID, err := env.svc.Analyze(ownerCtx(), service.AnalyzeRequest{
		Content:  "content with mentions",
		Type:     "text",
		Pipeline: "test.mentions",
		Source:   "e2e-test",
	})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}

	job := waitForJob(t, env.URL, jobID, storage.JobCompleted)
	if job.ResultID == "" {
		t.Fatal("result_id should be set")
	}

	// Verify backlinks via API.
	resp, err := gohttp.Get(fmt.Sprintf("%s/api/v1/entities/@test.entity/backlinks", env.URL))
	if err != nil {
		t.Fatalf("backlinks: %v", err)
	}
	defer resp.Body.Close()

	var body struct {
		Data []storage.KnowledgeObject `json:"data"`
	}
	json.NewDecoder(resp.Body).Decode(&body)

	if len(body.Data) != 1 {
		t.Errorf("backlinks: got %d, want 1", len(body.Data))
	}
	if len(body.Data) > 0 && body.Data[0].ID != job.ResultID {
		t.Errorf("backlink ID: got %q, want %q", body.Data[0].ID, job.ResultID)
	}
}

// TestIngestThenSearch: POST /analyze → wait → GET /search?q=type==text → verify ingested object appears.
func TestIngestThenSearch(t *testing.T) {
	env := startTestEnv(t)
	defer env.stop(t)

	jobID := postAnalyze(t, env.URL, "search test content")
	job := waitForJob(t, env.URL, jobID, storage.JobCompleted)
	require.NotEmpty(t, job.ResultID, "completed job must have a result_id")

	resp, err := gohttp.Get(env.URL + "/api/v1/search?q=type==text")
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, gohttp.StatusOK, resp.StatusCode)

	var body struct {
		Data  []storage.KnowledgeObject `json:"data"`
		Total int                       `json:"total"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))

	assert.GreaterOrEqual(t, body.Total, 1, "search should return at least one result")

	found := false
	for _, obj := range body.Data {
		if obj.ID == job.ResultID {
			found = true
			break
		}
	}
	assert.True(t, found, "ingested object %s should appear in search results", job.ResultID)
}

// TestConcurrentIngestion: rapid-fire 5 POST /analyze calls → workers process in parallel → verify 5 distinct objects.
func TestConcurrentIngestion(t *testing.T) {
	env := startTestEnv(t)
	defer env.stop(t)

	const n = 5
	jobIDs := make([]string, n)

	// Rapid-fire sequential requests — workers process them concurrently.
	for i := 0; i < n; i++ {
		jobIDs[i] = postAnalyze(t, env.URL, fmt.Sprintf("concurrent content %d", i))
	}

	// Wait for all jobs to complete.
	resultIDs := make(map[string]struct{})
	for i := 0; i < n; i++ {
		require.NotEmpty(t, jobIDs[i], "job_id[%d] must not be empty", i)
		job := waitForJob(t, env.URL, jobIDs[i], storage.JobCompleted)
		require.NotEmpty(t, job.ResultID, "job %s must have result_id", jobIDs[i])
		resultIDs[job.ResultID] = struct{}{}
	}
	assert.Len(t, resultIDs, n, "all jobs should produce distinct object IDs")

	// Verify via GET /api/v1/objects.
	resp, err := gohttp.Get(env.URL + "/api/v1/objects?limit=100")
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, gohttp.StatusOK, resp.StatusCode)

	var body struct {
		Data  []*storage.KnowledgeObject `json:"data"`
		Total int                        `json:"total"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	assert.GreaterOrEqual(t, body.Total, n, "total objects should be >= %d", n)
}

// TestObjectDeleteCascade: analyze with mentions → verify edges → DELETE object → verify edges removed.
func TestObjectDeleteCascade(t *testing.T) {
	env := startTestEnv(t)
	defer env.stop(t)

	// Register a custom pipeline that adds mentions.
	env.svc.Pipes.Upsert("test.mentions", &pipeline.Pipeline{
		PipelineName: "test.mentions",
		Steps:        []pipeline.PipelineStep{&mentionStep{}},
	})

	// Enqueue with the custom pipeline.
	jobID, err := env.svc.Analyze(ownerCtx(), service.AnalyzeRequest{
		Content:  "cascade delete content with mentions",
		Type:     "text",
		Pipeline: "test.mentions",
		Source:   "e2e-test",
	})
	require.NoError(t, err)

	job := waitForJob(t, env.URL, jobID, storage.JobCompleted)
	require.NotEmpty(t, job.ResultID, "completed job must have result_id")

	// Verify edges exist for the result object.
	edges, err := env.driver.Edges().ListFrom(ownerCtx(), "object", job.ResultID)
	require.NoError(t, err)
	assert.Greater(t, len(edges), 0, "edges should exist after ingestion with mentions")

	// DELETE the object via API.
	req, err := gohttp.NewRequest(gohttp.MethodDelete, fmt.Sprintf("%s/api/v1/objects/%s", env.URL, job.ResultID), nil)
	require.NoError(t, err)
	resp, err := gohttp.DefaultClient.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, gohttp.StatusNoContent, resp.StatusCode)

	// Verify edges are now removed.
	edgesAfter, err := env.driver.Edges().ListFrom(ownerCtx(), "object", job.ResultID)
	require.NoError(t, err)
	assert.Len(t, edgesAfter, 0, "edges should be removed after object deletion")

	// Also verify the object itself is gone.
	respGet, err := gohttp.Get(fmt.Sprintf("%s/api/v1/objects/%s", env.URL, job.ResultID))
	require.NoError(t, err)
	defer respGet.Body.Close()
	assert.Equal(t, gohttp.StatusNotFound, respGet.StatusCode)
}

// mentionStep adds a test mention to the draft.
type mentionStep struct {
	pipeline.BaseContract
}

func (s *mentionStep) Name() string { return "test-mention" }
func (s *mentionStep) Run(_ context.Context, draft *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	draft.Mentions = []uri.URI{{Scheme: "ctxt", Namespace: "entity", ID: "test/entity"}}
	return draft, nil
}

// noRetryWait is the job retry policy with every delay drawn as zero, so a
// failing job uses up its retries within a test's wait instead of waiting
// up to the policy's caps between runs.
func noRetryWait() backoff.Policy {
	p := backoff.JobRetry()
	p.Int63n = func(int64) int64 { return 0 }
	return p
}
