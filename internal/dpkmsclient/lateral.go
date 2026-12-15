package dpkmsclient

import (
	"context"
	"net/url"
	"strconv"
)

// LateralCandidate is the body of POST /api/v1/lateral/candidates: a new
// candidate (URL and CandidateType) or, for an identity already known,
// RefersToEntity.
type LateralCandidate struct {
	ParentID      string         `json:"parent_id"`
	URL           string         `json:"url,omitempty"`
	Title         string         `json:"title,omitempty"`
	CandidateType string         `json:"candidate_type,omitempty"`
	Strategy      string         `json:"strategy,omitempty"`
	IdentityKey   string         `json:"identity_key,omitempty"`
	Preview       map[string]any `json:"preview,omitempty"`
	Scoring       map[string]any `json:"scoring,omitempty"`
	// Lifecycle is the candidate's lifecycle as the caller decides it
	// (the instance stores it as given); required for a new candidate.
	Lifecycle      *LateralLifecycle `json:"lifecycle,omitempty"`
	RefersToEntity string            `json:"refers_to_entity,omitempty"`
}

// LateralLifecycle is a candidate's lifecycle.
type LateralLifecycle struct {
	State        string  `json:"state"`
	DiscoveredAt string  `json:"discovered_at"`
	ExpiresAt    string  `json:"expires_at"`
	ColdSince    *string `json:"cold_since"`
}

// LateralCandidateResult is what the instance wrote.
type LateralCandidateResult struct {
	CandidateID string `json:"candidate_id,omitempty"`
	Edge        string `json:"edge"`
	Existing    bool   `json:"existing,omitempty"`
	// State and Discoveries are the facts a caller's promotion policy
	// reads: the candidate's lifecycle state and how many distinct posts
	// discovered it.
	State       string `json:"state,omitempty"`
	Discoveries int    `json:"discoveries,omitempty"`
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

// LateralStateProbationary is the state of a candidate that is neither
// promoted nor expired.
const LateralStateProbationary = "probationary"

// LateralCandidateInfo is one candidate with the facts a promotion policy
// reads.
type LateralCandidateInfo struct {
	CandidateID string `json:"candidate_id"`
	IdentityKey string `json:"identity_key,omitempty"`
	State       string `json:"state"`
	Discoveries int    `json:"discoveries"`
}

// LateralCandidateQuery selects candidates: those in State (empty: any)
// with at least MinDiscoveries distinct discoveries, at most Limit,
// resuming after the cursor a previous call returned.
type LateralCandidateQuery struct {
	State          string
	MinDiscoveries int
	Limit          int
	After          string
}

// ListLateralCandidates lists candidates, oldest first (owner only), and
// the cursor to continue with: empty once the end of the candidates was
// reached.
func (c *Client) ListLateralCandidates(ctx context.Context, q LateralCandidateQuery) ([]LateralCandidateInfo, string, error) {
	v := url.Values{}
	if q.State != "" {
		v.Set("state", q.State)
	}
	if q.MinDiscoveries > 0 {
		v.Set("min_discoveries", strconv.Itoa(q.MinDiscoveries))
	}
	if q.Limit > 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	if q.After != "" {
		v.Set("after", q.After)
	}
	var out struct {
		Data []LateralCandidateInfo `json:"data"`
		Next string                 `json:"next"`
	}
	if err := c.Get(ctx, "/api/v1/lateral/candidates", v, &out); err != nil {
		return nil, "", err
	}
	return out.Data, out.Next, nil
}
