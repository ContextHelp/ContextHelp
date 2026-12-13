package service

import (
	"context"
	"errors"
	"fmt"

	uri "hop.top/cite/scheme"

	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// StanceNone is the StanceSpread key of the objects without a stance.
const StanceNone = "none"

// StanceSpread is how the objects mentioning an entity divide by stance:
// ByStance names every stance and StanceNone, and Total sums them.
type StanceSpread struct {
	Total    int            `json:"total"`
	ByStance map[string]int `json:"by_stance"`
}

// EntityStanceSpread returns the stance spread of the active objects
// that mention the entity slug names (as GetEntity resolves it), narrowed
// to profileID when set. The objects are those the search
// mention==<entity> matches, so each stance's count equals the total of
// that search with stance=in=(<stance>) added. The stance is
// owner-private: only the owner holds one, so the spread is over the
// caller's own objects, and a restricted principal is refused with
// ErrOwnerOnlyField before the entity is looked up. An entity the store
// does not hold wraps storage.ErrNotFound.
func (s *Service) EntityStanceSpread(ctx context.Context, slug, profileID string) (StanceSpread, error) {
	if v, ok := sharing.FromContext(ctx); ok && !v.IsUnrestricted() {
		return StanceSpread{}, errOwnerOnlySpread()
	}
	e, err := s.GetEntity(ctx, slug)
	if err != nil {
		return StanceSpread{}, fmt.Errorf("stance spread: entity %s: %w", slug, err)
	}
	if e == nil {
		return StanceSpread{}, fmt.Errorf("stance spread: entity %s: %w", slug, storage.ErrNotFound)
	}
	// The mention edges name the entity by its row's slug (MentionSlug's
	// inverse), whichever form slug resolved it from.
	target := storage.MentionTarget(uri.URI{Scheme: "ctxt", Namespace: "entity", ID: e.Slug})
	node := search.ComparisonNode{Field: "mention", Operator: search.OpEq, Value: target}
	counts, err := s.Search.StanceCountsAs(ctx, s.viewer(ctx), s.Store(ctx).Objects(), node, storage.ObjectFilter{ProfileID: profileID})
	if errors.Is(err, storage.ErrRestrictedViewer) {
		return StanceSpread{}, errOwnerOnlySpread()
	}
	if err != nil {
		return StanceSpread{}, fmt.Errorf("stance spread: %w", err)
	}
	out := StanceSpread{ByStance: make(map[string]int, len(storage.Stances)+1)}
	for _, st := range storage.Stances {
		out.ByStance[string(st)] = counts[st]
	}
	out.ByStance[StanceNone] = counts[""]
	for _, n := range out.ByStance {
		out.Total += n
	}
	return out, nil
}

// errOwnerOnlySpread is a restricted principal's stance spread refused.
func errOwnerOnlySpread() error {
	return fmt.Errorf("%w: stance is owner-private; only the owner reads its spread", ErrOwnerOnlyField)
}
