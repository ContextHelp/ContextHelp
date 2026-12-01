package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/mentions"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// ErrInvalidClaimQuery is a claim query that cannot be answered: an
// unknown kind, a malformed claim ID. Nothing is read.
var ErrInvalidClaimQuery = errors.New("invalid claim query")

// DefaultClaimLimit is how many claims a listing returns when the caller
// names no limit; MaxClaimLimit bounds one.
const (
	DefaultClaimLimit = 50
	MaxClaimLimit     = 500
)

// ClaimFilter selects the claims a listing returns. Every field narrows;
// an empty filter lists the claims of the most recent objects.
type ClaimFilter struct {
	// ObjectID lists the claims of one object.
	ObjectID string
	// Entity lists the claims about an entity: a slug, an @mention or a
	// ctxt://entity/ URI.
	Entity string
	// Lang is the language of the passage (a doclang code).
	Lang string
	// Kind is one of storage.ClaimKinds.
	Kind string
	// Limit bounds the claims returned.
	Limit int
}

// Claims lists the claims the caller may see. A claim is read from the
// graph of its object through the viewer's stores, so it is visible only
// with its object and only as the object is rendered for the viewer; the
// claim_index table only selects which objects to read. A viewer without
// the entities capability sees no entity on a claim, and an entity
// filter selects nothing for it.
func (s *Service) Claims(ctx context.Context, f ClaimFilter) ([]storage.ClaimView, error) {
	if f.Kind != "" && !slices.Contains(storage.ClaimKinds, f.Kind) {
		return nil, fmt.Errorf("%w: kind %q, want one of %s", ErrInvalidClaimQuery, f.Kind, strings.Join(storage.ClaimKinds, ", "))
	}
	limit := f.Limit
	if limit <= 0 {
		limit = DefaultClaimLimit
	}
	limit = min(limit, MaxClaimLimit)
	entity := claimEntitySlug(f.Entity)
	withEntities := s.mayReadEntities(ctx)
	if entity != "" && !withEntities {
		return nil, nil
	}

	objs, err := s.claimObjects(ctx, f, entity, limit)
	if err != nil {
		return nil, err
	}
	var out []storage.ClaimView
	for _, o := range objs {
		for _, c := range o.Claims() {
			if !claimMatches(c, f, entity) {
				continue
			}
			out = append(out, claimView(o, c, withEntities))
			if len(out) >= limit {
				return out, nil
			}
		}
	}
	return out, nil
}

// claimObjects are the objects whose claims a listing reads.
func (s *Service) claimObjects(ctx context.Context, f ClaimFilter, entity string, limit int) ([]*storage.KnowledgeObject, error) {
	objects := s.Store(ctx).Objects()
	if f.ObjectID != "" {
		o, err := objects.Get(ctx, f.ObjectID)
		if err != nil {
			return nil, err
		}
		return []*storage.KnowledgeObject{o}, nil
	}
	where, args := []string{"1 = 1"}, []any{}
	if entity != "" {
		where, args = append(where, "entity_slug = ?"), append(args, entity)
	}
	if f.Lang != "" {
		where, args = append(where, "lang = ?"), append(args, f.Lang)
	}
	objs, _, err := objects.ListBySQL(ctx,
		"id IN (SELECT object_id FROM claim_index WHERE "+strings.Join(where, " AND ")+")",
		args, storage.ObjectFilter{Limit: limit})
	return objs, err
}

// Claim returns the claim with node ID id (<object>/claim/<n>), or an
// error wrapping storage.ErrNotFound when the object or the claim is not
// there for the caller.
func (s *Service) Claim(ctx context.Context, id string) (*storage.ClaimView, error) {
	ref, err := storage.ParseNodeID(id)
	if err != nil || ref.NodeType != storage.NodeTypeClaim {
		return nil, fmt.Errorf("%w: %q is not a claim ID (<object>/claim/<n>)", ErrInvalidClaimQuery, id)
	}
	o, err := s.Store(ctx).Objects().Get(ctx, ref.ObjectID)
	if err != nil {
		return nil, err
	}
	for _, c := range o.Claims() {
		if c.ID == id {
			v := claimView(o, c, s.mayReadEntities(ctx))
			return &v, nil
		}
	}
	return nil, fmt.Errorf("claim %s: %w", id, storage.ErrNotFound)
}

// ClaimID is the node ID of claim n of an object.
func ClaimID(objectID string, n int) string {
	return storage.NewNodeID(objectID, storage.NodeTypeClaim, n)
}

// ParseClaimOrdinal reads a claim ordinal from a path segment.
func ParseClaimOrdinal(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	return n, err == nil && n >= 0
}

// mayReadEntities reports whether the caller may see entities: the owner
// and any viewer holding the entities capability.
func (s *Service) mayReadEntities(ctx context.Context) bool {
	v, ok := sharing.FromContext(ctx)
	if !ok {
		return true // no viewer attached: the system or the owner's terminal
	}
	return v.IsUnrestricted() || v.Allows(storage.CapabilityEntities)
}

func claimView(o *storage.KnowledgeObject, c storage.Claim, withEntities bool) storage.ClaimView {
	v := storage.ClaimView{Claim: c}
	if !withEntities {
		v.Entities = nil
	}
	if o.RawContent != "" {
		ok := c.Verify(o.RawContent)
		v.SourceVerified = &ok
	}
	return v
}

func claimMatches(c storage.Claim, f ClaimFilter, entity string) bool {
	switch {
	case f.Kind != "" && c.Kind != f.Kind:
		return false
	case f.Lang != "" && c.Lang != f.Lang:
		return false
	case entity != "" && !slices.Contains(c.Entities, entity):
		return false
	}
	return true
}

// claimEntitySlug reads an entity named as a slug, an @mention or a
// ctxt://entity/ URI.
func claimEntitySlug(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if u, ok := mentions.Parse(s); ok {
		if slug := storage.MentionSlug(u); slug != "" {
			return slug
		}
	}
	return s
}
