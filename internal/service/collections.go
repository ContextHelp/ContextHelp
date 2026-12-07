package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// CollectionSpec describes a collection to create. Kind feed needs FeedID
// and kind selection has none.
type CollectionSpec struct {
	Kind      string
	Name      string
	Medium    string
	ProfileID string
	FeedID    string
	Settings  storage.CollectionSettings
}

// CollectionSettingsPatch changes some settings and leaves the rest: a
// nil field is kept, an empty string clears the setting.
type CollectionSettingsPatch = storage.CollectionSettingsPatch

// validateCollectionSettings is the one place a settings value is accepted
// or refused: the syntax check is storage's, and a pipeline override must
// name an active, non-container pipeline so a sync cannot point at nothing.
func (s *Service) validateCollectionSettings(ctx context.Context, set storage.CollectionSettings) error {
	if err := set.Validate(); err != nil {
		return err
	}
	if set.Pipeline == "" {
		return nil
	}
	if !s.pipelineExists(ctx, set.Pipeline) {
		return fmt.Errorf("%w: pipeline %q does not exist", storage.ErrInvalidSettings, set.Pipeline)
	}
	if s.pipelineArchived(ctx, set.Pipeline) {
		return fmt.Errorf("%w: pipeline %q is archived", storage.ErrInvalidSettings, set.Pipeline)
	}
	if step := s.pipelineContainerStep(ctx, set.Pipeline); step != "" {
		return fmt.Errorf("%w: pipeline %q fans out (its step %s stages items); the override is the pipeline each item runs",
			storage.ErrInvalidSettings, set.Pipeline, step)
	}
	return nil
}

// pipelineContainerStep names the step of pipeline name that stages or
// enqueues a container's items (reanalyze_steps.go knows the set), or "".
// Such a pipeline produces no content of its own, so it cannot be what an
// item runs.
func (s *Service) pipelineContainerStep(ctx context.Context, name string) string {
	if p, err := s.Pipes.Get(name); err == nil && p != nil {
		for _, st := range p.Steps {
			if containerSteps[st.Name()] {
				return st.Name()
			}
		}
		return ""
	}
	if s.store == nil {
		return ""
	}
	p, err := s.Store(ctx).Pipelines().Get(ctx, name)
	if err != nil || p == nil {
		return ""
	}
	for _, st := range p.Steps {
		if containerSteps[st.Name] {
			return st.Name
		}
	}
	return ""
}

// CreateCollection creates a collection after validating its medium and
// settings.
func (s *Service) CreateCollection(ctx context.Context, spec CollectionSpec) (*storage.Collection, error) {
	medium := spec.Medium
	if medium == "" {
		medium = storage.DefaultCollectionMedium
	}
	if err := (&storage.Collection{Medium: medium}).ValidateMedium(); err != nil {
		return nil, fmt.Errorf("create collection: %w", err)
	}
	if err := s.validateCollectionSettings(ctx, spec.Settings); err != nil {
		return nil, fmt.Errorf("create collection: %w", err)
	}
	c := &storage.Collection{
		ID:        "col_" + uuid.New().String()[:8],
		ProfileID: spec.ProfileID,
		Kind:      spec.Kind,
		Name:      spec.Name,
		Medium:    medium,
		FeedID:    spec.FeedID,
		Settings:  spec.Settings,
	}
	st := s.Store(ctx).Collections()
	var err error
	if spec.Kind == storage.CollectionKindFeed {
		// Checks, in the same transaction, that the feed still exists.
		err = st.CreateFeedCollection(ctx, c)
	} else {
		err = st.Create(ctx, c)
	}
	if err != nil {
		return nil, fmt.Errorf("create collection: %w", err)
	}
	return c, nil
}

// GetCollection returns a collection, or storage.ErrNotFound.
func (s *Service) GetCollection(ctx context.Context, id string) (*storage.Collection, error) {
	return s.Store(ctx).Collections().Get(ctx, id)
}

// ListCollections lists collections matching the filter.
func (s *Service) ListCollections(ctx context.Context, f storage.CollectionFilter) ([]*storage.Collection, error) {
	return s.Store(ctx).Collections().List(ctx, f)
}

// UpdateCollectionSettings applies a settings patch to a collection after
// validating every changed field.
func (s *Service) UpdateCollectionSettings(ctx context.Context, id string, p CollectionSettingsPatch) (*storage.Collection, error) {
	if err := s.validateCollectionSettings(ctx, p.Apply(storage.CollectionSettings{})); err != nil {
		return nil, fmt.Errorf("update collection settings: %w", err)
	}
	st := s.Store(ctx).Collections()
	if p.Empty() {
		return st.Get(ctx, id)
	}
	merged, err := st.PatchSettings(ctx, id, p)
	if err != nil {
		return nil, fmt.Errorf("update collection settings: %w", err)
	}
	col, err := st.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	col.Settings = merged
	return col, nil
}

// DeleteCollection removes a collection and its items; objects stay.
func (s *Service) DeleteCollection(ctx context.Context, id string) error {
	return s.Store(ctx).Collections().Delete(ctx, id)
}

// EnsureFeedCollection returns the collection of a feed, creating it the
// first time the feed is used when it has none: a feed added before
// collections existed gets its own here, with no backfill. A feed that
// does not exist is storage.ErrNotFound.
func (s *Service) EnsureFeedCollection(ctx context.Context, feedID string) (*storage.Collection, error) {
	st := s.Store(ctx)
	col, err := st.Collections().GetByFeed(ctx, feedID)
	if err == nil || !errors.Is(err, storage.ErrNotFound) {
		return col, err
	}
	feed, err := st.Feeds().Get(ctx, feedID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("feed %q not found: %w", feedID, storage.ErrNotFound)
		}
		return nil, fmt.Errorf("feed %q: %w", feedID, err)
	}
	col, err = s.CreateCollection(ctx, CollectionSpec{
		Kind:   storage.CollectionKindFeed,
		Name:   feedCollectionName(feed),
		Medium: storage.MediumForFeedURL(feed.URL),
		FeedID: feed.ID,
	})
	if errors.Is(err, storage.ErrAlreadyExists) {
		// Another request created it between the read and the insert.
		return st.Collections().GetByFeed(ctx, feedID)
	}
	return col, err
}

func feedCollectionName(f *storage.Feed) string {
	if f.Title != "" {
		return f.Title
	}
	return f.URL
}

// GetFeedSettings returns the collection of a feed, which carries its
// settings, creating it on first use.
func (s *Service) GetFeedSettings(ctx context.Context, feedID string) (*storage.Collection, error) {
	return s.EnsureFeedCollection(ctx, feedID)
}

// UpdateFeedSettings applies the patch to the settings of the feed's
// collection and returns the collection. Everything is validated before
// anything is written, and the store merges the settings in one transaction
// so concurrent patches of different keys all land.
func (s *Service) UpdateFeedSettings(ctx context.Context, feedID string, p CollectionSettingsPatch) (*storage.Collection, error) {
	col, err := s.EnsureFeedCollection(ctx, feedID)
	if err != nil {
		return nil, err
	}
	if err := s.validateCollectionSettings(ctx, p.Apply(storage.CollectionSettings{})); err != nil {
		return nil, fmt.Errorf("update feed settings: %w", err)
	}
	if p.Empty() {
		return col, nil
	}
	merged, err := s.Store(ctx).Collections().PatchSettings(ctx, col.ID, p)
	if err != nil {
		return nil, fmt.Errorf("update feed settings: %w", err)
	}
	col.Settings = merged
	return col, nil
}

// FeedCollections maps each feed's ID to its collection. A feed with no
// collection yet is not in it.
func (s *Service) FeedCollections(ctx context.Context) (map[string]*storage.Collection, error) {
	cols, err := s.Store(ctx).Collections().List(ctx, storage.CollectionFilter{Kind: storage.CollectionKindFeed})
	if err != nil {
		return nil, err
	}
	out := make(map[string]*storage.Collection, len(cols))
	for _, c := range cols {
		out[c.FeedID] = c
	}
	return out, nil
}

// AddCollectionItem links an object to a collection; it reports whether
// it added a row. Secondary collections never override an existing home=true
// collection for the same object.
func (s *Service) AddCollectionItem(ctx context.Context, it *storage.CollectionItem) (bool, error) {
	if it != nil && it.Home {
		if hasHome, err := s.objectHasHomeCollection(ctx, it.ObjectID, it.CollectionID); err == nil && hasHome {
			it.Home = false
		}
	}
	return s.Store(ctx).Collections().AddItem(ctx, it)
}

// RemoveCollectionItem unlinks an item from a collection; the object stays.
func (s *Service) RemoveCollectionItem(ctx context.Context, collectionID, itemKey string) error {
	_, err := s.Store(ctx).Collections().RemoveItem(ctx, collectionID, itemKey)
	return err
}

// ListCollectionItems returns the items of a collection ordered by position.
func (s *Service) ListCollectionItems(ctx context.Context, collectionID string, limit, offset int) ([]*storage.CollectionItem, error) {
	st := s.Store(ctx).Collections()
	if _, err := st.Get(ctx, collectionID); err != nil {
		return nil, err
	}
	return st.ListItems(ctx, collectionID, limit, offset)
}

// FeedOptions are what a feed's creation may state beyond its URL and
// format. The zero value is a plain subscription.
type FeedOptions struct {
	// Medium is the collection's medium; empty takes it from the URL
	// (storage.MediumForFeedURL).
	Medium string
	// ProfileID is the profile of the caller that adds the feed: the
	// collection's profile_id, and so the profile of its items' objects.
	// Empty when the caller names none.
	ProfileID string
	// Settings are the collection's settings; nil for none.
	Settings *storage.CollectionSettings
	// Backfill, when > 0, runs a metadata-only YouTube back-catalog listing
	// for up to Backfill recent entries after creating the feed.
	Backfill int
	// Episodes, when non-empty, applies a selective --episodes filter to
	// enqueue only matching episodes on creation (or preview them on DryRun).
	Episodes string
	// DryRun, when true, previews matched episodes without creating the feed,
	// collection, or any ingestion jobs.
	DryRun bool
	// MaxDateLookups overrides youtube.DefaultMaxDateLookups when a
	// date-filtered Episodes spec runs on a YouTube feed.
	MaxDateLookups int
}

// CreateFeedWithSettings creates a feed subscription and its collection.
// YouTube channel and playlist URLs resolve to their official Atom feed URL
// automatically. The medium and the settings are validated before anything is
// written, so a refused value leaves no feed behind; a collection that cannot
// be written takes the feed back out.
func (s *Service) CreateFeedWithSettings(ctx context.Context, url, format string, opts FeedOptions) (*storage.Feed, error) {
	res, err := s.CreateFeedWithResult(ctx, url, format, opts)
	if err != nil {
		return nil, err
	}
	return res.Feed, nil
}
