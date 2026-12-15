package dpkmsclient

import (
	"context"
	"net/url"
)

// LateralCandidate is the body of POST /api/v1/lateral/candidates: a new
// candidate (URL and CandidateType) or, for an identity already known,
// RefersToEntity.
type LateralCandidate struct {
	ParentID       string         `json:"parent_id"`
	URL            string         `json:"url,omitempty"`
	Title          string         `json:"title,omitempty"`
	CandidateType  string         `json:"candidate_type,omitempty"`
	Strategy       string         `json:"strategy,omitempty"`
	IdentityKey    string         `json:"identity_key,omitempty"`
	Preview        map[string]any `json:"preview,omitempty"`
	Scoring        map[string]any `json:"scoring,omitempty"`
	RefersToEntity string         `json:"refers_to_entity,omitempty"`
}

// LateralCandidateResult is what the instance wrote.
type LateralCandidateResult struct {
	CandidateID string `json:"candidate_id,omitempty"`
	Edge        string `json:"edge"`
	Existing    bool   `json:"existing,omitempty"`
}

// AddLateralCandidate records a lateral discovery outcome (owner only).
func (c *Client) AddLateralCandidate(ctx context.Context, cand LateralCandidate) (*LateralCandidateResult, error) {
	var out LateralCandidateResult
	if err := c.Post(ctx, "/api/v1/lateral/candidates", cand, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// LateralPromotion is what the instance answers a promotion with.
type LateralPromotion struct {
	EntitySlug string `json:"entity_slug"`
	Existing   bool   `json:"existing,omitempty"`
}

// PromoteLateralCandidate promotes a probationary candidate to an entity
// carrying its identity key (owner only; an unknown candidate is a
// NOT_FOUND error).
func (c *Client) PromoteLateralCandidate(ctx context.Context, id string) (*LateralPromotion, error) {
	var out LateralPromotion
	if err := c.Post(ctx, "/api/v1/lateral/candidates/"+url.PathEscape(id)+"/promote", struct{}{}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
