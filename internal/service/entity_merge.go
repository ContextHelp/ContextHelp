package service

import (
	"context"
	"fmt"

	"github.com/ideacrafterslabs/ctxt/internal/entitymerge"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// EntityLabels returns the labels the entity slug shows (its own and
// those of the entities merged into it). slug reads as GetEntity reads
// it. A scoped viewer sees the labels whose source object it sees.
func (s *Service) EntityLabels(ctx context.Context, slug string) ([]storage.EntityLabel, error) {
	e, err := s.GetEntity(ctx, slug)
	if err != nil {
		return nil, err
	}
	return s.Store(ctx).Entities().Labels(ctx, e.Slug)
}

// EntityMergeCandidates lists the merges the exact and folded label keys
// call for in namespace (every namespace when empty). Nothing is written.
func (s *Service) EntityMergeCandidates(ctx context.Context, namespace string) ([]entitymerge.Candidate, error) {
	return entitymerge.Candidates(ctx, s.Store(ctx).Entities(), namespace)
}

// MergeEntities merges loser into winner by an operator's choice (method
// manual). The store's refusals (a namespace gate, an entity already
// merged, an unknown entity) apply to a dry run as to a real one: the
// dry run reads both entities and checks the same rules before it
// answers.
func (s *Service) MergeEntities(ctx context.Context, loser, winner string, dryRun bool) (entitymerge.Result, error) {
	res := entitymerge.Result{Loser: loser, Winner: winner, Method: storage.MergeManual, DryRun: dryRun}
	l, err := s.GetEntity(ctx, loser)
	if err != nil {
		return res, fmt.Errorf("merge %s: %w", loser, err)
	}
	w, err := s.GetEntity(ctx, winner)
	if err != nil {
		return res, fmt.Errorf("merge into %s: %w", winner, err)
	}
	res.Loser, res.Winner = l.Slug, w.Slug
	if err := storage.CheckMerge(l, w); err != nil {
		return res, err
	}
	if dryRun {
		return res, nil
	}
	if err := s.Store(ctx).Entities().Merge(ctx, l.Slug, w.Slug, storage.MergeManual); err != nil {
		return res, err
	}
	res.Merged = true
	return res, nil
}

// UnmergeEntity clears the redirect of slug. The pair is remembered as
// split, so the deterministic merge does not join it again. With dryRun
// it only reports the winner the entity would leave.
func (s *Service) UnmergeEntity(ctx context.Context, slug string, dryRun bool) (entitymerge.Result, error) {
	res := entitymerge.Result{Loser: slug, DryRun: dryRun}
	e, err := s.GetEntity(ctx, slug)
	if err != nil {
		return res, fmt.Errorf("unmerge %s: %w", slug, err)
	}
	res.Loser, res.Winner = e.Slug, e.MergedInto
	if e.MergedInto == "" {
		return res, fmt.Errorf("unmerge %s: %w", e.Slug, storage.ErrNotMerged)
	}
	if dryRun {
		return res, nil
	}
	if err := s.Store(ctx).Entities().Unmerge(ctx, e.Slug); err != nil {
		return res, err
	}
	res.Unmerged = true
	return res, nil
}

// AutoMergeEntities runs the deterministic merge over namespace (every
// namespace when empty): with dryRun it lists what would merge, else it
// merges and reports each pair.
func (s *Service) AutoMergeEntities(ctx context.Context, namespace string, dryRun bool) ([]entitymerge.Outcome, error) {
	cands, err := s.EntityMergeCandidates(ctx, namespace)
	if err != nil {
		return nil, err
	}
	if dryRun {
		out := make([]entitymerge.Outcome, len(cands))
		for i, c := range cands {
			out[i] = entitymerge.Outcome{Candidate: c}
		}
		return out, nil
	}
	return entitymerge.Apply(ctx, s.Store(ctx).Entities(), cands), nil
}
