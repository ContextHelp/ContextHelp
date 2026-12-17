package storagetest

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// JobPendingCountsConformance pins the admission counts: pending jobs of
// one admission scope, and every pending job (unscoped ones included);
// jobs in any other status count toward neither.
func JobPendingCountsConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	now := fixtureTime().UTC()
	jobs := drv.Jobs()
	mk := func(id, scope string, status storage.JobStatus) {
		t.Helper()
		j := &storage.Job{ID: id, Type: "ingest:text", Status: status, Payload: "p", Pipeline: "text.short",
			MaxRetries: 3, CreatedAt: now, UpdatedAt: now, AdmissionScope: scope}
		if err := jobs.Create(ctx, j); err != nil {
			t.Fatalf("create %s: %v", id, err)
		}
	}
	mk("pc-a1", "principal:a", storage.JobPending)
	mk("pc-a2", "principal:a", storage.JobPending)
	mk("pc-a3", "principal:a", storage.JobRunning)
	mk("pc-a4", "principal:a", storage.JobFailed)
	mk("pc-b1", "principal:b", storage.JobPending)
	mk("pc-n1", "", storage.JobPending)
	mk("pc-o1", "owner", storage.JobCompleted)
	for scope, want := range map[string]int{"principal:a": 2, "principal:b": 1, "owner": 0, "unresolved": 0} {
		in, total, err := jobs.PendingCounts(ctx, scope)
		if err != nil {
			t.Fatalf("%s: %v", scope, err)
		}
		if in != want || total != 4 {
			t.Errorf("%s: (%d, %d), want (%d, 4)", scope, in, total, want)
		}
	}
}
