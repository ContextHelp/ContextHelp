package storagetest

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// JobCaptureLinkConformance pins Job.UserPartOf, Job.UserListOf and
// Job.UserSittingID: the object a capture's result is linked part-of,
// the list an item capture's result is linked into and the sitting the
// capture was taken in are stored with the job and come back on every
// read, the claim the worker takes included. A job that carries none
// reads back empty.
func JobCaptureLinkConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	jobs := drv.Jobs()
	now := fixtureTime()
	mk := func(id, partOf, listOf, sitting string) {
		t.Helper()
		if err := jobs.Create(ctx, &storage.Job{
			ID: id, Type: "ingest:text", Status: storage.JobPending, Payload: id, Pipeline: "text.short",
			MaxRetries: 1, CreatedAt: now, UpdatedAt: now, UserPartOf: partOf, UserListOf: listOf, UserSittingID: sitting,
		}); err != nil {
			t.Fatalf("Create %s: %v", id, err)
		}
	}
	check := func(what string, j *storage.Job, partOf, listOf, sitting string) {
		t.Helper()
		if j == nil {
			t.Fatalf("%s: no job", what)
		}
		if j.UserPartOf != partOf || j.UserListOf != listOf || j.UserSittingID != sitting {
			t.Errorf("%s: part of %q list of %q sitting %q, want %q %q %q", what,
				j.UserPartOf, j.UserListOf, j.UserSittingID, partOf, listOf, sitting)
		}
	}
	mk("jcl-1", "obj-page", "", "sit-1")
	got, err := jobs.Get(ctx, "jcl-1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	check("Get", got, "obj-page", "", "sit-1")

	claimed, err := jobs.AcquireNext(ctx)
	if err != nil {
		t.Fatalf("AcquireNext: %v", err)
	}
	check("AcquireNext", claimed, "obj-page", "", "sit-1")

	mk("jcl-2", "", "", "")
	plain, err := jobs.Get(ctx, "jcl-2")
	if err != nil {
		t.Fatalf("Get plain: %v", err)
	}
	check("Get plain", plain, "", "", "")

	mk("jcl-3", "", "obj-list", "")
	item, err := jobs.Get(ctx, "jcl-3")
	if err != nil {
		t.Fatalf("Get item: %v", err)
	}
	check("Get item", item, "", "obj-list", "")
	sawItem := false
	for range 3 {
		next, err := jobs.AcquireNext(ctx)
		if err != nil {
			t.Fatalf("AcquireNext item: %v", err)
		}
		if next == nil {
			break
		}
		if next.ID == "jcl-3" {
			sawItem = true
			check("AcquireNext item", next, "", "obj-list", "")
		}
	}
	if !sawItem {
		t.Errorf("AcquireNext never claimed jcl-3")
	}

	list, _, err := jobs.List(ctx, storage.JobFilter{Limit: 10})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, j := range list {
		switch j.ID {
		case "jcl-1":
			check("List", j, "obj-page", "", "sit-1")
		case "jcl-3":
			check("List item", j, "", "obj-list", "")
		}
	}
}
