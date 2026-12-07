package dpkmsclient

import (
	"context"

	"github.com/ideacrafterslabs/ctxt/internal/compose"
)

// ComposeRequest is the body of POST /api/v1/compose. It mirrors the
// request the dpkms handler decodes, field for field on the wire; a test
// holds the two in step.
type ComposeRequest struct {
	// Query is the topic or question. Required.
	Query string `json:"query"`
	// Structure is answer, brief, timeline, comparison, faq, decisions or
	// conflicts; empty lets dpkms choose by rule.
	Structure string `json:"structure,omitempty"`
	// Language is the output language; empty takes the instance's.
	Language string `json:"language,omitempty"`
	// Filter narrows the seed search, as in find.
	Filter FindFilter `json:"filter,omitzero"`
	// Search holds find's retrieval knobs for the seed search.
	Search FindSearch `json:"search,omitzero"`
	// Collections scopes composition strictly to objects in these
	// collections (by name or ID).
	Collections []string `json:"collections,omitempty"`
	// Objects scopes composition strictly to these object IDs.
	Objects []string `json:"objects,omitempty"`
	// BudgetUSD caps the spend at a hosted provider; zero takes the
	// instance's knowledge.compose.budget_usd.
	BudgetUSD float64 `json:"budget_usd,omitempty"`
	// DryRun plans and prices the request without a model call.
	DryRun bool `json:"dry_run,omitempty"`
}

// ComposeModel says which model wrote and whether it runs locally.
type ComposeModel struct {
	Name  string `json:"name"`
	Local bool   `json:"local"`
}

// ComposeResponse is the response of POST /api/v1/compose. On a dry run
// the embedded document is empty.
type ComposeResponse struct {
	compose.Result
	// Plan is what the request does.
	Plan  compose.Plan  `json:"plan"`
	Model *ComposeModel `json:"model,omitempty"`
	// CostUSD is what the calls cost (the estimate on a dry run);
	// CostKnown is false when no price is known.
	CostUSD   float64 `json:"cost_usd"`
	CostKnown bool    `json:"cost_known"`
	DryRun    bool    `json:"dry_run,omitempty"`
	// Refusal is, on a dry run, why a real run would be refused.
	Refusal  string `json:"refusal,omitempty"`
	Withheld int    `json:"withheld,omitempty"`
	// Semantic reports whether the seed search's vector leg ran.
	Semantic *FindSemanticReport `json:"semantic,omitempty"`
}

// Compose runs req with POST /api/v1/compose. A malformed request is a
// USAGE error (400); a missing language model is PREREQUISITE (exit 70).
func (c *Client) Compose(ctx context.Context, req ComposeRequest) (*ComposeResponse, error) {
	var out ComposeResponse
	if err := c.Post(ctx, "/api/v1/compose", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
