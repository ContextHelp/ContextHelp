package storage

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// EntityNames is every name one entity row carries: its title, its
// aliases and the labels it owns.
type EntityNames struct {
	Title   string
	Aliases []string
	Labels  []string
}

// All lists every name, the title first.
func (n EntityNames) All() []string {
	return slices.Concat([]string{n.Title}, n.Aliases, n.Labels)
}

// MergeTx is what a store gives MergeEntities and UnmergeEntity inside
// one transaction. Every read is unscoped: a merge is an owner's act.
type MergeTx interface {
	// Entity returns the row of slug, ErrNotFound when there is none.
	Entity(ctx context.Context, slug string) (*Entity, error)
	// Repoint redirects every entity merged into from to merge into
	// to instead, remembering from as the entity it was merged through.
	Repoint(ctx context.Context, from, to string) error
	// SetMerged redirects slug into into by method.
	SetMerged(ctx context.Context, slug, into string, method MergeMethod) error
	// ClearMerged removes the redirect of slug.
	ClearMerged(ctx context.Context, slug string) error
	// ViaChildren lists the entities merged into into through slug.
	ViaChildren(ctx context.Context, slug, into string) ([]string, error)
	// Restore merges back into via every entity merged into into
	// through via.
	Restore(ctx context.Context, via, into string) error
	// Members lists slug and every entity merged into it.
	Members(ctx context.Context, slug string) ([]string, error)
	// Names returns the names of one row.
	Names(ctx context.Context, slug string) (EntityNames, error)
	// SetAliases replaces the aliases of slug.
	SetAliases(ctx context.Context, slug string, aliases []string) error
	// SetMetadata replaces the metadata of slug.
	SetMetadata(ctx context.Context, slug string, md map[string]any) error
	// SetCandidateStatus closes the review-queue row of the pair {a, b}
	// in status; no row is no error.
	SetCandidateStatus(ctx context.Context, a, b string, status CandidateStatus) error
}

// MetaDistinctFrom is the key of Entity.Metadata that lists the slugs an
// operator split this entity from: an unmerge records it on both
// entities, and the deterministic merge never proposes the pair again.
const MetaDistinctFrom = "distinct_from"

// DistinctFrom returns the slugs e was split from.
func DistinctFrom(e *Entity) []string {
	var out []string
	switch v := e.Metadata[MetaDistinctFrom].(type) {
	case []string:
		out = slices.Clone(v)
	case []any:
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

// markDistinct records on slug that it was split from other.
func markDistinct(ctx context.Context, tx MergeTx, slug, other string) error {
	e, err := tx.Entity(ctx, slug)
	if err != nil {
		return err
	}
	have := DistinctFrom(e)
	if slices.Contains(have, other) {
		return nil
	}
	md := make(map[string]any, len(e.Metadata)+1)
	for k, v := range e.Metadata {
		md[k] = v
	}
	md[MetaDistinctFrom] = append(have, other)
	return tx.SetMetadata(ctx, slug, md)
}

// MergeEntities makes loser a redirect to winner (ADR-087 section 2).
// The loser's row, slug and edges stay; what had been merged into the
// loser is redirected to the winner, one hop; the winner's aliases take
// the loser's names. Refusals are CheckMerge's.
func MergeEntities(ctx context.Context, tx MergeTx, loser, winner string, method MergeMethod) error {
	if !method.Valid() {
		return fmt.Errorf("%w: unknown method %q", ErrMergeRefused, method)
	}
	l, err := tx.Entity(ctx, loser)
	if err != nil {
		return fmt.Errorf("merge %s: %w", loser, err)
	}
	w, err := tx.Entity(ctx, winner)
	if err != nil {
		return fmt.Errorf("merge into %s: %w", winner, err)
	}
	if err := CheckMerge(l, w); err != nil {
		return err
	}
	ln, err := tx.Names(ctx, loser)
	if err != nil {
		return err
	}
	if err := tx.Repoint(ctx, loser, winner); err != nil {
		return err
	}
	if err := tx.SetMerged(ctx, loser, winner, method); err != nil {
		return err
	}
	aliases := AliasesAfterMerge(w, ln.All()...)
	if !slices.Equal(aliases, w.Aliases) {
		if err := tx.SetAliases(ctx, winner, aliases); err != nil {
			return err
		}
	}
	return tx.SetCandidateStatus(ctx, loser, winner, CandidateMerged)
}

// UnmergeEntity clears the redirect of slug: the entities that had been
// merged into it merge into it again, and the winner's aliases drop the
// names only slug and those entities carried.
func UnmergeEntity(ctx context.Context, tx MergeTx, slug string) error {
	e, err := tx.Entity(ctx, slug)
	if err != nil {
		return fmt.Errorf("unmerge %s: %w", slug, err)
	}
	if e.MergedInto == "" {
		return fmt.Errorf("unmerge %s: %w", slug, ErrNotMerged)
	}
	winner := e.MergedInto
	kids, err := tx.ViaChildren(ctx, slug, winner)
	if err != nil {
		return err
	}
	var lost []string
	for _, s := range append([]string{slug}, kids...) {
		n, err := tx.Names(ctx, s)
		if err != nil {
			return err
		}
		lost = append(lost, n.All()...)
	}
	if err := tx.ClearMerged(ctx, slug); err != nil {
		return err
	}
	if err := tx.Restore(ctx, slug, winner); err != nil {
		return err
	}
	// An operator split them: the deterministic merge must not join them
	// again at the next mention.
	for _, pair := range [][2]string{{slug, winner}, {winner, slug}} {
		if err := markDistinct(ctx, tx, pair[0], pair[1]); err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
	}
	if err := tx.SetCandidateStatus(ctx, slug, winner, CandidateDistinct); err != nil {
		return err
	}
	w, err := tx.Entity(ctx, winner)
	if errors.Is(err, ErrNotFound) {
		return nil // the winner row is gone: nothing to prune
	}
	if err != nil {
		return err
	}
	members, err := tx.Members(ctx, winner)
	if err != nil {
		return err
	}
	var support []string
	for _, m := range members {
		n, err := tx.Names(ctx, m)
		if err != nil {
			return err
		}
		if m == winner {
			// The winner's own aliases are what is being judged.
			support = append(support, n.Title)
			support = append(support, n.Labels...)
			continue
		}
		support = append(support, n.All()...)
	}
	aliases := AliasesAfterUnmerge(w, lost, support)
	if slices.Equal(aliases, w.Aliases) {
		return nil
	}
	return tx.SetAliases(ctx, winner, aliases)
}
