package sqlite

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func makeJob(id string) *storage.Job {
	now := time.Now().Truncate(time.Second)
	return &storage.Job{
		ID:         id,
		Type:       "ingest:text",
		Status:     storage.JobPending,
		Payload:    "content for " + id,
		Pipeline:   "text.short",
		Source:     "cli",
		MaxRetries: 3,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
}

func TestEnqueueAndGet(t *testing.T) {
	d := newTestDriver(t)
	ctx := context.Background()

	job := makeJob("job-1")
	if err := d.Jobs().Create(ctx, job); err != nil {
		t.Fatalf("create: %v", err)
	}

	got, err := d.Jobs().Get(ctx, "job-1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.ID != "job-1" {
		t.Errorf("ID: got %q", got.ID)
	}
	if got.Status != storage.JobPending {
		t.Errorf("Status: got %q", got.Status)
	}
}

func TestAcquireNext(t *testing.T) {
	d := newTestDriver(t)
	ctx := context.Background()

	// Create two jobs with slightly different timestamps.
	j1 := makeJob("job-1")
	j1.CreatedAt = time.Now().Add(-2 * time.Second).Truncate(time.Second)
	d.Jobs().Create(ctx, j1)

	j2 := makeJob("job-2")
	j2.CreatedAt = time.Now().Add(-1 * time.Second).Truncate(time.Second)
	d.Jobs().Create(ctx, j2)

	acquired, err := d.Jobs().AcquireNext(ctx)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if acquired == nil {
		t.Fatal("expected job, got nil")
	}
	if acquired.ID != "job-1" {
		t.Errorf("expected job-1, got %q", acquired.ID)
	}
	if acquired.Status != storage.JobRunning {
		t.Errorf("status: got %q, want running", acquired.Status)
	}
}

func TestAcquireNextEmpty(t *testing.T) {
	d := newTestDriver(t)
	ctx := context.Background()

	acquired, err := d.Jobs().AcquireNext(ctx)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if acquired != nil {
		t.Errorf("expected nil, got %v", acquired)
	}
}

func TestJobComplete(t *testing.T) {
	d := newTestDriver(t)
	ctx := context.Background()

	d.Jobs().Create(ctx, makeJob("job-1"))
	d.Jobs().AcquireNext(ctx)

	if err := d.Jobs().Complete(ctx, "job-1", "obj-result"); err != nil {
		t.Fatalf("complete: %v", err)
	}

	got, _ := d.Jobs().Get(ctx, "job-1")
	if got.Status != storage.JobCompleted {
		t.Errorf("status: got %q", got.Status)
	}
	if got.ResultID != "obj-result" {
		t.Errorf("result_id: got %q", got.ResultID)
	}
}

func TestJobFail(t *testing.T) {
	d := newTestDriver(t)
	ctx := context.Background()

	d.Jobs().Create(ctx, makeJob("job-1"))
	d.Jobs().AcquireNext(ctx)

	if err := d.Jobs().Fail(ctx, "job-1", "something broke"); err != nil {
		t.Fatalf("fail: %v", err)
	}

	got, _ := d.Jobs().Get(ctx, "job-1")
	if got.Status != storage.JobFailed {
		t.Errorf("status: got %q", got.Status)
	}
	if got.Error != "something broke" {
		t.Errorf("error: got %q", got.Error)
	}
}

func TestJobRetry(t *testing.T) {
	d := newTestDriver(t)
	ctx := context.Background()

	d.Jobs().Create(ctx, makeJob("job-1"))
	d.Jobs().AcquireNext(ctx)
	d.Jobs().Fail(ctx, "job-1", "error")

	if err := d.Jobs().Retry(ctx, "job-1", ""); err != nil {
		t.Fatalf("retry: %v", err)
	}

	got, _ := d.Jobs().Get(ctx, "job-1")
	if got.Status != storage.JobPending {
		t.Errorf("status: got %q", got.Status)
	}
	if got.RetryCount != 1 {
		t.Errorf("retry_count: got %d, want 1", got.RetryCount)
	}
}

func TestJobList(t *testing.T) {
	d := newTestDriver(t)
	ctx := context.Background()

	d.Jobs().Create(ctx, makeJob("job-1"))
	d.Jobs().Create(ctx, makeJob("job-2"))
	j3 := makeJob("job-3")
	d.Jobs().Create(ctx, j3)
	d.Jobs().AcquireNext(ctx) // makes one running

	jobs, total, err := d.Jobs().List(ctx, storage.JobFilter{Status: storage.JobPending})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 2 {
		t.Errorf("total pending: got %d, want 2", total)
	}
	if len(jobs) != 2 {
		t.Errorf("count: got %d", len(jobs))
	}
}

func TestRecoverStale(t *testing.T) {
	d := newTestDriver(t)
	ctx := context.Background()

	d.Jobs().Create(ctx, makeJob("job-1"))
	d.Jobs().AcquireNext(ctx)

	// Recover with 0 timeout means all running jobs are stale.
	n, err := d.Jobs().RecoverStale(ctx, 0)
	if err != nil {
		t.Fatalf("recover: %v", err)
	}
	if n != 1 {
		t.Errorf("recovered: got %d, want 1", n)
	}

	got, _ := d.Jobs().Get(ctx, "job-1")
	if got.Status != storage.JobPending {
		t.Errorf("status: got %q, want pending", got.Status)
	}
}

func TestMarshalJSON_Nil(t *testing.T) {
	result := marshalJSON(nil)
	assert.Equal(t, "null", result)
}

func TestMarshalJSON_NestedMap(t *testing.T) {
	input := map[string]any{"a": map[string]int{"b": 1}}
	result := marshalJSON(input)

	// Verify valid JSON by unmarshalling.
	var parsed map[string]any
	err := json.Unmarshal([]byte(result), &parsed)
	require.NoError(t, err)
	assert.Contains(t, parsed, "a")
}

func TestMarshalJSON_RoundTrip(t *testing.T) {
	input := map[string]any{
		"name":  "test",
		"count": float64(42),
		"nested": map[string]any{
			"inner": "value",
		},
	}

	marshalled := marshalJSON(input)

	var roundTripped map[string]any
	err := json.Unmarshal([]byte(marshalled), &roundTripped)
	require.NoError(t, err)
	assert.Equal(t, input, roundTripped)
}

// TestJobIdempotencyKeyRoundTrip: the key persists with the row and comes
// back on Get.
func TestJobIdempotencyKeyRoundTrip(t *testing.T) {
	d := newTestDriver(t)
	ctx := context.Background()

	job := makeJob("job-idem-1")
	job.IdempotencyKey = "key-abc"
	require.NoError(t, d.Jobs().Create(ctx, job))

	got, err := d.Jobs().Get(ctx, "job-idem-1")
	require.NoError(t, err)
	assert.Equal(t, "key-abc", got.IdempotencyKey)
}

// TestGetByIdempotencyKey: hit returns the principal's row, miss returns
// (nil, nil); another principal's key never matches.
func TestGetByIdempotencyKey(t *testing.T) {
	d := newTestDriver(t)
	ctx := context.Background()

	job := makeJob("job-idem-2")
	job.IdempotencyKey = "key-def"
	require.NoError(t, d.Jobs().Create(ctx, job))
	theirs := makeJob("job-idem-2b")
	theirs.IdempotencyKey = "key-def"
	theirs.UserPrincipal = "prn_a"
	require.NoError(t, d.Jobs().Create(ctx, theirs))

	got, err := d.Jobs().GetByIdempotencyKey(ctx, "", "key-def")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "job-idem-2", got.ID)

	got, err = d.Jobs().GetByIdempotencyKey(ctx, "prn_a", "key-def")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "job-idem-2b", got.ID)

	miss, err := d.Jobs().GetByIdempotencyKey(ctx, "prn_b", "key-def")
	require.NoError(t, err)
	assert.Nil(t, miss, "another principal's key must not match")

	miss, err = d.Jobs().GetByIdempotencyKey(ctx, "", "no-such-key")
	require.NoError(t, err)
	assert.Nil(t, miss)
}

// TestIdempotencyKeyUniqueConstraint: a second insert with the same non-empty
// key is rejected by the partial unique index — the race-window guard behind
// the lookup-then-insert dedupe in service.Analyze.
func TestIdempotencyKeyUniqueConstraint(t *testing.T) {
	d := newTestDriver(t)
	ctx := context.Background()

	a := makeJob("job-idem-3a")
	a.IdempotencyKey = "key-race"
	require.NoError(t, d.Jobs().Create(ctx, a))

	b := makeJob("job-idem-3b")
	b.IdempotencyKey = "key-race"
	assert.Error(t, d.Jobs().Create(ctx, b), "duplicate idempotency key must be rejected")

	// The index is per principal: the same key under another principal
	// is a different submission.
	c := makeJob("job-idem-3c")
	c.IdempotencyKey = "key-race"
	c.UserPrincipal = "prn_other"
	require.NoError(t, d.Jobs().Create(ctx, c))
	dup := makeJob("job-idem-3d")
	dup.IdempotencyKey = "key-race"
	dup.UserPrincipal = "prn_other"
	assert.Error(t, d.Jobs().Create(ctx, dup), "duplicate key under one principal must be rejected")
}

// TestIdempotencyKeyEmptyNotUnique: rows without a key (the default) are
// exempt from the unique index — every legacy enqueue writes ”.
func TestIdempotencyKeyEmptyNotUnique(t *testing.T) {
	d := newTestDriver(t)
	ctx := context.Background()

	require.NoError(t, d.Jobs().Create(ctx, makeJob("job-idem-4a")))
	require.NoError(t, d.Jobs().Create(ctx, makeJob("job-idem-4b")))

	got, err := d.Jobs().GetByIdempotencyKey(ctx, "", "")
	require.NoError(t, err)
	assert.Nil(t, got, "empty key must never match")
}

// user_data and user_source_key survive Create -> Get and AcquireNext.
func TestJobUserDataAndSourceKeyRoundTrip(t *testing.T) {
	d := newTestDriver(t)
	ctx := context.Background()

	job := makeJob("job-ud")
	job.UserData = map[string]any{"title": "T", "n": float64(2), "nested": map[string]any{"a": "b"}}
	job.UserSourceKey = "youtube:abc"
	if err := d.Jobs().Create(ctx, job); err != nil {
		t.Fatalf("create: %v", err)
	}
	plain := makeJob("job-plain")
	if err := d.Jobs().Create(ctx, plain); err != nil {
		t.Fatalf("create: %v", err)
	}

	got, err := d.Jobs().Get(ctx, "job-ud")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.UserSourceKey != "youtube:abc" || got.UserData["title"] != "T" ||
		got.UserData["nested"].(map[string]any)["a"] != "b" {
		t.Errorf("got key %q data %v", got.UserSourceKey, got.UserData)
	}
	if p, _ := d.Jobs().Get(ctx, "job-plain"); p.UserData != nil || p.UserSourceKey != "" {
		t.Errorf("plain job: key %q data %v", p.UserSourceKey, p.UserData)
	}

	acq, err := d.Jobs().AcquireNext(ctx)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if acq.ID == "job-ud" && (acq.UserSourceKey != "youtube:abc" || acq.UserData["title"] != "T") {
		t.Errorf("acquired key %q data %v", acq.UserSourceKey, acq.UserData)
	}
}

// TestJobRetryRefusesNonFailed: retry applies to failed jobs (and the
// worker's running ones); pending and completed jobs are refused and left
// untouched.
func TestJobRetryRefusesNonFailed(t *testing.T) {
	d := newTestDriver(t)
	ctx := context.Background()

	d.Jobs().Create(ctx, makeJob("job-done"))
	d.Jobs().AcquireNext(ctx)
	d.Jobs().Complete(ctx, "job-done", "res")
	d.Jobs().Create(ctx, makeJob("job-pending"))
	err := d.Jobs().Retry(ctx, "job-pending", "")
	if err == nil || !strings.Contains(err.Error(), "only failed jobs can be retried") {
		t.Fatalf("pending retry: got %v", err)
	}
	err = d.Jobs().Retry(ctx, "job-done", "")
	if err == nil || !strings.Contains(err.Error(), "only failed jobs can be retried") {
		t.Fatalf("completed retry: got %v", err)
	}
	got, _ := d.Jobs().Get(ctx, "job-done")
	if got.Status != storage.JobCompleted || got.RetryCount != 0 {
		t.Errorf("completed job mutated: status=%q retry_count=%d", got.Status, got.RetryCount)
	}

	if err := d.Jobs().Retry(ctx, "nope", ""); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("missing retry: got %v", err)
	}
}
