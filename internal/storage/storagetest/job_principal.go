package storagetest

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

const (
	jpPrincipal = "prn_writer"
	jpIdentity  = "idn_key"
)

// JobPrincipalConformance pins Job.UserPrincipal and Job.UserIdentity:
// the principal (and the identity it authenticated through) that
// submitted a job is stored with it and comes back on every read, the
// claim the worker takes included. A job no principal submitted (the
// system: a watcher, the daemon) carries none.
func JobPrincipalConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	jobs := drv.Jobs()
	now := fixtureTime()
	mk := func(id, principal, identity string) {
		t.Helper()
		if err := jobs.Create(ctx, &storage.Job{
			ID: id, Type: "ingest:text", Status: storage.JobPending, Payload: id, Pipeline: "text.short",
			MaxRetries: 1, CreatedAt: now, UpdatedAt: now, UserPrincipal: principal, UserIdentity: identity,
		}); err != nil {
			t.Fatalf("Create %s: %v", id, err)
		}
	}
	mk("jp-1", jpPrincipal, jpIdentity)
	got, err := jobs.Get(ctx, "jp-1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.UserPrincipal != jpPrincipal || got.UserIdentity != jpIdentity {
		t.Errorf("Get: principal %q identity %q", got.UserPrincipal, got.UserIdentity)
	}
	claimed, err := jobs.AcquireNext(ctx)
	if err != nil || claimed == nil {
		t.Fatalf("AcquireNext: %v %v", claimed, err)
	}
	if claimed.UserPrincipal != jpPrincipal || claimed.UserIdentity != jpIdentity {
		t.Errorf("AcquireNext: principal %q identity %q", claimed.UserPrincipal, claimed.UserIdentity)
	}
	mk("jp-system", "", "")
	sys, err := jobs.Get(ctx, "jp-system")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if sys.UserPrincipal != "" || sys.UserIdentity != "" {
		t.Errorf("system job: principal %q identity %q", sys.UserPrincipal, sys.UserIdentity)
	}
	listed, _, err := jobs.List(ctx, storage.JobFilter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, j := range listed {
		if j.ID == "jp-1" && j.UserPrincipal != jpPrincipal {
			t.Errorf("List: principal %q", j.UserPrincipal)
		}
	}
}
