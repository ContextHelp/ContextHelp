package jobs

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// fakeReplacer records the replacements the worker asks for and answers
// as told.
type fakeReplacer struct {
	calls []storageutil.BodyReplacement
	ids   []string
	out   storageutil.ReplaceOutcome
	err   error
}

func (f *fakeReplacer) replace(_ context.Context, id string, r storageutil.BodyReplacement) (storageutil.ReplaceOutcome, error) {
	f.calls = append(f.calls, r)
	f.ids = append(f.ids, id)
	return f.out, f.err
}

// keyedEnv stores one object under key "doc:k" through a first job on the
// test.seen pipeline, then installs the fake replacer and resets the step's
// record, so a later run tells whether the pipeline ran again.
func keyedEnv(t *testing.T, f *fakeReplacer) (*submissionEnv, *seenDraft, string) {
	t.Helper()
	seen := &seenDraft{}
	e := newSubmissionEnv(t, seen)
	first := makeJob("job-k1")
	first.Pipeline = "test.seen"
	first.Payload = "first body"
	first.UserSourceKey = "doc:k"
	r := e.run(t, first)
	seen.got = nil
	e.pool.SetReplaceBody(f.replace)
	return e, seen, r.ResultID
}

func keyedJob(id, typ, body string) *storage.Job {
	j := makeJob(id)
	j.Type = typ
	j.Pipeline = "test.seen"
	j.Payload = body
	j.UserSourceKey = "doc:k"
	j.UserNote = "new note"
	return j
}

// A different body under the stored key goes to the replacement, before
// any pipeline runs; the job answers the stored object.
func TestKeyedBodyReplacedWithoutPipelineRun(t *testing.T) {
	f := &fakeReplacer{out: storageutil.BodyReplaced}
	e, seen, id := keyedEnv(t, f)

	got := e.run(t, keyedJob("job-k2", "ingest:text", "second body"))
	if got.ResultID != id {
		t.Fatalf("result %s, want the stored object %s", got.ResultID, id)
	}
	if len(f.calls) != 1 || f.ids[0] != id {
		t.Fatalf("replacements: %v %+v", f.ids, f.calls)
	}
	r := f.calls[0]
	if r.Content != "second body" || r.Pipeline != "test.seen" || r.Raw || r.Submission.Note != "new note" {
		t.Errorf("replacement: %+v", r)
	}
	if seen.got != nil {
		t.Error("the job's pipeline ran; the replacement derives the object")
	}
}

// The same body: no replacement, no pipeline run. The replacement applies
// the submission (the note, the reinforcement) to the row it loaded; the
// worker writes nothing of its own, so a snapshot of its load cannot undo a
// write that landed since. The job answers with the object.
func TestKeyedSameBodyUpdatesNoteWithoutPipelineRun(t *testing.T) {
	f := &fakeReplacer{out: storageutil.BodyKept}
	e, seen, id := keyedEnv(t, f)

	got := e.run(t, keyedJob("job-k2", "ingest:text", "first body"))
	if got.ResultID != id {
		t.Fatalf("result %s, want %s", got.ResultID, id)
	}
	if seen.got != nil {
		t.Error("the pipeline ran for an unchanged body")
	}
	obj := e.object(t, id)
	if obj.InboxNote != "" || obj.RawContent != "first body" || obj.ReinforcementCount != 1 {
		t.Errorf("the worker wrote the object itself: note=%q raw=%q count=%d", obj.InboxNote, obj.RawContent, obj.ReinforcementCount)
	}
}

// A refusal fails the job at once, with its reason, never retried.
func TestKeyedBodyRefusalFailsJobPermanently(t *testing.T) {
	f := &fakeReplacer{err: &pipeline.PermanentError{Err: errors.New("object is under active hold")}}
	e, _, _ := keyedEnv(t, f)

	job := keyedJob("job-k2", "ingest:text", "second body")
	if err := e.q.Enqueue(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	got := runUntilDone(t, e.pool, e.q, job.ID)
	if got.Status != storage.JobFailed || !strings.Contains(got.Error, "hold") || got.RetryCount != 0 {
		t.Fatalf("job: status=%s retries=%d error=%q", got.Status, got.RetryCount, got.Error)
	}
}

// A pipeline that does not derive the object from the submitted content
// (a fetch, a container export: the replacement answers NotABody, whatever
// the job type) takes the pipeline path: the pipeline runs and the stored
// object is updated as before; nothing is replaced.
func TestKeyedNotABodyRunsPipeline(t *testing.T) {
	for _, typ := range []string{"ingest:url", "ingest:auto", "ingest:text"} {
		t.Run(typ, func(t *testing.T) {
			f := &fakeReplacer{out: storageutil.NotABody}
			e, seen, id := keyedEnv(t, f)

			got := e.run(t, keyedJob("job-k2", typ, "second body"))
			if got.Status != storage.JobCompleted || got.ResultID != id {
				t.Fatalf("job: status=%s result %s, want completed on %s", got.Status, got.ResultID, id)
			}
			if seen.got == nil {
				t.Error("the pipeline did not run for a NotABody re-submission")
			}
			obj := e.object(t, id)
			if obj.RawContent != "first body" || obj.InboxNote != "new note" {
				t.Errorf("object: raw=%q note=%q", obj.RawContent, obj.InboxNote)
			}
		})
	}
}

// The replacement carries what the submission asked beyond its body: the
// ambient context and --no-fanout.
func TestKeyedBodyCarriesAmbientAndNoFanOut(t *testing.T) {
	f := &fakeReplacer{out: storageutil.BodyReplaced}
	e, _, _ := keyedEnv(t, f)

	job := keyedJob("job-k2", "ingest:text:nofanout", "second body")
	job.UserAmbient = &storage.AmbientContext{Source: "clipboard", Fingerprint: "fp-2"}
	e.run(t, job)
	if len(f.calls) != 1 {
		t.Fatalf("replacements: %+v", f.calls)
	}
	r := f.calls[0]
	if !r.NoFanOut || r.Ambient == nil || r.Ambient.Source != "clipboard" || r.Ambient.Fingerprint != "fp-2" {
		t.Errorf("replacement: nofanout=%v ambient=%+v", r.NoFanOut, r.Ambient)
	}
}

func TestIsIngest(t *testing.T) {
	for typ, want := range map[string]bool{
		"ingest:text": true, "ingest:text:nofanout": true, "ingest:auto": true,
		"ingest:url": true, "ingest:feed": true,
		"object:reprocess": false, "": false,
	} {
		if got := isIngest(typ); got != want {
			t.Errorf("isIngest(%q) = %v, want %v", typ, got, want)
		}
	}
}
