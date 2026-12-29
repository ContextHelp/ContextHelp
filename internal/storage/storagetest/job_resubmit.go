package storagetest

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// JobResubmitConformance pins the resubmit columns: a job is found by
// its principal and resubmit key within a window; a pending job's
// payload is replaced only while it is pending; an amendment is written
// only while the job is pending or running and its sequence has not
// moved; completion against a sequence that moved writes nothing, and a
// completion that lands blanks the amendment. The retention clear and
// both erasure paths leave no resubmit key and no amendment behind.
func JobResubmitConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	s := &resubmitSuite{ctx: context.Background(), now: fixtureTime().UTC(), drv: drv, jobs: drv.Jobs()}
	t.Run("find", func(t *testing.T) {
		mk := func(id, principal, key string, status storage.JobStatus, at time.Time, edit func(*storage.Job)) {
			s.mk(t, id, principal, key, status, at, edit)
		}
		find := func(principal, key string, since time.Time) string { return s.find(t, principal, key, since) }
		checkFindByKey(t, mk, find, s.now, "rk", "", "r1", storage.JobRunning)
	})
	t.Run("replace pending payload", func(t *testing.T) { resubmitReplacePending(t, s) })
	t.Run("swap pending payload", func(t *testing.T) { resubmitSwapPending(t, s) })
	t.Run("amend", func(t *testing.T) { resubmitAmend(t, s) })
	t.Run("complete amended", func(t *testing.T) { resubmitCompleteAmended(t, s) })
	t.Run("set dedup key", func(t *testing.T) { resubmitSetDedupKey(t, s) })
	t.Run("clear", func(t *testing.T) { resubmitClear(t, s) })
	t.Run("erasure", func(t *testing.T) { resubmitErasure(t, s) })
}

// resubmitSuite is the state JobResubmitConformance's subtests share:
// they run in order over one driver, and later ones read jobs earlier
// ones created.
type resubmitSuite struct {
	ctx  context.Context
	now  time.Time
	drv  storage.StorageDriver
	jobs storage.JobStore
}

// mk creates a job carrying resubmit key key (and its own dedup key
// dk-<id>).
func (s *resubmitSuite) mk(t *testing.T, id, principal, key string, status storage.JobStatus, at time.Time, edit func(*storage.Job)) {
	t.Helper()
	j := &storage.Job{ID: id, Type: "ingest:text", Status: status, Payload: "p", Pipeline: "text.short",
		MaxRetries: 3, CreatedAt: at, UpdatedAt: at, UserPrincipal: principal, DedupKey: "dk-" + id, ResubmitKey: key}
	if edit != nil {
		edit(j)
	}
	if err := s.jobs.Create(s.ctx, j); err != nil {
		t.Fatalf("create %s: %v", id, err)
	}
}

// find is the id of the job FindByResubmitKey answers, or "".
func (s *resubmitSuite) find(t *testing.T, principal, key string, since time.Time) string {
	t.Helper()
	j, err := s.jobs.FindByResubmitKey(s.ctx, principal, key, since)
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	if j == nil {
		return ""
	}
	return j.ID
}

// amendment is the job's stored amendment and its sequence.
func (s *resubmitSuite) amendment(t *testing.T, id string) (storage.JobAmendment, int64) {
	t.Helper()
	a, seq, err := s.jobs.Amendment(s.ctx, id)
	if err != nil {
		t.Fatalf("amendment of %s: %v", id, err)
	}
	return a, seq
}

func resubmitReplacePending(t *testing.T, s *resubmitSuite) {
	s.mk(t, "rp-pending", "", "r2", storage.JobPending, s.now, nil)
	s.mk(t, "rp-running", "", "r3", storage.JobRunning, s.now, nil)
	ok, err := s.jobs.ReplacePendingPayload(s.ctx, "rp-pending", "new wording", "", "dk-new")
	if err != nil || !ok {
		t.Fatalf("replace pending = %v, %v; want true", ok, err)
	}
	j, err := s.jobs.Get(s.ctx, "rp-pending")
	if err != nil || j.Payload != "new wording" {
		t.Fatalf("payload after replace = %q, %v", j.Payload, err)
	}
	if got, _ := s.jobs.FindByDedupKey(s.ctx, "", "dk-new", s.now.Add(-time.Hour)); got == nil || got.ID != "rp-pending" {
		t.Errorf("dedup key not replaced: %+v", got)
	}
	ok, err = s.jobs.ReplacePendingPayload(s.ctx, "rp-running", "new wording", "", "dk-x")
	if err != nil || ok {
		t.Fatalf("replace running = %v, %v; want false", ok, err)
	}
	if j, _ := s.jobs.Get(s.ctx, "rp-running"); j.Payload != "p" {
		t.Errorf("running payload changed to %q", j.Payload)
	}
}

// A swap lands only on a pending job still holding the payload it names.
func resubmitSwapPending(t *testing.T, s *resubmitSuite) {
	s.mk(t, "sw-pending", "", "", storage.JobPending, s.now, nil)
	s.mk(t, "sw-running", "", "", storage.JobRunning, s.now, nil)
	later := s.now.Add(time.Hour).Truncate(time.Second)
	swap := func(id, old, payload string, at *time.Time, want bool) {
		t.Helper()
		ok, err := s.jobs.SwapPendingPayload(s.ctx, id, old, payload, at)
		if err != nil || ok != want {
			t.Fatalf("swap %s over %q = %v, %v; want %v", id, old, ok, err, want)
		}
	}
	swap("sw-pending", "p", "second", &later, true)
	swap("sw-pending", "p", "stale", nil, false)
	swap("sw-pending", "second", "third", nil, true)
	swap("sw-running", "p", "second", nil, false)
	j, err := s.jobs.Get(s.ctx, "sw-pending")
	if err != nil || j.Payload != "third" || j.RunAfter == nil || !j.RunAfter.Equal(later) {
		t.Fatalf("job = %+v, %v; want third, run after %s", j, err, later)
	}
}

func resubmitAmend(t *testing.T, s *resubmitSuite) {
	s.mk(t, "am-pending", "", "r4", storage.JobPending, s.now, nil)
	s.mk(t, "am-done", "", "r5", storage.JobCompleted, s.now, nil)
	if a, seq := s.amendment(t, "am-pending"); !a.IsZero() || seq != 0 {
		t.Fatalf("fresh job amendment = %+v seq %d, want none, 0", a, seq)
	}
	first := storage.JobAmendment{Notes: []string{"second thought"}, Hints: []string{"later"}}
	if ok, err := s.jobs.Amend(s.ctx, "am-pending", first, 0, "dk-amended"); err != nil || !ok {
		t.Fatalf("amend = %v, %v; want true", ok, err)
	}
	if a, seq := s.amendment(t, "am-pending"); !reflect.DeepEqual(a, first) || seq != 1 {
		t.Errorf("amendment = %+v seq %d, want %+v seq 1", a, seq, first)
	}
	if got, _ := s.jobs.FindByDedupKey(s.ctx, "", "dk-amended", s.now.Add(-time.Hour)); got == nil || got.ID != "am-pending" {
		t.Errorf("dedup key not replaced with the amendment: %+v", got)
	}
	if ok, err := s.jobs.Amend(s.ctx, "am-pending", storage.JobAmendment{Notes: []string{"stale"}}, 0, ""); err != nil || ok {
		t.Fatalf("amend on a moved sequence = %v, %v; want false", ok, err)
	}
	if ok, err := s.jobs.Amend(s.ctx, "am-done", first, 0, ""); err != nil || ok {
		t.Fatalf("amend a completed job = %v, %v; want false", ok, err)
	}
	if ok, err := s.jobs.Amend(s.ctx, "am-pending", storage.JobAmendment{Notes: []string{"a", "b"}}, 1, ""); err != nil || !ok {
		t.Fatalf("amend again = %v, %v; want true", ok, err)
	}
	if got, _ := s.jobs.FindByDedupKey(s.ctx, "", "dk-amended", s.now.Add(-time.Hour)); got == nil {
		t.Errorf("an amendment with no key dropped the dedup key")
	}
	if j, err := s.jobs.Get(s.ctx, "am-pending"); err != nil || j.Payload != "p" || j.UserNote != "" {
		t.Errorf("amend touched the job's request: %+v, %v", j, err)
	}
}

func resubmitCompleteAmended(t *testing.T, s *resubmitSuite) {
	s.mk(t, "ca", "", "r6", storage.JobRunning, s.now, nil)
	if ok, err := s.jobs.Amend(s.ctx, "ca", storage.JobAmendment{Notes: []string{"n"}}, 0, ""); err != nil || !ok {
		t.Fatalf("amend = %v, %v", ok, err)
	}
	if ok, err := s.jobs.CompleteAmended(s.ctx, "ca", "obj-1", 0); err != nil || ok {
		t.Fatalf("complete on a moved sequence = %v, %v; want false", ok, err)
	}
	if j, _ := s.jobs.Get(s.ctx, "ca"); j.Status != storage.JobRunning {
		t.Fatalf("status after a refused completion = %s, want running", j.Status)
	}
	if ok, err := s.jobs.CompleteAmended(s.ctx, "ca", "obj-1", 1); err != nil || !ok {
		t.Fatalf("complete = %v, %v; want true", ok, err)
	}
	j, err := s.jobs.Get(s.ctx, "ca")
	if err != nil || j.Status != storage.JobCompleted || j.ResultID != "obj-1" {
		t.Fatalf("after completion: %+v, %v", j, err)
	}
	if a, _ := s.amendment(t, "ca"); !a.IsZero() {
		t.Errorf("completion kept the amendment: %+v", a)
	}
}

func resubmitSetDedupKey(t *testing.T, s *resubmitSuite) {
	s.mk(t, "sd", "", "r7", storage.JobCompleted, s.now, nil)
	if err := s.jobs.SetDedupKey(s.ctx, "sd", "dk-merged"); err != nil {
		t.Fatalf("set dedup key: %v", err)
	}
	if got, _ := s.jobs.FindByDedupKey(s.ctx, "", "dk-merged", s.now.Add(-time.Hour)); got == nil || got.ID != "sd" {
		t.Errorf("dedup key not set: %+v", got)
	}
}

func resubmitClear(t *testing.T, s *resubmitSuite) {
	s.mk(t, "cl-old", "", "r8", storage.JobPending, s.now.Add(-20*time.Minute), nil)
	if ok, err := s.jobs.Amend(s.ctx, "cl-old", storage.JobAmendment{Notes: []string{"left over"}}, 0, ""); err != nil || !ok {
		t.Fatalf("amend = %v, %v", ok, err)
	}
	if _, err := s.jobs.ClearDedupKeys(s.ctx, s.now.Add(-10*time.Minute)); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if got := s.find(t, "", "r8", time.Time{}); got != "" {
		t.Errorf("resubmit key outlived the clear on %s", got)
	}
	if a, _ := s.amendment(t, "cl-old"); !a.IsZero() {
		t.Errorf("amendment outlived the clear: %+v", a)
	}
	if got := s.find(t, "", "r6", time.Time{}); got != "ca" {
		t.Errorf("a key inside the window was cleared: %q", got)
	}
}

func resubmitErasure(t *testing.T, s *resubmitSuite) {
	if err := s.drv.Objects().Create(s.ctx, &storage.KnowledgeObject{
		ID: "rk-obj", Type: "text", RawContent: "x", ContentHash: "sha256:rk-obj",
		Status: storage.ObjectStatusActive, CreatedAt: s.now, UpdatedAt: s.now,
	}); err != nil {
		t.Fatalf("create object: %v", err)
	}
	s.mk(t, "er-result", "", "r9", storage.JobRunning, s.now, func(j *storage.Job) { j.ResultID = "rk-obj" })
	s.mk(t, "er-src", "", "r10", storage.JobRunning, s.now, func(j *storage.Job) { j.UserSourceKey = "rk-src" })
	for _, id := range []string{"er-result", "er-src"} {
		if ok, err := s.jobs.Amend(s.ctx, id, storage.JobAmendment{Notes: []string{"private"}}, 0, ""); err != nil || !ok {
			t.Fatalf("amend %s = %v, %v", id, ok, err)
		}
	}
	if err := s.jobs.Complete(s.ctx, "er-result", "rk-obj"); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if err := s.jobs.Complete(s.ctx, "er-src", ""); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if err := s.drv.Objects().Delete(s.ctx, "rk-obj"); err != nil {
		t.Fatalf("delete object: %v", err)
	}
	if err := s.drv.Tombstones().Put(s.ctx, &storage.ErasureTombstone{SourceKey: "rk-src", Source: "test"}); err != nil {
		t.Fatalf("erase by source key: %v", err)
	}
	for _, key := range []string{"r9", "r10"} {
		if got := s.find(t, "", key, time.Time{}); got != "" {
			t.Errorf("resubmit key %s still finds %s after erasure", key, got)
		}
	}
	for _, id := range []string{"er-result", "er-src"} {
		a, _, err := s.jobs.Amendment(s.ctx, id)
		if err == nil && !a.IsZero() {
			t.Errorf("amendment of %s outlived erasure: %+v", id, a)
		}
	}
}
