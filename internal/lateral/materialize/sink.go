package materialize

import (
	"context"
	"fmt"

	"github.com/ideacrafterslabs/ctxt/internal/lateral"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/identity"
)

// Sink is the lateral.CandidateSink of the promotion path: it resolves a
// candidate's identity against existing knowledge, then materializes the
// outcome. A candidate whose identity key (e.g. an author's profile) is
// already known becomes an edge to the existing record; an unknown one a
// probationary candidate.
type Sink struct {
	resolver *identity.Resolver
	mat      *Materializer
	filter   func(lateral.Candidate) bool
}

var _ lateral.CandidateSink = (*Sink)(nil)

// NewSink wires a resolver and a materializer into a sink.
func NewSink(r *identity.Resolver, m *Materializer) *Sink { return &Sink{resolver: r, mat: m} }

// WithFilter makes the sink drop every candidate keep rejects: without a
// scoring and cap stage, a daemon limits what it records to the
// candidates it trusts, such as author profiles.
func (s *Sink) WithFilter(keep func(lateral.Candidate) bool) *Sink {
	s.filter = keep
	return s
}

// Accept implements lateral.CandidateSink.
func (s *Sink) Accept(ctx context.Context, parent lateral.CapturedEvent, c lateral.Candidate) error {
	if s.filter != nil && !s.filter(c) {
		return nil
	}
	res, err := s.resolver.Resolve(ctx, identity.Candidate{URL: c.URL, IdentityKey: c.IdentityKey, Preview: c.Preview})
	if err != nil {
		return fmt.Errorf("materialize: resolve %s: %w", c.URL, err)
	}
	title, _ := c.Preview["title"].(string)
	if title == "" {
		title, _ = c.Preview["name"].(string)
	}
	if _, err := s.mat.Materialize(ctx, Input{
		ParentID:      parent.ObjectID,
		URL:           c.URL,
		Title:         title,
		CandidateType: c.CandidateType,
		Strategy:      c.Strategy,
		IdentityKey:   c.IdentityKey,
		Resolution:    res,
		Preview:       c.Preview,
	}); err != nil {
		return fmt.Errorf("materialize: write %s: %w", c.URL, err)
	}
	return nil
}
