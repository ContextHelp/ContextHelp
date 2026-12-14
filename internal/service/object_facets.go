package service

import (
	"context"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// ObjectFacetsResult is the answer to GET /api/v1/objects/facets: counts
// of the matching objects by metadata type (Data; objects without one
// count under "(none)") and, for the owner only, by stance (Stance,
// every stance named). Stance is nil for anyone else, so the zero value
// and a restricted viewer's result marshal without the key.
type ObjectFacetsResult struct {
	Data   map[string]int `json:"data"`
	Stance map[string]int `json:"stance,omitempty"`
}

// ObjectFacets counts the objects filter matches by metadata type
// (FacetCounts) and, when the caller is the owner, by stance
// (StanceFacets).
func (s *Service) ObjectFacets(ctx context.Context, filter storage.ObjectFilter) (ObjectFacetsResult, error) {
	counts, err := s.FacetCounts(ctx, filter)
	if err != nil {
		return ObjectFacetsResult{}, err
	}
	stance, err := s.StanceFacets(ctx, filter)
	if err != nil {
		return ObjectFacetsResult{}, err
	}
	return ObjectFacetsResult{Data: counts, Stance: stance}, nil
}
