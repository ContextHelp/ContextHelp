package claimlink

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/google/uuid"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// StoreSource is the Source over a storage driver's stores. It is for a
// system job: it reads every object, whoever may see it, and a viewer's
// visibility is applied when the links are read back. A StoreSource
// caches what it reads, so it lives for one run.
type StoreSource struct {
	Objects  storage.ObjectStore
	Entities storage.EntityStore
	Edges    storage.EdgeStore

	objects   map[string]*storage.KnowledgeObject
	canonical map[string]string
	pools     map[string][]storage.ClaimRef
}

// NewStoreSource returns a Source over drv's stores; pass the system
// view of the driver.
func NewStoreSource(drv storage.StorageDriver) *StoreSource {
	return &StoreSource{Objects: drv.Objects(), Entities: drv.Entities(), Edges: drv.Edges()}
}

var _ Source = (*StoreSource)(nil)

// canonicalSlug follows a merged entity to the entity it was merged into.
func (s *StoreSource) canonicalSlug(ctx context.Context, slug string) (string, error) {
	if c, ok := s.canonical[slug]; ok {
		return c, nil
	}
	if s.canonical == nil {
		s.canonical = map[string]string{}
	}
	c := slug
	e, err := s.Entities.Get(ctx, slug)
	switch {
	case err == nil && e.MergedInto != "":
		c = e.MergedInto
	case err == nil, errors.Is(err, storage.ErrNotFound):
	default:
		return "", fmt.Errorf("entity %s: %w", slug, err)
	}
	s.canonical[slug] = c
	return c, nil
}

func (s *StoreSource) object(ctx context.Context, id string) (*storage.KnowledgeObject, error) {
	if o, ok := s.objects[id]; ok {
		return o, nil
	}
	if s.objects == nil {
		s.objects = map[string]*storage.KnowledgeObject{}
	}
	o, err := s.Objects.Get(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		s.objects[id] = nil
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("object %s: %w", id, err)
	}
	s.objects[id] = o
	return o, nil
}

// Candidates implements Source: the claims of other objects about one of
// the canonical entities c is about, newest objects first.
func (s *StoreSource) Candidates(ctx context.Context, c storage.Claim, limit int) ([]storage.Claim, error) {
	cs, ok := s.Objects.(storage.ClaimCandidateStore)
	if !ok {
		return nil, fmt.Errorf("%T cannot list claims by entity", s.Objects)
	}
	var canon []string
	for _, slug := range c.Entities {
		cn, err := s.canonicalSlug(ctx, slug)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(canon, cn) {
			canon = append(canon, cn)
		}
	}
	if len(canon) == 0 {
		return nil, nil
	}
	sort.Strings(canon)
	key := c.ObjectID + "\x00" + fmt.Sprint(canon, limit)
	refs, ok := s.pools[key]
	if !ok {
		var err error
		if refs, err = cs.ClaimsByEntity(ctx, canon, c.ObjectID, limit); err != nil {
			return nil, err
		}
		if s.pools == nil {
			s.pools = map[string][]storage.ClaimRef{}
		}
		s.pools[key] = refs
	}
	var out []storage.Claim
	for _, r := range refs {
		o, err := s.object(ctx, r.ObjectID)
		if err != nil {
			return nil, err
		}
		if o == nil {
			continue
		}
		for _, oc := range o.Claims() {
			if oc.ID == r.ClaimID {
				out = append(out, oc)
			}
		}
	}
	return out, nil
}

// Judged implements Source.
func (s *StoreSource) Judged(ctx context.Context, claimID string) (map[string]bool, error) {
	out := map[string]bool{}
	from, err := s.Edges.ListFrom(ctx, storage.NodeTypeClaim, claimID)
	if err != nil {
		return nil, err
	}
	for _, e := range from {
		if e.ToType == storage.NodeTypeClaim {
			out[e.ToID] = true
		}
	}
	to, err := s.Edges.ListTo(ctx, storage.NodeTypeClaim, claimID)
	if err != nil {
		return nil, err
	}
	for _, e := range to {
		if e.FromType == storage.NodeTypeClaim {
			out[e.FromID] = true
		}
	}
	return out, nil
}

// Save implements Source.
func (s *StoreSource) Save(ctx context.Context, edges []*storage.Edge) error {
	if len(edges) == 0 {
		return nil
	}
	_, err := s.Edges.CreateMissing(ctx, edges)
	return err
}

// ReconcileResult counts what Reconcile did to the claim edges of an object.
type ReconcileResult struct {
	Kept, Repointed, Deleted int
}

// Reconcile makes the claim edges of obj match its current claims after a
// re-derivation (ADR-087 section 3): an edge whose claim still exists at
// its node ID with the same stable key is kept; one whose claim moved to
// another node ID keeps its stable key and is re-pointed to the new ID;
// one whose claim is gone is deleted.
func Reconcile(ctx context.Context, es storage.EdgeStore, obj *storage.KnowledgeObject) (ReconcileResult, error) {
	var res ReconcileResult
	ces, ok := es.(storage.ClaimEdgeStore)
	if !ok {
		return res, nil
	}
	edges, err := ces.ClaimEdges(ctx, obj.ID)
	if err != nil {
		return res, fmt.Errorf("claim link: list claim edges: %w", err)
	}
	byID, byKey := map[string]storage.Claim{}, map[string]storage.Claim{}
	for _, c := range obj.Claims() {
		byID[c.ID] = c
		if c.StableKey != "" {
			byKey[c.StableKey] = c
		}
	}
	var stale, fresh []*storage.Edge
	for _, e := range edges {
		keys := stableKeys(e)
		repointed := *e
		repointed.ID = uuid.NewString()
		keep, drop := true, false
		for i, end := range []*string{&repointed.FromID, &repointed.ToID} {
			if nodeObject(*end) != obj.ID {
				continue
			}
			key := ""
			if i < len(keys) {
				key = keys[i]
			}
			switch cur, here := byID[*end]; {
			case here && (key == "" || cur.StableKey == key):
			case key != "" && byKey[key].ID != "":
				*end = byKey[key].ID
				keep = false
			default:
				drop = true
			}
		}
		switch {
		case drop:
			stale = append(stale, e)
			res.Deleted++
		case !keep:
			stale = append(stale, e)
			fresh = append(fresh, &repointed)
			res.Repointed++
		default:
			res.Kept++
		}
	}
	for _, e := range stale {
		if err := es.Delete(ctx, e.ID); err != nil {
			return res, fmt.Errorf("claim link: delete stale edge: %w", err)
		}
	}
	if _, err := es.CreateMissing(ctx, fresh); err != nil {
		return res, fmt.Errorf("claim link: re-point edges: %w", err)
	}
	return res, nil
}

// nodeObject is the object ID of a claim node ID.
func nodeObject(nodeID string) string {
	ref, err := storage.ParseNodeID(nodeID)
	if err != nil {
		return ""
	}
	return ref.ObjectID
}

// stableKeys reads the stable keys an edge carries, from end then to end.
func stableKeys(e *storage.Edge) []string {
	switch v := e.Metadata[MetaKeys].(type) {
	case []string:
		return v
	case []any:
		out := make([]string, len(v))
		for i, k := range v {
			out[i], _ = k.(string)
		}
		return out
	}
	return nil
}
