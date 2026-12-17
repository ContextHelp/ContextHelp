package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	kitbus "hop.top/kit/go/runtime/bus"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	uri "hop.top/cite/scheme"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// defaultTestJobsCfg returns a JobsConfig with fast poll for tests.
func defaultTestJobsCfg() config.JobsConfig {
	return config.JobsConfig{
		PollInterval: 50 * time.Millisecond,
		StaleTimeout: 30 * time.Minute,
		MaxRetries:   3,
		MaxHops:      5,
	}
}

func TestProcessJob(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	q := NewQueue(driver.Jobs())
	pipes := builtins.Registry()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	job := makeJob("job-1")
	job.Payload = "short text content"
	job.Pipeline = "text.short"
	q.Enqueue(ctx, job)

	pool := NewWorkerPool(q, pipes, driver, 1, nil, defaultTestJobsCfg())

	// Run pool in background, cancel after processing.
	go func() {
		for {
			got, _ := q.Get(ctx, "job-1")
			if got != nil && got.Status == storage.JobCompleted {
				cancel()
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	pool.Start(ctx)

	got, _ := q.Get(context.Background(), "job-1")
	if got.Status != storage.JobCompleted {
		t.Fatalf("status: got %q, want completed", got.Status)
	}
	if got.ResultID == "" {
		t.Fatal("result_id should be set")
	}

	// Verify object was created.
	obj, err := driver.Objects().Get(context.Background(), got.ResultID)
	if err != nil {
		t.Fatalf("get object: %v", err)
	}
	if obj.Pipeline != "text.short" {
		t.Errorf("pipeline: got %q", obj.Pipeline)
	}
}

// TestProcessJobUserHintsSurviveTaggerAndFTSIndexed runs an ingest job through
// the real text.short pipeline (no LLM) and asserts the persisted object keeps
// caller-asserted hints as Source:"user" tags alongside auto tags, and that it
// is FTS-indexed and findable via FTSSearch.
func TestProcessJobUserHintsSurviveTaggerAndFTSIndexed(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	q := NewQueue(driver.Jobs())
	pipes := builtins.Registry()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	job := makeJob("job-hints-fts")
	job.Payload = "quokka habitat notes for the quokka survey on rottnest island"
	job.Pipeline = "text.short"
	job.UserHints = []string{"fieldwork", "wildlife", "  "}
	q.Enqueue(ctx, job)

	pool := NewWorkerPool(q, pipes, driver, 1, nil, defaultTestJobsCfg())
	go func() {
		for {
			got, _ := q.Get(ctx, "job-hints-fts")
			if got != nil && (got.Status == storage.JobCompleted || got.Status == storage.JobFailed) {
				cancel()
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	pool.Start(ctx)

	got, _ := q.Get(context.Background(), "job-hints-fts")
	if got.Status != storage.JobCompleted {
		t.Fatalf("status: got %q (err=%q), want completed", got.Status, got.Error)
	}

	obj, err := driver.Objects().Get(context.Background(), got.ResultID)
	if err != nil {
		t.Fatalf("get object: %v", err)
	}

	userLabels := map[string]bool{}
	autoCount := 0
	for _, tag := range obj.Tags {
		switch tag.Source {
		case "user":
			userLabels[tag.Label] = true
		default:
			autoCount++
		}
	}
	if !userLabels["fieldwork"] || !userLabels["wildlife"] {
		t.Errorf("user hints missing from persisted tags: %+v", obj.Tags)
	}
	if len(userLabels) != 2 {
		t.Errorf("blank hint must be dropped; user tags: %v", userLabels)
	}
	if autoCount == 0 {
		t.Errorf("auto tags must be merged alongside user hints: %+v", obj.Tags)
	}

	if !obj.FTSIndexed {
		t.Error("pipeline-produced object must be fts_indexed=true")
	}
	results, err := driver.Objects().FTSSearch(context.Background(), "quokka", storage.ObjectFilter{Limit: 10})
	if err != nil {
		t.Fatalf("fts search: %v", err)
	}
	if len(results) != 1 || results[0].ID != obj.ID {
		t.Errorf("FTSSearch must find pipeline-produced object; got %d results", len(results))
	}
}

func TestProcessJobCreatesEdges(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	q := NewQueue(driver.Jobs())

	// Create a custom pipeline that adds mentions.
	pipes := pipeline.NewRegistry()
	pipes.Register("test.mentions", &pipeline.Pipeline{
		PipelineName: "test.mentions",
		Steps:        []pipeline.PipelineStep{&mentionStep{}},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	job := makeJob("job-1")
	job.Pipeline = "test.mentions"
	q.Enqueue(ctx, job)

	pool := NewWorkerPool(q, pipes, driver, 1, nil, defaultTestJobsCfg())

	go func() {
		for {
			got, _ := q.Get(ctx, "job-1")
			if got != nil && got.Status == storage.JobCompleted {
				cancel()
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	pool.Start(ctx)

	got, _ := q.Get(context.Background(), "job-1")
	if got.ResultID == "" {
		t.Fatal("result_id should be set")
	}

	edges, err := driver.Edges().ListFrom(context.Background(), "object", got.ResultID)
	if err != nil {
		t.Fatalf("list edges: %v", err)
	}
	if len(edges) != 1 {
		t.Fatalf("edges: got %d, want 1", len(edges))
	}
	// The edge names the entity by the mention's canonical URI, as every
	// mention-edge writer does.
	assert.Equal(t, "entity", edges[0].ToType)
	assert.Equal(t, "ctxt://entity/test/entity", edges[0].ToID)
	assert.Equal(t, "mentions", edges[0].EdgeType)
	// mentionStep sets Mentions without a graph: the edge knows the
	// mention from the mentions field only.
	assert.Equal(t, map[string]any{
		storage.ProvenanceSourceNode:  "",
		storage.ProvenanceSourceField: storage.MentionSourceMentions,
	}, edges[0].Metadata)
}

func TestProcessJobFailure(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	q := NewQueue(driver.Jobs())
	pipes := pipeline.NewRegistry() // empty registry — pipeline won't be found

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	job := makeJob("job-1")
	job.Pipeline = "nonexistent"
	q.Enqueue(ctx, job)

	pool := NewWorkerPool(q, pipes, driver, 1, nil, defaultTestJobsCfg())
	// The retries of the failing run do not wait: this test is about the
	// final state, not the spacing (TestBackoffWorkerRetryWaits).
	pool.SetRetryBackoff(noRetryWait())

	go func() {
		for {
			got, _ := q.Get(ctx, "job-1")
			if got != nil && got.Status == storage.JobFailed {
				cancel()
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	pool.Start(ctx)

	got, _ := q.Get(context.Background(), "job-1")
	if got.Status != storage.JobFailed {
		t.Errorf("status: got %q, want failed", got.Status)
	}
}

func TestWorkerPoolShutdown(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	q := NewQueue(driver.Jobs())
	pipes := builtins.Registry()

	ctx, cancel := context.WithCancel(context.Background())
	pool := NewWorkerPool(q, pipes, driver, 2, nil, defaultTestJobsCfg())

	done := make(chan struct{})
	go func() {
		pool.Start(ctx)
		close(done)
	}()

	// Cancel immediately.
	cancel()

	select {
	case <-done:
		// Clean exit.
	case <-time.After(3 * time.Second):
		t.Fatal("pool did not shut down in time")
	}
}

func TestStaleRecovery(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	q := NewQueue(driver.Jobs())
	ctx := context.Background()

	// Simulate a stale job: enqueue and acquire (making it "running").
	q.Enqueue(ctx, makeJob("job-1"))
	q.AcquireNext(ctx)

	// Recover with 0 timeout — all running jobs are stale.
	n, err := q.RecoverStale(ctx, 0)
	if err != nil {
		t.Fatalf("recover: %v", err)
	}
	if n != 1 {
		t.Errorf("recovered: got %d", n)
	}

	got, _ := q.Get(ctx, "job-1")
	if got.Status != storage.JobPending {
		t.Errorf("status: got %q", got.Status)
	}
}

func TestWorkerPoolUsesConfigPollInterval(t *testing.T) {
	jobCfg := config.JobsConfig{
		PollInterval: 100 * time.Millisecond,
		StaleTimeout: 30 * time.Minute,
		MaxRetries:   3,
		MaxHops:      5,
	}
	pool := NewWorkerPool(nil, nil, nil, 1, nil, jobCfg)
	assert.Equal(t, 100*time.Millisecond, pool.pollInterval)
	assert.Equal(t, 5, pool.maxHops)
}

// mentionStep is a test step that adds a mention to the draft.
type mentionStep struct {
	pipeline.BaseContract
}

func (s *mentionStep) Name() string { return "test-mention" }
func (s *mentionStep) Run(_ context.Context, draft *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	draft.Mentions = []uri.URI{{Scheme: "ctxt", Namespace: "entity", ID: "test/entity"}}
	return draft, nil
}

func TestWorkerPoolEmitsObjectCreated(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	q := NewQueue(driver.Jobs())
	pipes := builtins.Registry()
	bus := kitbus.New()

	var mu sync.Mutex
	var received []kitbus.Event
	bus.Subscribe(string(events.TopicObjectIngested), func(_ context.Context, e kitbus.Event) error {
		mu.Lock()
		received = append(received, e)
		mu.Unlock()
		return nil
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	job := makeJob("job-oc-1")
	job.Payload = "object created event test content"
	job.Pipeline = "text.short"
	q.Enqueue(ctx, job)

	pool := NewWorkerPool(q, pipes, driver, 1, bus, defaultTestJobsCfg())

	go func() {
		for {
			got, _ := q.Get(ctx, "job-oc-1")
			if got != nil && got.Status == storage.JobCompleted {
				cancel()
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	pool.Start(ctx)

	// Allow async handlers to run.
	time.Sleep(100 * time.Millisecond)

	mu.Lock()
	count := len(received)
	var objectID string
	if count > 0 {
		raw, _ := events.PayloadJSON(received[0])
		var payload events.ObjectIngestedPayload
		if err := json.Unmarshal(raw, &payload); err == nil {
			objectID = payload.ObjectID
		}
	}
	mu.Unlock()

	if count != 1 {
		t.Errorf("object.ingested events: got %d, want 1", count)
	}
	if objectID == "" {
		t.Error("object.ingested event missing object_id in payload")
	}
	if count > 0 && received[0].Source != "worker.pool" {
		t.Errorf("source: got %q, want %q", received[0].Source, "worker.pool")
	}
}

// An ingest writes its object.ingested event to the outbox in the
// transaction of the object's insert, with or without a bus.
func TestWorkerPoolIngestWritesOutboxRow(t *testing.T) {
	for _, withBus := range []bool{true, false} {
		t.Run(fmt.Sprintf("bus=%v", withBus), func(t *testing.T) {
			driver := storageutil.NewTestDriver(t)
			q := NewQueue(driver.Jobs())
			var b kitbus.Bus
			if withBus {
				b = kitbus.New()
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			job := makeJob("job-ob-1")
			job.Payload = "outbox row content"
			job.Pipeline = "text.short"
			q.Enqueue(ctx, job)
			pool := NewWorkerPool(q, builtins.Registry(), driver, 1, b, defaultTestJobsCfg())
			go func() {
				for {
					got, _ := q.Get(ctx, "job-ob-1")
					if got != nil && got.Status == storage.JobCompleted {
						cancel()
						return
					}
					time.Sleep(50 * time.Millisecond)
				}
			}()
			pool.Start(ctx)

			ob := driver.(interface{ Outbox() storage.OutboxStore }).Outbox()
			rows, err := ob.Since(context.Background(), 0, 0)
			require.NoError(t, err)
			require.Len(t, rows, 1)
			r := rows[0]
			assert.Equal(t, string(events.TopicObjectIngested), r.Topic)
			assert.Equal(t, SourceWorkerPool, r.Source)
			assert.Equal(t, events.OriginJob, r.Origin)
			var pl events.ObjectIngestedPayload
			require.NoError(t, json.Unmarshal(r.Payload, &pl))
			assert.NotEmpty(t, pl.ObjectID)
			assert.Equal(t, pl.ObjectID, r.ObjectID)
			got, err := driver.Objects().Get(context.Background(), pl.ObjectID)
			require.NoError(t, err)
			assert.NotNil(t, got)
		})
	}
}

func TestWorkerPoolNoObjectCreatedOnFailure(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	q := NewQueue(driver.Jobs())
	pipes := pipeline.NewRegistry() // empty — pipeline not found → job fails
	bus := kitbus.New()

	var mu sync.Mutex
	var received []kitbus.Event
	bus.Subscribe(string(events.TopicObjectIngested), func(_ context.Context, e kitbus.Event) error {
		mu.Lock()
		received = append(received, e)
		mu.Unlock()
		return nil
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	job := makeJob("job-oc-fail")
	job.Pipeline = "nonexistent"
	q.Enqueue(ctx, job)

	pool := NewWorkerPool(q, pipes, driver, 1, bus, defaultTestJobsCfg())

	go func() {
		for {
			got, _ := q.Get(ctx, "job-oc-fail")
			if got != nil && got.Status == storage.JobFailed {
				cancel()
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	pool.Start(ctx)

	time.Sleep(100 * time.Millisecond)

	mu.Lock()
	count := len(received)
	mu.Unlock()

	if count != 0 {
		t.Errorf("object.ingested events on failure: got %d, want 0", count)
	}
}

// TestEdgeWriteFailureFails verifies that a failed edge write causes the job to
// be marked failed rather than completed, and that no object.created event is
// emitted.
func TestEdgeWriteFailureFails(t *testing.T) {
	base := storageutil.NewTestDriver(t)
	driver := &failingEdgeDriver{StorageDriver: base}
	q := NewQueue(driver.Jobs())

	pipes := pipeline.NewRegistry()
	pipes.Register("test.mentions", &pipeline.Pipeline{
		PipelineName: "test.mentions",
		Steps:        []pipeline.PipelineStep{&mentionStep{}},
	})

	bus := kitbus.New()
	var mu sync.Mutex
	var objectCreatedCount int
	bus.Subscribe(string(events.TopicObjectIngested), func(_ context.Context, _ kitbus.Event) error {
		mu.Lock()
		objectCreatedCount++
		mu.Unlock()
		return nil
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	job := makeJob("job-edge-fail")
	job.Pipeline = "test.mentions"
	q.Enqueue(ctx, job)

	pool := NewWorkerPool(q, pipes, driver, 1, bus, defaultTestJobsCfg())

	go func() {
		for {
			got, _ := q.Get(ctx, "job-edge-fail")
			if got != nil && got.Status == storage.JobFailed {
				cancel()
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	pool.Start(ctx)

	time.Sleep(100 * time.Millisecond)

	got, _ := q.Get(context.Background(), "job-edge-fail")
	if got.Status != storage.JobFailed {
		t.Errorf("status: got %q, want failed", got.Status)
	}
	if got.Error == "" {
		t.Error("job.Error should be set when edge write fails")
	}

	mu.Lock()
	count := objectCreatedCount
	mu.Unlock()
	if count != 0 {
		t.Errorf("object.ingested events on edge failure: got %d, want 0", count)
	}
}

// TestReinforceAfterRaceRetry verifies that the worker retries Reinforce when
// a UNIQUE constraint race produces a transient "no rows" error.
func TestReinforceAfterRaceRetry(t *testing.T) {
	base := storageutil.NewTestDriver(t)
	driver := newRaceObjectDriver(base, 1) // fail first Reinforce, succeed on second
	q := NewQueue(driver.Jobs())
	pipes := builtins.Registry()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	job := makeJob("job-race-retry")
	job.Payload = "race retry test content"
	job.Pipeline = "text.short"
	q.Enqueue(ctx, job)

	pool := NewWorkerPool(q, pipes, driver, 1, nil, defaultTestJobsCfg())

	go func() {
		for {
			got, _ := q.Get(ctx, "job-race-retry")
			if got != nil && (got.Status == storage.JobCompleted || got.Status == storage.JobFailed) {
				cancel()
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	pool.Start(ctx)

	got, _ := q.Get(context.Background(), "job-race-retry")
	assert.Equal(t, storage.JobCompleted, got.Status, "job should complete after retry")
	assert.NotEmpty(t, got.ResultID)
}

// raceObjectDriver wraps a StorageDriver, returning a shared raceObjectStore
// that simulates the UNIQUE constraint race condition.
type raceObjectDriver struct {
	storage.StorageDriver
	store *raceObjectStore
}

func newRaceObjectDriver(base storage.StorageDriver, failCount int) *raceObjectDriver {
	return &raceObjectDriver{
		StorageDriver: base,
		store: &raceObjectStore{
			ObjectStore: base.Objects(),
			failCount:   failCount,
		},
	}
}

func (d *raceObjectDriver) Objects() storage.ObjectStore {
	return d.store
}

// raceObjectStore intercepts Create to return the unique violation a
// driver reports (wrapping storage.ErrAlreadyExists) and Reinforce to
// fail with "no rows" for the first N calls.
type raceObjectStore struct {
	storage.ObjectStore
	mu           sync.Mutex
	failCount    int
	createCalled bool
	reinforced   int
}

func (s *raceObjectStore) Create(ctx context.Context, obj *storage.KnowledgeObject) error {
	s.mu.Lock()
	firstCall := !s.createCalled
	s.createCalled = true
	s.mu.Unlock()

	// First call: let the real store create the object so Reinforce can find it.
	if firstCall {
		if err := s.ObjectStore.Create(ctx, obj); err != nil {
			return err
		}
	}
	// Always return the unique violation to trigger the retry path:
	// worded as Postgres words it, the worker matches the sentinel.
	return fmt.Errorf("create object: %w: pq: duplicate key value violates unique constraint \"idx_objects_content_hash_profile\"", storage.ErrAlreadyExists)
}

func (s *raceObjectStore) Reinforce(ctx context.Context, hash string, mergeData *storage.KnowledgeObject) (string, error) {
	s.mu.Lock()
	call := s.reinforced
	s.reinforced++
	s.mu.Unlock()

	if call < s.failCount {
		return "", fmt.Errorf("reinforce: lookup: %w", sql.ErrNoRows)
	}
	return s.ObjectStore.Reinforce(ctx, hash, mergeData)
}

func (s *raceObjectStore) GetByContentHash(_ context.Context, _, _ string) (*storage.KnowledgeObject, error) {
	// Return not-found so the worker takes the Create path.
	return nil, nil
}

func (s *raceObjectStore) GetBySourceKey(_ context.Context, _, profileID string) (*storage.KnowledgeObject, error) {
	return nil, nil
}

// failingEdgeDriver wraps a real StorageDriver and returns an error on every
// edge Create call, simulating a persistent storage failure.
type failingEdgeDriver struct {
	storage.StorageDriver
}

func (d *failingEdgeDriver) Edges() storage.EdgeStore {
	return &failingEdgeStore{EdgeStore: d.StorageDriver.Edges()}
}

type failingEdgeStore struct {
	storage.EdgeStore
}

func (s *failingEdgeStore) Create(_ context.Context, _ *storage.Edge) error {
	return errors.New("simulated edge write failure")
}

func (s *failingEdgeStore) CreateMissing(_ context.Context, _ []*storage.Edge) (int, error) {
	return 0, errors.New("simulated edge write failure")
}

// TestProcessJobMentionEdgesCarryProvenance pins the provenance a mention
// edge carries when entity_extractor found the mention in the text: the
// entity_mention node it produced and the raw_content field.
func TestProcessJobMentionEdgesCarryProvenance(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	q := NewQueue(driver.Jobs())

	pipes := pipeline.NewRegistry()
	pipes.Register("test.extract", &pipeline.Pipeline{
		PipelineName: "test.extract",
		Steps:        []pipeline.PipelineStep{steps.NewEntityExtractor()},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	job := makeJob("job-prov-1")
	job.Pipeline = "test.extract"
	job.Payload = "Met @person.alice about the roadmap"
	q.Enqueue(ctx, job)

	pool := NewWorkerPool(q, pipes, driver, 1, nil, defaultTestJobsCfg())

	go func() {
		for {
			got, _ := q.Get(ctx, "job-prov-1")
			if got != nil && got.Status == storage.JobCompleted {
				cancel()
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	pool.Start(ctx)

	got, _ := q.Get(context.Background(), "job-prov-1")
	if got == nil || got.ResultID == "" {
		t.Fatalf("job = %+v; want completed with a result_id", got)
	}

	edges, err := driver.Edges().ListFrom(context.Background(), "object", got.ResultID)
	if err != nil {
		t.Fatalf("list edges: %v", err)
	}
	if len(edges) != 1 {
		t.Fatalf("edges: got %d, want 1", len(edges))
	}
	assert.Equal(t, map[string]any{
		storage.ProvenanceSourceNode:  storage.NewNodeID(got.ResultID, storage.NodeTypeEntityMention, 0),
		storage.ProvenanceSourceField: storage.MentionSourceRawContent,
	}, edges[0].Metadata)
}

func TestEmitObjectIngestedCarriesSourceAndSourceKey(t *testing.T) {
	bus := kitbus.New()
	var mu sync.Mutex
	var got []kitbus.Event
	bus.Subscribe(string(events.TopicObjectIngested), func(_ context.Context, e kitbus.Event) error {
		mu.Lock()
		got = append(got, e)
		mu.Unlock()
		return nil
	})
	pool := &WorkerPool{bus: bus}
	_, ev := pool.announceIngested(context.Background(), &storage.KnowledgeObject{
		ID: "o1", Type: "text", Source: "yta", SourceKey: "yta:vid1",
	}, 5)
	pool.publishAfter(context.Background(), ev)
	time.Sleep(100 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 {
		t.Fatalf("events: got %d, want 1", len(got))
	}
	rawData, _ := events.PayloadJSON(got[0])
	var raw map[string]any
	if err := json.Unmarshal(rawData, &raw); err != nil {
		t.Fatal(err)
	}
	if raw["source"] != "yta" {
		t.Errorf("source: got %v, want yta", raw["source"])
	}
	if raw["source_key"] != "yta:vid1" {
		t.Errorf("source_key: got %v, want yta:vid1", raw["source_key"])
	}
}
