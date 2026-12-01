package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// submittingPrincipal is the principal (and identity) a job enqueued
// under ctx records (storage.Job.UserPrincipal): none for the owner and
// the system (an unrestricted viewer, or no viewer at all: an in-process
// caller), the viewer's principal for a restricted caller, and
// storage.JobPrincipalUnresolved for a restricted caller with none, so
// its job sees nothing rather than run as the system.
func submittingPrincipal(ctx context.Context) (principal, identity string) {
	v, ok := sharing.FromContext(ctx)
	if !ok || v.IsUnrestricted() {
		return "", ""
	}
	if v.PrincipalID() == "" {
		return storage.JobPrincipalUnresolved, ""
	}
	return v.PrincipalID(), v.IdentityID()
}

// JobScope is the worker's job scope (jobs.WorkerPool.SetJobScope): a job
// no principal submitted runs as the system (system binds its viewer);
// any other runs under the viewer its principal resolves to now, through
// the identity it submitted with, so its keyed lookup and update reach
// only what that principal sees. A principal the registry no longer
// knows sees nothing.
func (s *Service) JobScope(system func(context.Context) context.Context) jobs.JobScopeFunc {
	return func(ctx context.Context, job *storage.Job) (context.Context, storage.StorageDriver, error) {
		if job.UserPrincipal == "" {
			ctx = system(ctx)
			return ctx, s.Store(ctx), nil
		}
		v, err := s.viewerOf(ctx, job.UserPrincipal, job.UserIdentity)
		if err != nil {
			return ctx, nil, err
		}
		ctx = sharing.WithViewer(ctx, v)
		return ctx, s.Store(ctx), nil
	}
}

// viewerOf resolves the viewer of principal id through identity: the
// zero viewer, which sees nothing, for a principal the registry does not
// hold.
func (s *Service) viewerOf(ctx context.Context, id, identity string) (sharing.Viewer, error) {
	p, err := s.store.Auth().Principals().Get(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		return sharing.Viewer{}, nil
	}
	if err != nil {
		return sharing.Viewer{}, fmt.Errorf("principal %s: %w", id, err)
	}
	v, err := s.viewers.Resolve(ctx, p.ID, p.Kind, identity)
	if err != nil {
		return sharing.Viewer{}, fmt.Errorf("viewer of %s: %w", id, err)
	}
	return v, nil
}
