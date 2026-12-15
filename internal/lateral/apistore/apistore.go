// Package apistore implements the lateral daemon's view of the canonical
// store over the dpkms API: identity.Graph (is this identity already an
// entity?) and materialize.Store (record a candidate, or link to the known
// entity). The daemon is a client of the instance, as every ctxt command
// is; it never opens the database.
package apistore

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/autopromote"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/identity"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/materialize"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Client is the part of dpkmsclient.Client the adapters use.
type Client interface {
	ListEntities(ctx context.Context, q dpkmsclient.EntityQuery) ([]*storage.Entity, error)
	AddLateralCandidate(ctx context.Context, c dpkmsclient.LateralCandidate) (*dpkmsclient.LateralCandidateResult, error)
	PromoteLateralCandidate(ctx context.Context, id string) (*dpkmsclient.LateralPromotion, error)
}

// Graph is identity.Graph over the API: GET /entities?identity_key=. The
// canonical ID it returns is the entity's slug. Only an entity promoted
// from a candidate carries a key, so FindByURL, which has no lookup by
// source URL on the API, always misses and resolution rests on the key.
type Graph struct{ C Client }

var _ identity.Graph = Graph{}

// FindByIdentityKey implements identity.Graph.
func (g Graph) FindByIdentityKey(ctx context.Context, key string) (string, error) {
	es, err := g.C.ListEntities(ctx, dpkmsclient.EntityQuery{IdentityKey: key, Limit: 1})
	if err != nil {
		return "", fmt.Errorf("apistore: look up identity key: %w", err)
	}
	if len(es) == 0 {
		return "", identity.ErrNotFound
	}
	return es[0].Slug, nil
}

// FindByURL implements identity.Graph; see Graph.
func (Graph) FindByURL(context.Context, string) (string, error) { return "", identity.ErrNotFound }

// Store is materialize.Store over the API. The instance writes a new
// candidate together with its discovered_by edge, so WriteEdge only acts
// for the refers_to_canonical edge of a known identity.
//
// PromoteAfter is the number of distinct discovering parents that promotes
// a probationary candidate right after the add that reached it (see
// autopromote.Apply); zero or less turns auto-promotion off. A refused or
// failed promotion is logged to Log (default slog) and never fails the
// add, so the follow loop keeps going.
type Store struct {
	C            Client
	PromoteAfter int
	Log          *slog.Logger
}

var _ materialize.Store = Store{}

// WriteRecord implements materialize.Store: rec is the lateral_candidate
// record the materializer built.
func (s Store) WriteRecord(ctx context.Context, rec map[string]any) (string, error) {
	meta, _ := rec["metadata"].(map[string]any)
	str := func(m map[string]any, k string) string { v, _ := m[k].(string); return v }
	preview, _ := meta["preview"].(map[string]any)
	var life *dpkmsclient.LateralLifecycle
	if lm, ok := meta["lifecycle"].(map[string]any); ok {
		life = &dpkmsclient.LateralLifecycle{State: str(lm, "state"), DiscoveredAt: str(lm, "discovered_at"), ExpiresAt: str(lm, "expires_at")}
		if cs := str(lm, "cold_since"); cs != "" {
			life.ColdSince = &cs
		}
	}
	scoring, _ := meta["scoring"].(map[string]any)
	res, err := s.C.AddLateralCandidate(ctx, dpkmsclient.LateralCandidate{
		ParentID: str(meta, "discovered_by"), URL: str(rec, "source"), Title: str(rec, "title"),
		CandidateType: str(meta, "candidate_type"), Strategy: str(meta, "strategy"),
		IdentityKey: str(meta, "identity_key"), Preview: preview, Scoring: scoring, Lifecycle: life,
	})
	if err != nil {
		return "", fmt.Errorf("apistore: add candidate: %w", err)
	}
	log := s.Log
	if log == nil {
		log = slog.Default()
	}
	if _, perr := autopromote.Apply(ctx, s.C, res, str(meta, "identity_key"), s.PromoteAfter, log); perr != nil {
		log.Warn("lateral: auto-promote failed", "candidate_id", res.CandidateID, "err", perr)
	}
	return res.CandidateID, nil
}

// WriteEdge implements materialize.Store.
func (s Store) WriteEdge(ctx context.Context, e materialize.Edge) error {
	if e.Type != "refers_to_canonical" {
		return nil // discovered_by went with the candidate
	}
	if _, err := s.C.AddLateralCandidate(ctx, dpkmsclient.LateralCandidate{ParentID: e.From, RefersToEntity: e.To}); err != nil {
		return fmt.Errorf("apistore: link to entity: %w", err)
	}
	return nil
}
