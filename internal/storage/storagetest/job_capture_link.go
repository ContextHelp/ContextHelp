package storagetest

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// JobCaptureLinkConformance pins Job.UserPartOf and Job.UserSittingID:
// the object a capture's result is linked part-of and the sitting the
// capture was taken in are stored with the job and come back on every
// read, the claim the worker takes included. A job that carries neither
// reads back empty.
func JobCaptureLinkConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	jobs := drv.Jobs()
	now := fixtureTime()
	mk := func(id, partOf, sitting string) {
		t.Helper()
		if err := jobs.Create(ctx, &storage.Job{
			ID: id, Type: "ingest:text", Status: storage.JobPending, Payload: id, Pipeline: "text.short",
			MaxRetries: 1, CreatedAt: now, UpdatedAt: now, UserPartOf: partOf, UserSittingID: sitting,
		}); err != nil {
			t.Fatalf("Create %s: %v", id, err)
		}
	}
	check := func(what string, j *storage.Job, partOf, sitting string) {
		t.Helper()
		if j == nil {
			t.Fatalf("%s: no job", what)
		}
		if j.UserPartOf != partOf || j.UserSittingID != sitting {
			t.Errorf("%s: part of %q sitting %q, want %q %q", what, j.UserPartOf, j.UserSittingID, partOf, sitting)
		}
	}
	mk("jcl-1", "obj-page", "sit-1")
	got, err := jobs.Get(ctx, "jcl-1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	check("Get", got, "obj-page", "sit-1")

	claimed, err := jobs.AcquireNext(ctx)
	if err != nil {
		t.Fatalf("AcquireNext: %v", err)
	}
	check("AcquireNext", claimed, "obj-page", "sit-1")

	mk("jcl-2", "", "")
	plain, err := jobs.Get(ctx, "jcl-2")
	if err != nil {
		t.Fatalf("Get plain: %v", err)
	}
	check("Get plain", plain, "", "")

	list, _, err := jobs.List(ctx, storage.JobFilter{Limit: 10})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, j := range list {
		if j.ID == "jcl-1" {
			check("List", j, "obj-page", "sit-1")
		}
	}
}
