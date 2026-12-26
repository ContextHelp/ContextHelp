package storage

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	uri "hop.top/cite/scheme"
)

// EnsureMentionEntity makes sure the entity a mention names has a row,
// the entity every mention edge points at. A mention that resolves, by
// slug or alias, to an existing entity of any content status is left as
// it is and that entity returned with created false. An unresolved one
// gets a local placeholder, a ContentStatusThin row titled from its slug
// (ADR-029), returned with created true. A u that is no ctxt://entity/
// URI has no entity: it returns nil.
func EnsureMentionEntity(ctx context.Context, entities EntityStore, u uri.URI, now time.Time) (entity *Entity, created bool, err error) {
	slug := MentionSlug(u)
	if slug == "" {
		return nil, false, nil
	}
	found, rerr := entities.Resolve(ctx, slug)
	switch {
	case rerr == nil && found != nil:
		return found, false, nil
	case rerr != nil && !errors.Is(rerr, ErrNotFound):
		return nil, false, fmt.Errorf("resolve entity %q: %w", slug, rerr)
	}
	entity = &Entity{
		Slug:          slug,
		Title:         MentionTitle(slug),
		Namespace:     strings.SplitN(slug, "/", 2)[0],
		ContentStatus: ContentStatusThin,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	if err := entities.UpsertThin(ctx, entity); err != nil {
		return nil, false, fmt.Errorf("upsert thin entity %q: %w", slug, err)
	}
	return entity, true, nil
}

// WriteMentionEdges stores the missing ones of edges, the mention edges
// of targets, and makes sure each target's entity has a row. It returns
// how many edges it created. The entities are ensured again once the
// edges are stored: until then nothing names a new placeholder, and an
// erasure's sweep (SweepOrphanPlaceholders) may delete it.
func WriteMentionEdges(ctx context.Context, entities EntityStore, store EdgeStore, targets []uri.URI, edges []*Edge, now time.Time) (int, error) {
	if err := EnsureMentionEntities(ctx, entities, targets, now); err != nil {
		return 0, fmt.Errorf("ensure entities: %w", err)
	}
	created, err := store.CreateMissing(ctx, edges)
	if err != nil {
		return 0, fmt.Errorf("create edges: %w", err)
	}
	if err := EnsureMentionEntities(ctx, entities, targets, now); err != nil {
		return created, fmt.Errorf("ensure entities: %w", err)
	}
	return created, nil
}

// EntityMentionURI is the node ID a mention of the entity slug has with
// no query or fragment (MentionTarget).
func EntityMentionURI(slug string) string {
	return MentionTarget(uri.URI{Scheme: mentionScheme, Namespace: mentionNamespace, ID: slug})
}

// UnnamedPlaceholders returns the slugs of the rows, given as slug to
// title, that are still titled from their slug and that none of nodes,
// the entity ends of the stored edges, names.
func UnnamedPlaceholders(rows map[string]string, nodes []string) []string {
	named := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		named[n] = true
		named[MentionTargetSlug(n)] = true
	}
	var out []string
	for slug, title := range rows {
		// The URI too: a slug may hold a # or ? itself (concept/c#), which
		// MentionTargetSlug reads as the start of a fragment or query.
		if title == MentionTitle(slug) && !named[slug] && !named[EntityMentionURI(slug)] {
			out = append(out, slug)
		}
	}
	slices.Sort(out)
	return out
}

// WithoutErasedNames returns the entities of a pushed batch a store may
// keep: when an object of the batch has a source key erased with a
// tombstone, only the ones an edge of another object of it names. The
// store refuses that object, and a name only it holds goes with it.
func WithoutErasedNames(ctx context.Context, tombs TombstoneStore, objects []KnowledgeObject, edges []Edge, entities []Entity) ([]Entity, error) {
	if tombs == nil || len(entities) == 0 {
		return entities, nil
	}
	kept := make(map[string]bool, len(objects))
	for i := range objects {
		if key := objects[i].SourceKey; key != "" {
			erased, err := tombs.Exists(ctx, key)
			if err != nil {
				return nil, fmt.Errorf("check erased source: %w", err)
			}
			if erased {
				continue
			}
		}
		kept[objects[i].ID] = true
	}
	if len(kept) == len(objects) {
		return entities, nil
	}
	named := map[string]bool{}
	name := func(node string) { named[node], named[MentionTargetSlug(node)] = true, true }
	for i := range edges {
		e := &edges[i]
		if e.ToType == "entity" && kept[e.FromID] {
			name(e.ToID)
		}
		if e.FromType == "entity" && kept[e.ToID] {
			name(e.FromID)
		}
	}
	var out []Entity
	for i := range entities {
		if named[entities[i].Slug] {
			out = append(out, entities[i])
		}
	}
	return out, nil
}

// RestoreEntities stores thin each of entities that has a slug and no
// row: for a writer that stored entities before the edges naming them,
// as WriteMentionEdges ensures its own again.
func RestoreEntities(ctx context.Context, store EntityStore, entities []Entity) error {
	for i := range entities {
		ent := &entities[i]
		if ent.Slug == "" {
			continue
		}
		_, err := store.Get(ctx, ent.Slug)
		if err == nil {
			continue
		}
		if !errors.Is(err, ErrNotFound) {
			return fmt.Errorf("look up entity %q: %w", ent.Slug, err)
		}
		if err := store.UpsertThin(ctx, ent); err != nil {
			return fmt.Errorf("upsert entity %q: %w", ent.Slug, err)
		}
	}
	return nil
}

// EnsureMentionEntities runs EnsureMentionEntity for each target. A
// writer of mention edges goes through WriteMentionEdges, or runs this
// after it wrote them, so no edge names an entity without a row.
func EnsureMentionEntities(ctx context.Context, entities EntityStore, targets []uri.URI, now time.Time) error {
	for _, u := range targets {
		if _, _, err := EnsureMentionEntity(ctx, entities, u, now); err != nil {
			return err
		}
	}
	return nil
}

// MentionTitle derives a display title from an entity slug: its last
// segment, dashes and underscores replaced with spaces.
func MentionTitle(slug string) string {
	parts := strings.Split(slug, "/")
	last := parts[len(parts)-1]
	last = strings.ReplaceAll(last, "-", " ")
	return strings.ReplaceAll(last, "_", " ")
}
