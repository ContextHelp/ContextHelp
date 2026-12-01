package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"

	"github.com/ideacrafterslabs/ctxt/internal/claimlink"
	"github.com/ideacrafterslabs/ctxt/internal/graph"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// WithClaimLinkJobs tells the service that claim-link jobs run on this
// instance: re-deriving an object that holds claims queues one, which
// re-points the object's links by stable key and judges its new pairs.
func WithClaimLinkJobs() Option { return func(s *Service) { s.claimLinkJobs = true } }

// queueClaimLink queues the claim-link job of a re-derived object that
// holds claims. Linking is derived data: a failure is logged only.
func (s *Service) queueClaimLink(ctx context.Context, id string) {
	if !s.claimLinkJobs || s.Queue == nil {
		return
	}
	o, err := s.Store(ctx).Objects().Get(ctx, id)
	if err != nil || len(o.Claims()) == 0 {
		return
	}
	if _, err := s.Queue.EnqueueClaimLink(ctx, id); err != nil {
		slog.Warn("service: claim link not queued", "object", id, "err", err)
	}
}

// DefaultClaimLinkLimit is how many links a listing returns when the
// caller names no limit; MaxClaimLinkLimit bounds one.
const (
	DefaultClaimLinkLimit = 100
	MaxClaimLinkLimit     = 1000
)

// ClaimLinkFilter selects the claim links a listing returns.
type ClaimLinkFilter struct {
	// ObjectID lists the links of every claim of one object; ClaimID the
	// links of one claim (<object>/claim/<n>). One of them is required.
	ObjectID string
	ClaimID  string
	// Type keeps one link type: duplicates, complements, supersedes or
	// contradicts.
	Type  string
	Limit int
}

// ClaimLinkEnd and ClaimLinkView are the claim link a listing returns
// (see claimlink.LinkView).
type (
	ClaimLinkEnd  = claimlink.LinkEnd
	ClaimLinkView = claimlink.LinkView
)

// claimLinkTypes are the link types a listing shows; the inverse names
// (contradicted-by, superseded-by) are the same links read from the other
// claim.
var claimLinkTypes = []string{
	string(graph.LinkDuplicates), string(graph.LinkComplements),
	string(graph.LinkSupersedes), string(graph.LinkContradicts),
}

// ClaimLinks lists the links between claims the caller may see: a link
// only when both its claims' objects are visible. It reads and writes
// nothing else.
func (s *Service) ClaimLinks(ctx context.Context, f ClaimLinkFilter) ([]ClaimLinkView, error) {
	if f.Type != "" && !slices.Contains(claimLinkTypes, f.Type) {
		return nil, fmt.Errorf("%w: link type %q, want one of duplicates, complements, supersedes, contradicts", ErrInvalidClaimQuery, f.Type)
	}
	limit := f.Limit
	if limit <= 0 {
		limit = DefaultClaimLinkLimit
	}
	limit = min(limit, MaxClaimLinkLimit)
	edges, err := s.claimLinkEdges(ctx, f)
	if err != nil {
		return nil, err
	}
	var kept []*storage.Edge
	for _, e := range edges {
		if slices.Contains(claimLinkTypes, e.EdgeType) && (f.Type == "" || e.EdgeType == f.Type) {
			kept = append(kept, e)
		}
	}
	sort.SliceStable(kept, func(i, j int) bool {
		if kept[i].FromID != kept[j].FromID {
			return kept[i].FromID < kept[j].FromID
		}
		return kept[i].ToID < kept[j].ToID
	})
	objects := map[string]*storage.KnowledgeObject{}
	end := func(id string) (ClaimLinkEnd, bool) {
		ref, err := storage.ParseNodeID(id)
		if err != nil {
			return ClaimLinkEnd{}, false
		}
		o, seen := objects[ref.ObjectID]
		if !seen {
			o, _ = s.Store(ctx).Objects().Get(ctx, ref.ObjectID)
			objects[ref.ObjectID] = o
		}
		if o == nil {
			return ClaimLinkEnd{}, false
		}
		for _, c := range o.Claims() {
			if c.ID == id {
				return ClaimLinkEnd{ClaimID: c.ID, ObjectID: o.ID, Lang: c.Lang, AsOf: c.AsOf, Proposition: c.Proposition, Quote: c.Quote}, true
			}
		}
		return ClaimLinkEnd{}, false
	}
	var out []ClaimLinkView
	for _, e := range kept {
		from, okF := end(e.FromID)
		to, okT := end(e.ToID)
		if !okF || !okT {
			continue
		}
		out = append(out, claimLinkView(e, from, to))
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (s *Service) claimLinkEdges(ctx context.Context, f ClaimLinkFilter) ([]*storage.Edge, error) {
	edges := s.Store(ctx).Edges()
	switch {
	case f.ClaimID != "":
		ref, err := storage.ParseNodeID(f.ClaimID)
		if err != nil || ref.NodeType != storage.NodeTypeClaim {
			return nil, fmt.Errorf("%w: %q is not a claim ID (<object>/claim/<n>)", ErrInvalidClaimQuery, f.ClaimID)
		}
		if _, err := s.Store(ctx).Objects().Get(ctx, ref.ObjectID); err != nil {
			return nil, err
		}
		from, err := edges.ListFrom(ctx, storage.NodeTypeClaim, f.ClaimID)
		if err != nil {
			return nil, err
		}
		to, err := edges.ListTo(ctx, storage.NodeTypeClaim, f.ClaimID)
		if err != nil {
			return nil, err
		}
		return append(from, to...), nil
	case f.ObjectID != "":
		if _, err := s.Store(ctx).Objects().Get(ctx, f.ObjectID); err != nil {
			return nil, err
		}
		ces, ok := edges.(storage.ClaimEdgeStore)
		if !ok {
			return nil, errors.New("claim links: this store cannot list claim edges")
		}
		return ces.ClaimEdges(ctx, f.ObjectID)
	}
	return nil, fmt.Errorf("%w: name an object or a claim", ErrInvalidClaimQuery)
}

func claimLinkView(e *storage.Edge, from, to ClaimLinkEnd) ClaimLinkView {
	str := func(k string) string { v, _ := e.Metadata[k].(string); return v }
	flag := func(k string) bool { v, _ := e.Metadata[k].(bool); return v }
	return ClaimLinkView{
		Type: e.EdgeType, From: from, To: to, Confidence: e.Weight,
		Reason: str(claimlink.MetaReason), DetectedBy: str(claimlink.MetaDetectedBy), Model: str(claimlink.MetaModel),
		DetectedAt: str(claimlink.MetaDetectedAt), OrderUnknown: flag(claimlink.MetaOrderUnknown),
		NumberMismatch: flag(claimlink.MetaNumberMismatch),
	}
}
