package dpkmsclient

import (
	"context"

	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
)

// ConsolidateRequest is the body of POST /api/v1/consolidate. It mirrors
// the request the dpkms handler decodes, field for field on the wire; a
// test holds the two in step.
type ConsolidateRequest struct {
	// Query is the topic or question. Required.
	Query string `json:"query"`
	// Language is the output language; empty takes the instance's.
	Language string `json:"language,omitempty"`
	// Filter narrows the seed search, as in find.
	Filter FindFilter `json:"filter,omitzero"`
	// Search holds find's retrieval knobs for the seed search.
	Search FindSearch `json:"search,omitzero"`
	// Collections scopes consolidation strictly to objects in these
	// collections (by name or ID).
	Collections []string `json:"collections,omitempty"`
	// Objects scopes consolidation strictly to these object IDs.
	Objects []string `json:"objects,omitempty"`
	// Limit is the statements of a page; 0 takes dpkms's bound.
	Limit int `json:"limit,omitempty"`
	// Cursor continues an earlier page.
	Cursor string `json:"cursor,omitempty"`
	// Translate asks for the statements in the output language.
	Translate bool `json:"translate,omitempty"`
}

// ConsolidateResponse is the response of POST /api/v1/consolidate.
type ConsolidateResponse struct {
	consolidate.KnowledgeSet
	// Semantic reports whether the seed search's vector leg ran.
	Semantic *FindSemanticReport `json:"semantic,omitempty"`
}

// Consolidate runs req with POST /api/v1/consolidate. A malformed request
// is a USAGE error (400); the *RemoteError it wraps carries the dpkms
// code (INVALID_REQUEST).
func (c *Client) Consolidate(ctx context.Context, req ConsolidateRequest) (*ConsolidateResponse, error) {
	var out ConsolidateResponse
	if err := c.Post(ctx, "/api/v1/consolidate", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
