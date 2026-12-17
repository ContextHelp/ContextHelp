package storagetest

import (
	"context"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// JobPendingCountsConformance pins the admission counts: pending jobs of
// one admission scope, every pending job (unscoped ones included), and
// those held back past now; jobs in any other status count toward none.
func JobPendingCountsConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	now := fixtureTime().UTC()
	jobs := drv.Jobs()
	mk := func(id, scope string, status storage.JobStatus, runAfter *time.Time) {
		t.Helper()
		j := &storage.Job{ID: id, Type: "ingest:text", Status: status, Payload: "p", Pipeline: "text.short",
			MaxRetries: 3, CreatedAt: now, UpdatedAt: now, AdmissionScope: scope, RunAfter: runAfter}
		if err := jobs.Create(ctx, j); err != nil {
			t.Fatalf("create %s: %v", id, err)
		}
	}
	later, earlier := now.Add(time.Minute), now.Add(-time.Minute)
	mk("pc-a1", "principal:a", storage.JobPending, &later)
	mk("pc-a2", "principal:a", storage.JobPending, &earlier)
	mk("pc-a3", "principal:a", storage.JobRunning, nil)
	mk("pc-a4", "principal:a", storage.JobFailed, &later)
	mk("pc-b1", "principal:b", storage.JobPending, nil)
	mk("pc-n1", "", storage.JobPending, &later)
	mk("pc-o1", "owner", storage.JobCompleted, nil)
	for scope, want := range map[string]int{"principal:a": 2, "principal:b": 1, "owner": 0, "unresolved": 0} {
		c, err := jobs.PendingCounts(ctx, scope, now)
		if err != nil {
			t.Fatalf("%s: %v", scope, err)
		}
		if c != (storage.PendingCounts{InScope: want, Total: 4, Waiting: 2}) {
			t.Errorf("%s: %+v, want in scope %d, total 4, waiting 2", scope, c, want)
		}
	}
}
