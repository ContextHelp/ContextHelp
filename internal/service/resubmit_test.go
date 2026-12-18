package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
)

// rsBody is the capture every resubmit test starts from.
var rsBody = AnalyzeRequest{Content: "Otters hold hands while they sleep.", Type: "text", Source: "cli",
	Note: "first", Hints: []string{"otters"}}

// rsEnv is a service over one driver with a fixed admission clock.
type rsEnv struct {
	t   *testing.T
	svc *Service
	drv storage.StorageDriver
	clk *admissionClock
}

func newRSEnv(t *testing.T, drv storage.StorageDriver) *rsEnv {
	t.Helper()
	svc := serviceOn(t, drv)
	clk := newAdmissionClock()
	svc.SetAdmissionClock(clk.Now)
	return &rsEnv{t: t, svc: svc, drv: drv, clk: clk}
}

func (e *rsEnv) submit(ctx context.Context, req AnalyzeRequest) AnalyzeResult {
	e.t.Helper()
	res, err := e.svc.SubmitAnalyze(ctx, req)
	require.NoError(e.t, err)
	return res
}

func (e *rsEnv) job(id string) *storage.Job {
	e.t.Helper()
	j, err := e.drv.Jobs().Get(context.Background(), id)
	require.NoError(e.t, err)
	return j
}

func (e *rsEnv) amendment(id string) storage.JobAmendment {
	e.t.Helper()
	a, _, err := e.drv.Jobs().Amendment(context.Background(), id)
	require.NoError(e.t, err)
	return a
}

func (e *rsEnv) start(id string) {
	e.t.Helper()
	j, err := e.drv.Jobs().AcquireNextAt(context.Background(), e.clk.Now().Add(time.Hour))
	require.NoError(e.t, err)
	require.NotNil(e.t, j)
	require.Equal(e.t, id, j.ID)
}

// complete settles job id on a new object holding its content, the
// note and hints given, as the worker would store it.
func (e *rsEnv) complete(id, note string, hints []string, edit func(*storage.KnowledgeObject)) string {
	e.t.Helper()
	j := e.job(id)
	now := e.clk.Now()
	obj := &storage.KnowledgeObject{ID: "obj-" + id, Type: "text", RawContent: j.Payload, Source: j.Source,
		ContentHash: "sha256:" + id, Status: storage.ObjectStatusActive, InboxNote: note, Tags: userTags(hints),
		CreatedAt: now, UpdatedAt: now}
	if edit != nil {
		edit(obj)
	}
	require.NoError(e.t, e.drv.Objects().Create(context.Background(), obj))
	require.NoError(e.t, e.drv.Jobs().Complete(context.Background(), id, obj.ID))
	return obj.ID
}

func (e *rsEnv) object(id string) *storage.KnowledgeObject {
	e.t.Helper()
	o, err := e.drv.Objects().Get(context.Background(), id)
	require.NoError(e.t, err)
	return o
}

func userLabels(tags []storage.Tag) []string {
	var out []string
	for _, t := range tags {
		out = append(out, t.Label)
	}
	return out
}

func rsWith(req AnalyzeRequest, edit func(*AnalyzeRequest)) AnalyzeRequest {
	edit(&req)
	return req
}

func assertUpdated(t *testing.T, res AnalyzeResult, jobID string, fields ...string) {
	t.Helper()
	assert.Equal(t, jobID, res.JobID)
	assert.Equal(t, ResubmitUpdated, res.Resubmit)
	assert.Empty(t, res.Deduplicated, "a merge is not an exact duplicate")
	if len(fields) == 0 {
		assert.Empty(t, res.Updated)
	} else {
		assert.Equal(t, fields, res.Updated)
	}
}

func assertDuplicate(t *testing.T, res AnalyzeResult, jobID string) {
	t.Helper()
	assert.Equal(t, jobID, res.JobID)
	assert.Equal(t, DeduplicatedContent, res.Deduplicated)
	assert.Empty(t, res.Resubmit)
	assert.Empty(t, res.Updated)
}

func assertNewJob(t *testing.T, res AnalyzeResult, notJob string) {
	t.Helper()
	assert.NotEmpty(t, res.JobID)
	assert.NotEqual(t, notJob, res.JobID)
	assert.Empty(t, res.Resubmit)
	assert.Empty(t, res.Updated)
	assert.Empty(t, res.Deduplicated)
}

// RunResubmitRows covers each row by the earlier job's status: an exact
// repeat keeps the duplicate answer; a new wording replaces a pending
// job's payload and gets the answer of today on a running or completed
// one; a new note or hint is appended whatever the wording, which stays
// as it was; a failed or cancelled job is never merged into.
func RunResubmitRows(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	reworded := rsWith(rsBody, func(r *AnalyzeRequest) { r.Content = "otters HOLD hands   while they sleep." })
	noted := rsWith(rsBody, func(r *AnalyzeRequest) { r.Note = "second" })
	rewordedNoted := rsWith(rsBody, func(r *AnalyzeRequest) {
		r.Content = "OTTERS hold hands while they sleep."
		r.Note = "third"
		r.Hints = []string{"otters", "sleep"}
	})

	t.Run("pending", func(t *testing.T) {
		e := newRSEnv(t, newDriver(t))
		first := e.submit(ownerCtx(), rsBody)
		e.clk.Advance(time.Minute)

		dup := e.submit(ownerCtx(), rsBody)
		assert.Equal(t, first.JobID, dup.JobID)
		assert.Equal(t, DeduplicatedContent, dup.Deduplicated)
		assert.Empty(t, dup.Resubmit)

		res := e.submit(ownerCtx(), reworded)
		assertUpdated(t, res, first.JobID, "raw_content")
		assert.Equal(t, 60, res.DuplicateAgeS)
		assert.Equal(t, reworded.Content, e.job(first.JobID).Payload, "the pipeline runs on the latest wording")
		again := e.submit(ownerCtx(), reworded)
		assert.Equal(t, DeduplicatedContent, again.Deduplicated, "an exact repeat of the latest resubmit is a duplicate")

		res = e.submit(ownerCtx(), rsWith(reworded, func(r *AnalyzeRequest) { r.Note = "second" }))
		assertUpdated(t, res, first.JobID, "inbox_note")
		assert.Equal(t, storage.JobAmendment{Notes: []string{"second"}}, e.amendment(first.JobID))

		res = e.submit(ownerCtx(), rewordedNoted)
		assertUpdated(t, res, first.JobID, "inbox_note", "tags")
		j := e.job(first.JobID)
		assert.Equal(t, reworded.Content, j.Payload, "a resubmit with a new note keeps the wording")
		assert.Equal(t, "first", j.UserNote)
		assert.Equal(t, storage.JobAmendment{Notes: []string{"second", "third"}, Hints: []string{"sleep"}}, e.amendment(first.JobID))
		res = e.submit(ownerCtx(), rewordedNoted)
		assertUpdated(t, res, first.JobID)
		assert.Equal(t, 1, jobTotal(t, e.svc))
	})

	t.Run("running", func(t *testing.T) {
		e := newRSEnv(t, newDriver(t))
		first := e.submit(ownerCtx(), rsBody)
		e.start(first.JobID)
		assertDuplicate(t, e.submit(ownerCtx(), reworded), first.JobID)
		assert.Equal(t, rsBody.Content, e.job(first.JobID).Payload)
		res := e.submit(ownerCtx(), rewordedNoted)
		assertUpdated(t, res, first.JobID, "inbox_note", "tags")
		assert.Equal(t, rsBody.Content, e.job(first.JobID).Payload)
		assert.Equal(t, 1, jobTotal(t, e.svc))
		// A new wording alone on a running job: today's answer, the
		// duplicate one; the wording stays.
		res = e.submit(ownerCtx(), rsWith(reworded, func(r *AnalyzeRequest) { r.Note = "first\n\nthird"; r.Hints = []string{"otters", "sleep"} }))
		assertDuplicate(t, res, first.JobID)
		assert.Equal(t, rsBody.Content, e.job(first.JobID).Payload)
		assert.Equal(t, 1, jobTotal(t, e.svc))
	})

	t.Run("completed", func(t *testing.T) {
		e := newRSEnv(t, newDriver(t))
		first := e.submit(ownerCtx(), rsBody)
		e.start(first.JobID)
		objID := e.complete(first.JobID, "first", []string{"otters"}, nil)
		before := e.object(objID)

		res := e.submit(ownerCtx(), noted)
		assertUpdated(t, res, first.JobID, "inbox_note")
		assert.Equal(t, objID, res.ObjectID)
		after := e.object(objID)
		assert.Equal(t, "first\n\nsecond", after.InboxNote)
		assert.Equal(t, before.ReinforcementCount, after.ReinforcementCount, "a merge is no reinforcement")
		assert.Greater(t, after.Version, before.Version)
		dup := e.submit(ownerCtx(), noted)
		assert.Equal(t, DeduplicatedContent, dup.Deduplicated)

		res = e.submit(ownerCtx(), rewordedNoted)
		assertUpdated(t, res, first.JobID, "inbox_note", "tags")
		after = e.object(objID)
		assert.Equal(t, rsBody.Content, after.RawContent, "the stored wording stays")
		assert.Equal(t, "first\n\nsecond\n\nthird", after.InboxNote)
		assert.Equal(t, []string{"otters", "sleep"}, userLabels(after.Tags))

		res = e.submit(ownerCtx(), rsWith(reworded, func(r *AnalyzeRequest) {
			r.Note = "first\n\nsecond\n\nthird"
			r.Hints = []string{"otters", "sleep"}
		}))
		assertDuplicate(t, res, first.JobID)
		assert.Equal(t, rsBody.Content, e.object(objID).RawContent)
		assert.Equal(t, 1, jobTotal(t, e.svc))
	})

	for _, end := range []storage.JobStatus{storage.JobFailed, storage.JobCancelled} {
		t.Run(string(end), func(t *testing.T) {
			e := newRSEnv(t, newDriver(t))
			first := e.submit(ownerCtx(), rsBody)
			if end == storage.JobFailed {
				require.NoError(t, e.drv.Jobs().Fail(context.Background(), first.JobID, "boom"))
			} else {
				require.NoError(t, e.drv.Jobs().Cancel(context.Background(), first.JobID))
			}
			res := e.submit(ownerCtx(), noted)
			assertNewJob(t, res, first.JobID)
			assert.Equal(t, end, e.job(first.JobID).Status)
			assert.True(t, e.amendment(first.JobID).IsZero())
		})
	}

	t.Run("enqueue path stores no resubmit key", func(t *testing.T) {
		e := newRSEnv(t, newDriver(t))
		first, err := e.svc.EnqueueSubmission(ownerCtx(), rsBody)
		require.NoError(t, err)
		res, err := e.svc.EnqueueSubmission(ownerCtx(), noted)
		require.NoError(t, err)
		assertNewJob(t, res, first.JobID)
		got, err := e.drv.Jobs().FindByResubmitKey(context.Background(), "", e.svc.admit().storedResubmitKey(mustResubmitKey(t, rsBody)), time.Time{})
		require.NoError(t, err)
		assert.Nil(t, got)
	})

	t.Run("no viewer and system callers never merge", func(t *testing.T) {
		e := newRSEnv(t, newDriver(t))
		first := e.submit(ownerCtx(), rsBody)
		res := e.submit(context.Background(), noted)
		assertNewJob(t, res, first.JobID)
		assert.True(t, e.amendment(first.JobID).IsZero())

		// An in-process system caller (a watcher, feed sync) computes no
		// key, so its job is never found by an owner's resubmit.
		f := newRSEnv(t, newDriver(t))
		sys, err := f.svc.AnalyzeSubmission(asSystemCtx(context.Background()), rsBody)
		require.NoError(t, err)
		res = f.submit(ownerCtx(), noted)
		assertNewJob(t, res, sys.JobID)
		assert.Equal(t, "first", f.job(sys.JobID).UserNote)
		assert.True(t, f.amendment(sys.JobID).IsZero())
	})
}

func mustResubmitKey(t *testing.T, req AnalyzeRequest) string {
	t.Helper()
	k, ok := resubmitKeyAnalyze(req)
	require.True(t, ok)
	return k
}

// RunResubmitAppend covers the note and hints append on a pending,
// running and completed capture.
func RunResubmitAppend(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	for _, status := range []storage.JobStatus{storage.JobPending, storage.JobRunning, storage.JobCompleted} {
		t.Run(string(status), func(t *testing.T) {
			e := newRSEnv(t, newDriver(t))
			first := e.submit(ownerCtx(), rsBody)
			objID := ""
			if status != storage.JobPending {
				e.start(first.JobID)
			}
			if status == storage.JobCompleted {
				objID = e.complete(first.JobID, "first", []string{"otters"}, nil)
			}
			note := func() string {
				if objID != "" {
					return e.object(objID).InboxNote
				}
				return mergedNote(e.job(first.JobID).UserNote, e.amendment(first.JobID).Notes...)
			}
			hints := func() []string {
				if objID != "" {
					return userLabels(e.object(objID).Tags)
				}
				return append(append([]string{}, e.job(first.JobID).UserHints...), e.amendment(first.JobID).Hints...)
			}

			two := rsWith(rsBody, func(r *AnalyzeRequest) { r.Note = "  second\n\nparagraph  "; r.Hints = []string{"otters", "Sleep"} })
			assertUpdated(t, e.submit(ownerCtx(), two), first.JobID, "inbox_note", "tags")
			assert.Equal(t, "first\n\nsecond\n\nparagraph", note())
			assert.Equal(t, []string{"otters", "Sleep"}, hints())

			// The same block again, among other hints: nothing appended.
			block := rsWith(rsBody, func(r *AnalyzeRequest) { r.Note = "second\n\nparagraph"; r.Hints = []string{"sleep"} })
			assertUpdated(t, e.submit(ownerCtx(), block), first.JobID)
			assert.Equal(t, "first\n\nsecond\n\nparagraph", note())
			assert.Equal(t, []string{"otters", "Sleep"}, hints())

			// A resubmit that leaves the note out appends nothing.
			bare := rsWith(rsBody, func(r *AnalyzeRequest) { r.Note = "" })
			assertUpdated(t, e.submit(ownerCtx(), bare), first.JobID)
			assert.Equal(t, "first\n\nsecond\n\nparagraph", note())
			dup := e.submit(ownerCtx(), bare)
			assert.Equal(t, DeduplicatedContent, dup.Deduplicated, "an exact repeat of the latest resubmit")
			assert.Equal(t, 1, jobTotal(t, e.svc))
		})
	}
}

// RunResubmitRestricted: a restricted caller's resubmit with a new note
// gets a new job, and its answer does not depend on the owner's note.
func RunResubmitRestricted(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	answer := func(ownerNote string) (AnalyzeResult, *rsEnv) {
		e := newRSEnv(t, newDriver(t))
		e.submit(ownerCtx(), rsWith(rsBody, func(r *AnalyzeRequest) { r.Note = ownerNote }))
		ctx := principalCtx(t, "prn_a")
		first := e.submit(ctx, rsBody)
		res := e.submit(ctx, rsWith(rsBody, func(r *AnalyzeRequest) { r.Note = "mine" }))
		assertNewJob(t, res, first.JobID)
		assert.True(t, e.amendment(first.JobID).IsZero())
		return res, e
	}
	short, e1 := answer("x")
	long, e2 := answer(strings.Repeat("y", MaxAnalyzeNoteBytes-1))
	norm := func(r AnalyzeResult) AnalyzeResult { r.JobID = ""; return r }
	assert.Equal(t, norm(short), norm(long))
	assert.Equal(t, jobTotal(t, e1.svc), jobTotal(t, e2.svc))
	assert.Equal(t, 3, jobTotal(t, e1.svc))
}

// RunResubmitOutOfScope: encrypted or binary captures keep today's path
// at every status: a new job, nothing appended.
func RunResubmitOutOfScope(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	noted := func(r AnalyzeRequest) AnalyzeRequest { r.Note = "second"; return r }
	check := func(t *testing.T, e *rsEnv, first AnalyzeResult, objID string, req AnalyzeRequest) {
		t.Helper()
		res := e.submit(ownerCtx(), noted(req))
		assertNewJob(t, res, first.JobID)
		assert.True(t, e.amendment(first.JobID).IsZero())
		if objID != "" {
			assert.Equal(t, "first", e.object(objID).InboxNote)
		}
	}
	statuses := []storage.JobStatus{storage.JobPending, storage.JobRunning, storage.JobCompleted}
	settle := func(e *rsEnv, id string, status storage.JobStatus, edit func(*storage.KnowledgeObject)) string {
		if status != storage.JobPending {
			e.start(id)
		}
		if status == storage.JobCompleted {
			return e.complete(id, "first", nil, edit)
		}
		return ""
	}
	for _, status := range statuses {
		t.Run("earlier job sealed/"+string(status), func(t *testing.T) {
			e := newRSEnv(t, newDriver(t))
			first := AnalyzeResult{JobID: e.createKeyed(rsBody, func(j *storage.Job) { j.UserEncrypt = true })}
			check(t, e, first, settle(e, first.JobID, status, nil), rsBody)
		})
		t.Run("source key encrypted/"+string(status), func(t *testing.T) {
			e := newRSEnv(t, newDriver(t))
			now := e.clk.Now()
			require.NoError(t, e.drv.Objects().Create(context.Background(), &storage.KnowledgeObject{ID: "sealed", Type: "text",
				RawContent: "sealed", SourceKey: "sk-sealed", Encrypted: true, Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now}))
			keyed := rsWith(rsBody, func(r *AnalyzeRequest) { r.SourceKey = "sk-sealed" })
			first := e.submit(ownerCtx(), keyed)
			require.NotEmpty(t, first.JobID)
			check(t, e, first, settle(e, first.JobID, status, nil), keyed)
		})
		t.Run("attach target encrypted/"+string(status), func(t *testing.T) {
			e := newRSEnv(t, newDriver(t))
			now := e.clk.Now()
			require.NoError(t, e.drv.Objects().Create(context.Background(), &storage.KnowledgeObject{ID: "sealed-page", Type: "url",
				RawContent: "sealed", Source: "https://example.com/sealed", Encrypted: true, Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now}))
			page := CapturePageWire{URL: "https://example.com/p", Content: rsBody.Content,
				CaptureSubmissionWire: CaptureSubmissionWire{Note: "first", AttachTo: "sealed-page"}}
			first, err := e.svc.SubmitCapture(ownerCtx(), page)
			require.NoError(t, err)
			objID := settle(e, first.JobID, status, nil)
			page.Note = "second"
			res, err := e.svc.SubmitCapture(ownerCtx(), page)
			require.NoError(t, err)
			assert.NotEqual(t, first.JobID, res.JobID)
			assert.Empty(t, res.Resubmit)
			assert.True(t, e.amendment(first.JobID).IsZero())
			if objID != "" {
				assert.Equal(t, "first", e.object(objID).InboxNote)
			}
		})
		t.Run("binary body/"+string(status), func(t *testing.T) {
			e := newRSEnv(t, newDriver(t))
			bin := rsWith(rsBody, func(r *AnalyzeRequest) { r.Content = "\x89PNG\x00\x01binary" })
			first := e.submit(ownerCtx(), bin)
			check(t, e, first, settle(e, first.JobID, status, nil), bin)
		})
	}
	t.Run("result object encrypted", func(t *testing.T) {
		e := newRSEnv(t, newDriver(t))
		first := e.submit(ownerCtx(), rsBody)
		objID := settle(e, first.JobID, storage.JobCompleted, func(o *storage.KnowledgeObject) { o.Encrypted = true })
		check(t, e, first, objID, rsBody)
	})
	t.Run("encryption asked", func(t *testing.T) {
		sealed := rsWith(rsBody, func(r *AnalyzeRequest) { r.Encrypt = true })
		for _, status := range statuses {
			kp, err := keys.NewMemory("k1")
			require.NoError(t, err)
			drv := newDriver(t)
			pipes := pipeline.DefaultRegistry()
			pipes.Upsert("text.short", &pipeline.Pipeline{PipelineName: "text.short"})
			svc := NewWithOptions(drv, jobs.NewQueue(drv.Jobs()), pipes, search.NewEngine(drv), "", nil, []Option{WithKeyProvider(kp)}, config.Config{})
			clk := newAdmissionClock()
			svc.SetAdmissionClock(clk.Now)
			e := &rsEnv{t: t, svc: svc, drv: drv, clk: clk}
			first := e.submit(ownerCtx(), sealed)
			require.NotEmpty(t, first.JobID)
			check(t, e, first, settle(e, first.JobID, status, nil), sealed)
		}
	})
}

// createKeyed stores a pending owner job for req as an earlier request
// would have left it, with its keys, edited by edit.
func (e *rsEnv) createKeyed(req AnalyzeRequest, edit func(*storage.Job)) string {
	e.t.Helper()
	plain, ok := dedupKeyAnalyze(dedupKindAnalyze, req)
	require.True(e.t, ok)
	now := e.clk.Now()
	j := &storage.Job{ID: fmt.Sprintf("keyed-%d", now.UnixNano()), Type: "ingest:text", Status: storage.JobPending,
		Payload: req.Content, Pipeline: "text.short", Source: req.Source, MaxRetries: 3, CreatedAt: now, UpdatedAt: now,
		UserNote: req.Note, UserHints: req.Hints, DedupKey: e.svc.admit().storedDedupKey(plain),
		ResubmitKey: e.svc.admit().storedResubmitKey(mustResubmitKey(e.t, req))}
	if edit != nil {
		edit(j)
	}
	require.NoError(e.t, e.drv.Jobs().Create(context.Background(), j))
	return j.ID
}

// RunResubmitBounds: a merge past the note or tag limit is refused
// whole and writes nothing.
func RunResubmitBounds(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	t.Run("note", func(t *testing.T) {
		e := newRSEnv(t, newDriver(t))
		big := strings.Repeat("n", MaxAnalyzeNoteBytes-10)
		first := e.submit(ownerCtx(), rsWith(rsBody, func(r *AnalyzeRequest) { r.Note = big }))
		// big + "\n\n" + 9 bytes = the limit + 1.
		_, err := e.svc.SubmitAnalyze(ownerCtx(), rsWith(rsBody, func(r *AnalyzeRequest) { r.Note = "123456789" }))
		var ref FieldRefusal
		require.ErrorAs(t, err, &ref)
		assert.Equal(t, "note", ref.Field)
		assert.ErrorIs(t, err, ErrInvalidSubmission)
		assert.True(t, e.amendment(first.JobID).IsZero())
		res := e.submit(ownerCtx(), rsWith(rsBody, func(r *AnalyzeRequest) { r.Note = "12345678" }))
		assertUpdated(t, res, first.JobID, "inbox_note")
	})
	t.Run("hints", func(t *testing.T) {
		e := newRSEnv(t, newDriver(t))
		hundred := make([]string, taglabel.MaxTags)
		for i := range hundred {
			hundred[i] = fmt.Sprintf("tag%03d", i)
		}
		first := e.submit(ownerCtx(), rsWith(rsBody, func(r *AnalyzeRequest) { r.Hints = hundred }))
		_, err := e.svc.SubmitAnalyze(ownerCtx(), rsWith(rsBody, func(r *AnalyzeRequest) { r.Hints = []string{"tag101"} }))
		var ref FieldRefusal
		require.ErrorAs(t, err, &ref)
		assert.Equal(t, "hints", ref.Field)
		assert.True(t, e.amendment(first.JobID).IsZero())
		res := e.submit(ownerCtx(), rsWith(rsBody, func(r *AnalyzeRequest) { r.Hints = []string{"tag000"}; r.Note = "more" }))
		assertUpdated(t, res, first.JobID, "inbox_note")
	})
}

// slowResubmitDriver delays each resubmit lookup's and amendment read's
// answer, so concurrent resubmits all read before any writes unless they
// are serialised.
type slowResubmitDriver struct{ storage.StorageDriver }

func (d slowResubmitDriver) Jobs() storage.JobStore { return slowResubmitJobs{d.StorageDriver.Jobs()} }

type slowResubmitJobs struct{ storage.JobStore }

func (j slowResubmitJobs) FindByResubmitKey(ctx context.Context, principal, key string, since time.Time) (*storage.Job, error) {
	got, err := j.JobStore.FindByResubmitKey(ctx, principal, key, since)
	time.Sleep(20 * time.Millisecond)
	return got, err
}

// Amendment answers after a wait too: without the per-key lock every
// concurrent merge reads the same sequence each round, one write wins
// per round, and the rest run out of attempts.
func (j slowResubmitJobs) Amendment(ctx context.Context, id string) (storage.JobAmendment, int64, error) {
	a, seq, err := j.JobStore.Amendment(ctx, id)
	time.Sleep(20 * time.Millisecond)
	return a, seq, err
}

// RunResubmitConcurrent: 20 concurrent resubmits with distinct notes
// make one job and lose no note.
func RunResubmitConcurrent(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	e := newRSEnv(t, slowResubmitDriver{newDriver(t)})
	first := e.submit(ownerCtx(), rsBody)
	var wg sync.WaitGroup
	errs := make([]error, 20)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			res, err := e.svc.SubmitAnalyze(ownerCtx(), rsWith(rsBody, func(r *AnalyzeRequest) { r.Note = fmt.Sprintf("note %02d", i) }))
			if err == nil && res.JobID != first.JobID {
				err = fmt.Errorf("resubmit %d answered job %s", i, res.JobID)
			}
			errs[i] = err
		}(i)
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	assert.Equal(t, 1, jobTotal(t, e.svc))
	assert.Len(t, e.amendment(first.JobID).Notes, 20, "every note is kept")
}

// raceJobs runs before, once, ahead of the first call it hooks: the
// earlier job moves on between the lookup and the merge's write.
type raceJobs struct {
	storage.JobStore
	once    sync.Once
	before  func()
	onAmend bool
}

func (j *raceJobs) Amend(ctx context.Context, id string, a storage.JobAmendment, seq int64, key string) (bool, error) {
	if j.onAmend {
		j.once.Do(j.before)
	}
	return j.JobStore.Amend(ctx, id, a, seq, key)
}

func (j *raceJobs) ReplacePendingPayload(ctx context.Context, id, payload, enc, key string) (bool, error) {
	if !j.onAmend {
		j.once.Do(j.before)
	}
	return j.JobStore.ReplacePendingPayload(ctx, id, payload, enc, key)
}

type raceDriver struct {
	storage.StorageDriver
	jobs *raceJobs
}

func (d raceDriver) Jobs() storage.JobStore { return d.jobs }

// RunResubmitRaces: a pending job that starts before its new wording
// lands gets today's answer; a running job that completes before the
// note lands takes the note on its object.
func RunResubmitRaces(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	t.Run("pending to running", func(t *testing.T) {
		base := newDriver(t)
		rj := &raceJobs{JobStore: base.Jobs()}
		e := newRSEnv(t, raceDriver{StorageDriver: base, jobs: rj})
		first := e.submit(ownerCtx(), rsBody)
		rj.before = func() { e.start(first.JobID) }
		res := e.submit(ownerCtx(), rsWith(rsBody, func(r *AnalyzeRequest) { r.Content = strings.ToUpper(rsBody.Content) }))
		assertDuplicate(t, res, first.JobID)
		assert.Equal(t, rsBody.Content, e.job(first.JobID).Payload)
	})
	t.Run("running to completed", func(t *testing.T) {
		base := newDriver(t)
		rj := &raceJobs{JobStore: base.Jobs(), onAmend: true}
		e := newRSEnv(t, raceDriver{StorageDriver: base, jobs: rj})
		first := e.submit(ownerCtx(), rsBody)
		e.start(first.JobID)
		var objID string
		rj.before = func() { objID = e.complete(first.JobID, "first", []string{"otters"}, nil) }
		res := e.submit(ownerCtx(), rsWith(rsBody, func(r *AnalyzeRequest) { r.Note = "second" }))
		assertUpdated(t, res, first.JobID, "inbox_note")
		assert.Equal(t, "first\n\nsecond", e.object(objID).InboxNote)
	})
}

// RunResubmitSweep: the sweep clears the resubmit key and a left-over
// amendment; before that, a left-over amendment on a completed job is
// applied by the next resubmit's object path.
func RunResubmitSweep(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	e := newRSEnv(t, newDriver(t))
	first := e.submit(ownerCtx(), rsBody)
	e.start(first.JobID)
	e.submit(ownerCtx(), rsWith(rsBody, func(r *AnalyzeRequest) { r.Note = "left over"; r.Hints = []string{"later"} }))
	objID := e.complete(first.JobID, "first", []string{"otters"}, nil)
	require.Equal(t, []string{"left over"}, e.amendment(first.JobID).Notes, "a plain completion leaves the amendment")

	res := e.submit(ownerCtx(), rsWith(rsBody, func(r *AnalyzeRequest) { r.Note = "newest" }))
	assertUpdated(t, res, first.JobID, "inbox_note", "tags")
	obj := e.object(objID)
	assert.Equal(t, "first\n\nleft over\n\nnewest", obj.InboxNote)
	assert.Equal(t, []string{"otters", "later"}, userLabels(obj.Tags))

	e.clk.Advance(DedupWindow + time.Second)
	_, err := e.svc.SweepDedupKeys(context.Background())
	require.NoError(t, err)
	assert.True(t, e.amendment(first.JobID).IsZero())
	got, err := e.drv.Jobs().FindByResubmitKey(context.Background(), "", e.svc.admit().storedResubmitKey(mustResubmitKey(t, rsBody)), time.Time{})
	require.NoError(t, err)
	assert.Nil(t, got)
}

// RunResubmitJobViews: no job view returns the amendment, and a
// restricted principal reads no job at all.
func RunResubmitJobViews(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	e := newRSEnv(t, newDriver(t))
	first := e.submit(ownerCtx(), rsBody)
	e.submit(ownerCtx(), rsWith(rsBody, func(r *AnalyzeRequest) { r.Note = "amended secret" }))
	j, err := e.svc.GetJob(ownerCtx(), first.JobID)
	require.NoError(t, err)
	b, err := json.Marshal(j)
	require.NoError(t, err)
	assert.NotContains(t, string(b), "amended secret")
	assert.NotContains(t, string(b), "amendment")
	list, _, err := e.svc.ListJobs(ownerCtx(), storage.JobFilter{})
	require.NoError(t, err)
	b, err = json.Marshal(list)
	require.NoError(t, err)
	assert.NotContains(t, string(b), "amended secret")

	ctx := principalCtx(t, "prn_a")
	_, err = e.svc.GetJob(ctx, first.JobID)
	assert.ErrorIs(t, err, storage.ErrRestrictedViewer)
	_, _, err = e.svc.ListJobs(ctx, storage.JobFilter{})
	assert.ErrorIs(t, err, storage.ErrRestrictedViewer)
}

func TestResubmitRows(t *testing.T)       { RunResubmitRows(t, sqliteDriver) }
func TestResubmitAppend(t *testing.T)     { RunResubmitAppend(t, sqliteDriver) }
func TestResubmitRestricted(t *testing.T) { RunResubmitRestricted(t, sqliteDriver) }
func TestResubmitOutOfScope(t *testing.T) { RunResubmitOutOfScope(t, sqliteDriver) }
func TestResubmitBounds(t *testing.T)     { RunResubmitBounds(t, sqliteDriver) }
func TestResubmitConcurrent(t *testing.T) { RunResubmitConcurrent(t, sqliteDriver) }
func TestResubmitRaces(t *testing.T)      { RunResubmitRaces(t, sqliteDriver) }
func TestResubmitSweep(t *testing.T)      { RunResubmitSweep(t, sqliteDriver) }
func TestResubmitJobViews(t *testing.T)   { RunResubmitJobViews(t, sqliteDriver) }

// The capture answers carry what the merge did: page, selection and
// element through CaptureResult, an item through CaptureItemResult.
func TestResubmitCaptureAnswers(t *testing.T) {
	e := newRSEnv(t, sqliteDriver(t))
	sub := CaptureSubmissionWire{Note: "first"}
	page := CapturePageWire{URL: "https://example.com/p", Content: "page text", CaptureSubmissionWire: sub}
	p1, err := e.svc.SubmitCapture(ownerCtx(), page)
	require.NoError(t, err)
	page.Content = "PAGE  text"
	p2, err := e.svc.SubmitCapture(ownerCtx(), page)
	require.NoError(t, err)
	assert.Equal(t, CaptureResult{JobID: p1.JobID, DuplicateAgeS: 0, Resubmit: ResubmitUpdated, Updated: []string{"raw_content"}}, p2)

	sel := CaptureSelectionWire{URL: "https://example.com/p", Selection: "a passage", CaptureSubmissionWire: sub}
	s1, err := e.svc.SubmitCapture(ownerCtx(), sel)
	require.NoError(t, err)
	sel.Note = "second"
	s2, err := e.svc.SubmitCapture(ownerCtx(), sel)
	require.NoError(t, err)
	assert.Equal(t, s1.JobID, s2.JobID)
	assert.Equal(t, []string{"inbox_note"}, s2.Updated)

	el := CaptureElementWire{URL: "https://example.com/p", Elements: []CaptureElement{{Selector: "#a", Content: "element text"}}, CaptureSubmissionWire: sub}
	el1, err := e.svc.SubmitCapture(ownerCtx(), el)
	require.NoError(t, err)
	el.Hints = []string{"new"}
	el2, err := e.svc.SubmitCapture(ownerCtx(), el)
	require.NoError(t, err)
	assert.Equal(t, el1.JobID, el2.JobID)
	assert.Equal(t, ResubmitUpdated, el2.Resubmit)
	assert.Equal(t, []string{"tags"}, el2.Updated)

	item := CaptureItemWire{Content: "item text", Source: "https://example.com/i/1", List: &ItemList{URL: "https://example.com/list"}, CaptureSubmissionWire: sub}
	i1, err := e.svc.CaptureItem(ownerCtx(), item)
	require.NoError(t, err)
	item.Note = "second"
	i2, err := e.svc.CaptureItem(ownerCtx(), item)
	require.NoError(t, err)
	assert.Equal(t, i1.JobID, i2.JobID)
	assert.Equal(t, ResubmitUpdated, i2.Resubmit)
	assert.Equal(t, []string{"inbox_note"}, i2.Updated)
	assert.False(t, i2.Accepted(), "a merge is answered 200")
}
