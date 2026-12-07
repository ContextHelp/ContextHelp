package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// scopedFallbackSeedScore is assigned to in-scope objects loaded directly when
// global hybrid search top-K was filled by out-of-scope objects, keeping real
// search hits ranked ahead of supplemented objects.
const scopedFallbackSeedScore = 0.001

// cleanScopeList trims whitespace, rejects empty explicit entries, and
// deduplicates while preserving order.
func cleanScopeList(kind string, raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		v := strings.TrimSpace(item)
		if v == "" {
			return nil, fmt.Errorf("%w: empty %s scope value", ErrInvalidConsolidate, kind)
		}
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out, nil
}

// resolveScopeObjects resolves optional collection and object scope filters
// through the viewer-scoped store.
//
// Rules:
//   - Empty collections and objects -> unscoped (nil, false, nil).
//   - Non-empty collections -> each collection must resolve via MatchCollection
//     (exact ID or unique folded name); unknown/close -> storage.ErrNotFound,
//     ambiguous -> ErrAmbiguousCollection. Membership is the union of all
//     resolved collections' items (may be an empty non-nil map).
//   - Non-empty objects -> every object ID must exist in the viewer's object
//     store (missing/hidden -> storage.ErrNotFound). When collections are also
//     supplied, every object ID must belong to the resolved collection(s)
//     (out-of-collection -> ErrInvalidConsolidate). Scope never widens.
func (s *Service) resolveScopeObjects(ctx context.Context, collections, objects []string) (map[string]bool, bool, error) {
	cols, err := cleanScopeList("collection", collections)
	if err != nil {
		return nil, false, err
	}
	objs, err := cleanScopeList("object", objects)
	if err != nil {
		return nil, false, err
	}
	if len(cols) == 0 && len(objs) == 0 {
		return nil, false, nil
	}

	store := s.Store(ctx)
	var colObjects map[string]bool
	if len(cols) > 0 {
		colObjects = map[string]bool{}
		for _, ref := range cols {
			col, err := s.ResolveCollection(ctx, ref, "")
			if err != nil {
				return nil, false, err
			}
			items, err := store.Collections().ListItems(ctx, col.ID, 0, 0)
			if err != nil {
				return nil, false, fmt.Errorf("list collection items %s: %w", col.ID, err)
			}
			for _, it := range items {
				if it != nil && it.ObjectID != "" {
					colObjects[it.ObjectID] = true
				}
			}
		}
	}

	if len(objs) > 0 {
		objAllowed := make(map[string]bool, len(objs))
		for _, id := range objs {
			obj, err := store.Objects().Get(ctx, id)
			if errors.Is(err, storage.ErrNotFound) || (err == nil && obj == nil) {
				return nil, false, fmt.Errorf("object %q: %w", id, storage.ErrNotFound)
			}
			if err != nil {
				return nil, false, fmt.Errorf("read object %q: %w", id, err)
			}
			if len(cols) > 0 && !colObjects[id] {
				return nil, false, fmt.Errorf("%w: object %q is not in the requested collection(s)", ErrInvalidConsolidate, id)
			}
			objAllowed[id] = true
		}
		return objAllowed, true, nil
	}

	return colObjects, true, nil
}

func isNoTranscriptObject(o *storage.KnowledgeObject) bool {
	if o == nil || o.Metadata == nil {
		return false
	}
	if v, ok := o.Metadata["no_transcript"].(bool); ok && v {
		return true
	}
	status, _ := o.Metadata["transcript_status"].(string)
	return status == "no_transcript"
}

func skipConsolidateObject(o *storage.KnowledgeObject) bool {
	if o == nil || o.Type == EntityPageType {
		return true
	}
	return isNoTranscriptObject(o) && strings.TrimSpace(o.RawContent) == ""
}

func buildConsolidateSeed(
	ctx context.Context,
	store storage.StorageDriver,
	results []HybridResult,
	allowed map[string]bool,
	scoped bool,
	lim int,
	hasFilter bool,
) []consolidate.SeedObject {
	seed := make([]consolidate.SeedObject, 0, lim)
	seen := make(map[string]bool, lim)
	for _, r := range results {
		if len(seed) >= lim {
			break
		}
		if skipConsolidateObject(r.Object) || seen[r.Object.ID] {
			continue
		}
		if scoped && !allowed[r.Object.ID] {
			continue
		}
		seen[r.Object.ID] = true
		seed = append(seed, consolidate.SeedObject{
			Object:   r.Object,
			Score:    r.Breakdown.Total,
			BothLegs: r.Breakdown.FTS > 0 && r.Breakdown.Vector > 0,
		})
	}
	if !scoped || hasFilter || len(seed) >= lim || len(seed) >= len(allowed) {
		return seed
	}
	return supplementScopedSeed(ctx, store, seed, seen, allowed, lim)
}

func supplementScopedSeed(
	ctx context.Context,
	store storage.StorageDriver,
	seed []consolidate.SeedObject,
	seen map[string]bool,
	allowed map[string]bool,
	lim int,
) []consolidate.SeedObject {
	ids := make([]string, 0, len(allowed))
	for id := range allowed {
		if !seen[id] {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		if len(seed) >= lim {
			break
		}
		obj, err := store.Objects().Get(ctx, id)
		if err != nil || skipConsolidateObject(obj) {
			continue
		}
		seed = append(seed, consolidate.SeedObject{
			Object: obj,
			Score:  scopedFallbackSeedScore,
		})
	}
	return seed
}
