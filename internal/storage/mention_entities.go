package storage

import (
	"context"
	"errors"
	"fmt"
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
