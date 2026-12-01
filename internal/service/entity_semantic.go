package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/entitymerge"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// ErrInvalidMergeStatus marks a review-queue status that is not pending,
// merged or distinct.
var ErrInvalidMergeStatus = errors.New("invalid merge candidate status")

// EntityModels supplies the models of the semantic entity merge. Either
// may come back nil, with a note that says why: a pair that needs a
// missing model stays pending in the review queue. A model that does
// not run on this machine or its private network is never supplied
// here (ADR-087: hosted models wait for consent).
type EntityModels interface {
	EntityModels(ctx context.Context) (entitymerge.Embedder, entitymerge.Adjudicator, []string)
}

// WithEntityModels gives the service the models of the semantic entity
// merge. Without them the pass finds name matches only and leaves every
// pair pending.
func WithEntityModels(m EntityModels) Option {
	return func(s *Service) { s.entityModels = m }
}

// entityMergeConfig is the thresholds knowledge.entities.merge sets.
func (s *Service) entityMergeConfig() entitymerge.Config {
	m := s.Cfg.Knowledge.Entities.Merge
	return entitymerge.Config{
		AutoThreshold: m.AutoThreshold, ReviewThreshold: m.ReviewThreshold,
		JaroWinkler: m.JaroWinkler, Batch: m.Batch,
	}
}

// SemanticMergeEntities runs the semantic merge pass over namespace
// (every namespace when empty): candidates by name and vector, their
// corroboration, a model's verdict, then the merges that pass every
// gate and the review queue for the rest. With dryRun nothing is
// stored, merged or embedded and no model is called; the plan says what
// a run would do.
func (s *Service) SemanticMergeEntities(ctx context.Context, namespace string, dryRun bool) (entitymerge.Report, error) {
	st := s.Store(ctx)
	deps := entitymerge.Deps{
		Store:    st.Entities(),
		Evidence: entitymerge.StoreEvidence{Entities: st.Entities(), Edges: st.Edges(), Objects: st.Objects()},
	}
	var notes []string
	if s.entityModels != nil {
		deps.Embedder, deps.Adjudicator, notes = s.entityModels.EntityModels(ctx)
	} else {
		notes = []string{"no models are configured for the entity merge"}
	}
	rep, err := entitymerge.Run(ctx, deps, s.entityMergeConfig(), entitymerge.Options{Namespace: namespace, DryRun: dryRun})
	rep.Notes = append(slices.Clone(notes), rep.Notes...)
	return rep, err
}

// EntityMergeQueue lists the semantic merge's candidates in status
// (pending, merged, distinct; every state when empty) in namespace.
func (s *Service) EntityMergeQueue(ctx context.Context, namespace, status string) ([]storage.MergeCandidate, error) {
	st := storage.CandidateStatus(strings.ToLower(status))
	if status != "" && !st.Valid() {
		return nil, fmt.Errorf("%w: status %q: want pending, merged or distinct", ErrInvalidMergeStatus, status)
	}
	return entitymerge.Queue(ctx, s.Store(ctx).Entities(), namespace, st)
}

// DistinctEntities records that a and b are different entities: the
// pair is closed in the review queue and neither merge stage proposes
// it again. a and b read as GetEntity reads a slug. With dryRun it only
// checks that both entities exist.
func (s *Service) DistinctEntities(ctx context.Context, a, b string, dryRun bool) error {
	ea, err := s.GetEntity(ctx, a)
	if err != nil {
		return fmt.Errorf("distinct %s: %w", a, err)
	}
	eb, err := s.GetEntity(ctx, b)
	if err != nil {
		return fmt.Errorf("distinct %s: %w", b, err)
	}
	if dryRun {
		return nil
	}
	return s.Store(ctx).Entities().Distinct(ctx, ea.Slug, eb.Slug)
}
