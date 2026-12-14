package service

import (
	"context"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// SearchRSQLRequest is one RSQL search (GET /api/v1/search, ctxt list
// --q).
type SearchRSQLRequest struct {
	// Query is the RSQL query. Required.
	Query string `json:"query"`
	// Limit caps the page; Offset skips matches.
	Limit  int `json:"limit,omitempty"`
	Offset int `json:"offset,omitempty"`
	// Profile is the caller's focus profile, a lens: it never narrows
	// the search and is kept with the history entry.
	Profile string `json:"profile,omitempty"`
	// RecordHistory records the executed search in the caller's search
	// history. The serving layer sets it from the request (history
	// param); it is never read from a body.
	RecordHistory bool `json:"-"`
}

// SearchRSQLResult is the answer to an RSQL search: one page of the
// matches and the total match count.
type SearchRSQLResult struct {
	Data  []*storage.KnowledgeObject `json:"data"`
	Total int                        `json:"total"`
}

// SearchRSQL runs req.Query as the caller's viewer (SearchObjects) and,
// when req.RecordHistory is set, records it in the caller's search
// history. A query that fails records nothing.
func (s *Service) SearchRSQL(ctx context.Context, req SearchRSQLRequest) (SearchRSQLResult, error) {
	objs, total, err := s.SearchObjects(ctx, req.Query, req.Limit, req.Offset)
	if err != nil {
		return SearchRSQLResult{}, err
	}
	if objs == nil {
		objs = []*storage.KnowledgeObject{}
	}
	if req.RecordHistory {
		s.RecordSearchHistory(ctx, req.Query, req.Profile, "rsql", len(objs))
	}
	return SearchRSQLResult{Data: objs, Total: total}, nil
}
