package storagetest

import (
	"context"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// JobDedupKeyConformance pins the content-dedup column: a job is found by
// its principal and stored key within a window, in any status; the
// retention clear and both erasure paths (object delete, erasure by
// source key) leave no key behind, on finished jobs too.
func JobDedupKeyConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	now := fixtureTime().UTC()
	jobs := drv.Jobs()
	mk := func(id, principal, key string, status storage.JobStatus, at time.Time, edit func(*storage.Job)) {
		t.Helper()
		j := &storage.Job{ID: id, Type: "ingest:text", Status: status, Payload: "p", Pipeline: "text.short",
			MaxRetries: 3, CreatedAt: at, UpdatedAt: at, UserPrincipal: principal, DedupKey: key}
		if edit != nil {
			edit(j)
		}
		if err := jobs.Create(ctx, j); err != nil {
			t.Fatalf("create %s: %v", id, err)
		}
	}
	find := func(principal, key string, since time.Time) string {
		t.Helper()
		j, err := jobs.FindByDedupKey(ctx, principal, key, since)
		if err != nil {
			t.Fatalf("find: %v", err)
		}
		if j == nil {
			return ""
		}
		return j.ID
	}

	t.Run("find", func(t *testing.T) {
		checkFindByKey(t, mk, find, now, "dk", "prn_a", "k1", storage.JobFailed)
	})

	t.Run("clear", func(t *testing.T) {
		n, err := jobs.ClearDedupKeys(ctx, now.Add(-2*time.Minute))
		if err != nil || n != 1 {
			t.Fatalf("clear = %d, %v; want 1 (dk-old)", n, err)
		}
		if got := find("prn_a", "k1", now.Add(-time.Hour)); got != "dk-new" {
			t.Errorf("after clear = %q, want dk-new", got)
		}
		if n, err := jobs.ClearDedupKeys(ctx, now.Add(time.Second)); err != nil || n != 2 {
			t.Fatalf("clear all = %d, %v; want 2", n, err)
		}
		if got := find("prn_a", "k1", now.Add(-time.Hour)); got != "" {
			t.Errorf("after clearing all = %q, want none", got)
		}
	})

	t.Run("erasure", func(t *testing.T) {
		if err := drv.Objects().Create(ctx, &storage.KnowledgeObject{
			ID: "dk-obj", Type: "text", RawContent: "x", ContentHash: "sha256:dk-obj",
			Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("create object: %v", err)
		}
		mk("dk-result", "prn_a", "k2", storage.JobCompleted, now, func(j *storage.Job) { j.ResultID = "dk-obj" })
		mk("dk-src-done", "prn_a", "k3", storage.JobCompleted, now, func(j *storage.Job) { j.UserSourceKey = "src-1" })
		mk("dk-src-failed", "prn_a", "k4", storage.JobFailed, now, func(j *storage.Job) { j.UserSourceKey = "src-1" })
		if err := drv.Objects().Delete(ctx, "dk-obj"); err != nil {
			t.Fatalf("delete object: %v", err)
		}
		if err := drv.Tombstones().Put(ctx, &storage.ErasureTombstone{SourceKey: "src-1", Source: "test"}); err != nil {
			t.Fatalf("erase by source key: %v", err)
		}
		for _, key := range []string{"k2", "k3", "k4"} {
			if got := find("prn_a", key, now.Add(-time.Hour)); got != "" {
				t.Errorf("key %s still finds %s after erasure", key, got)
			}
		}
	})
}

// jobMaker creates a job carrying key under the conformance suite's own
// key column; edit, when set, adjusts the job before it is stored.
type jobMaker func(id, principal, key string, status storage.JobStatus, at time.Time, edit func(*storage.Job))

// checkFindByKey pins a key lookup (find): of principal's jobs carrying
// key, the newest created within the window, in any status; never
// another principal's, never one outside the window, never for an empty
// key. It creates <prefix>-old (completed), <prefix>-new (newest) and
// <prefix>-other (another principal's).
func checkFindByKey(t *testing.T, mk jobMaker, find func(principal, key string, since time.Time) string,
	now time.Time, prefix, principal, key string, newest storage.JobStatus) {
	t.Helper()
	mk(prefix+"-old", principal, key, storage.JobCompleted, now.Add(-5*time.Minute), nil)
	mk(prefix+"-new", principal, key, newest, now.Add(-time.Minute), nil)
	mk(prefix+"-other", "prn_b", key, storage.JobPending, now, nil)
	if got := find(principal, key, now.Add(-10*time.Minute)); got != prefix+"-new" {
		t.Errorf("newest in window = %q, want %s-new", got, prefix)
	}
	if got := find(principal, key, now.Add(-30*time.Second)); got != "" {
		t.Errorf("outside window = %q, want none", got)
	}
	if got := find("prn_c", key, now.Add(-time.Hour)); got != "" {
		t.Errorf("another principal = %q, want none", got)
	}
	if got := find(principal, "", now.Add(-time.Hour)); got != "" {
		t.Errorf("empty key = %q, want none", got)
	}
}
