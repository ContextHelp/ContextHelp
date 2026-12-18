package service

import "context"

// captureItemAdmitted is captureItem behind its own ticket, for tests
// that drive captureItem directly.
func (s *Service) captureItemAdmitted(ctx context.Context, req AnalyzeRequest, item ItemCapture) (ItemResult, error) {
	t, err := s.admitLookup(ctx, pathCapture)
	if err != nil {
		return ItemResult{}, err
	}
	return s.captureItem(ctx, t, req, item)
}
