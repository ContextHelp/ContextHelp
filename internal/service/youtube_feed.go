package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	kitbus "hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/episodespec"
	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/youtube"
)

// ErrInvalidBackfill wraps rejected feed backfill parameters (negative counts
// or backfill requested on a non-YouTube feed).
var ErrInvalidBackfill = errors.New("invalid backfill")

const (
	youtubeAtomFormat      = "atom"
	youtubeCaptionsPipe    = "youtube.captions"
	defaultBackfillPipe    = "url.generic"
	sourceFeedBackfillJobs = "service.feed_backfill"
)

// FeedBackfillSummary reports the outcome of a YouTube back-catalog fill.
type FeedBackfillSummary struct {
	Total        int      `json:"total"`
	Enqueued     int      `json:"enqueued"`
	Deduplicated int      `json:"deduplicated"`
	JobIDs       []string `json:"job_ids,omitempty"`
}

// CreateFeedResult bundles a newly created feed with its collection and
// optional back-catalog fill or selective episode preview summary.
type CreateFeedResult struct {
	Feed                  *storage.Feed        `json:"feed,omitempty"`
	Collection            *storage.Collection  `json:"collection,omitempty"`
	Backfill              *FeedBackfillSummary `json:"backfill,omitempty"`
	DryRun                bool                 `json:"dry_run,omitempty"`
	FeedURL               string               `json:"feed_url,omitempty"`
	Matched               []EpisodeMatch       `json:"matched,omitempty"`
	TotalCandidates       int                  `json:"total_candidates,omitempty"`
	DateLookups           int                  `json:"date_lookups,omitempty"`
	DateLookupCapped      bool                 `json:"date_lookup_capped,omitempty"`
	TranscriptUnavailable bool                 `json:"transcript_unavailable,omitempty"`
	Note                  string               `json:"note,omitempty"`
}

type preparedFeedCreate struct {
	feedURL  string
	format   string
	title    string
	medium   string
	settings storage.CollectionSettings
	listing  *youtube.BackfillListing
	selected *selectedFeedCandidates
}

// CreateFeedWithResult creates a feed subscription, resolves YouTube channel
// or playlist URLs to their official Atom feed URL, creates the feed's
// collection, and optionally runs a metadata-only YouTube backfill or
// selective --episodes ingest (or a zero-write dry-run preview).
func (s *Service) CreateFeedWithResult(ctx context.Context, rawURL, format string, opts FeedOptions) (*CreateFeedResult, error) {
	prep, err := s.prepareFeedCreation(ctx, rawURL, format, opts)
	if err != nil {
		return nil, err
	}

	if opts.DryRun {
		res := &CreateFeedResult{
			DryRun:  true,
			FeedURL: prep.feedURL,
		}
		if prep.selected != nil {
			res.Matched = prep.selected.episodeMatches()
			res.TotalCandidates = prep.selected.totalCandidates
			res.DateLookups = prep.selected.dateLookups
			res.DateLookupCapped = prep.selected.dateLookupCapped
			res.TranscriptUnavailable = prep.selected.transcriptUnavailable
			res.Note = prep.selected.note
		}
		return res, nil
	}

	now := time.Now()
	feed := &storage.Feed{
		ID:        "feed_" + uuid.New().String()[:8],
		URL:       prep.feedURL,
		Title:     prep.title,
		Format:    prep.format,
		Status:    storage.FeedStatusActive,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.Store(ctx).Feeds().Create(ctx, feed); err != nil {
		return nil, fmt.Errorf("create feed: %w", err)
	}

	col, err := s.CreateCollection(ctx, CollectionSpec{
		Kind:      storage.CollectionKindFeed,
		Name:      feedCollectionName(feed),
		Medium:    prep.medium,
		ProfileID: opts.ProfileID,
		FeedID:    feed.ID,
		Settings:  prep.settings,
	})
	if err != nil {
		_ = s.Store(ctx).Feeds().Delete(ctx, feed.ID)
		return nil, fmt.Errorf("create feed: %w", err)
	}

	res := &CreateFeedResult{
		Feed:       feed,
		Collection: col,
	}
	if prep.selected != nil {
		summary, err := s.enqueueSelectiveCandidates(ctx, feed, col, prep.selected.matched)
		if err != nil {
			return nil, fmt.Errorf("create feed selective episodes: %w", err)
		}
		res.Backfill = summary
		res.Matched = prep.selected.episodeMatches()
		res.TotalCandidates = prep.selected.totalCandidates
		res.DateLookups = prep.selected.dateLookups
		res.DateLookupCapped = prep.selected.dateLookupCapped
		res.TranscriptUnavailable = prep.selected.transcriptUnavailable
		res.Note = prep.selected.note
		return res, nil
	}
	if prep.listing != nil {
		summary, err := s.enqueueBackfillItems(ctx, feed, col, prep.listing.Items)
		if err != nil {
			return nil, fmt.Errorf("create feed backfill: %w", err)
		}
		res.Backfill = summary
	}

	return res, nil
}

func (s *Service) prepareFeedCreation(ctx context.Context, rawURL, format string, opts FeedOptions) (preparedFeedCreate, error) {
	spec, set, err := s.validateFeedOptions(ctx, opts)
	if err != nil {
		return preparedFeedCreate{}, err
	}

	resolved, err := youtube.ResolveFeedURL(ctx, rawURL)
	if err != nil {
		return preparedFeedCreate{}, fmt.Errorf("create feed: %w", err)
	}

	if opts.Backfill > 0 && !resolved.IsYouTube {
		return preparedFeedCreate{}, fmt.Errorf("create feed: %w: backfill is only supported for YouTube feeds", ErrInvalidBackfill)
	}

	feedFormat, medium := resolveFeedFormatAndMedium(format, opts.Medium, resolved)
	if err := (&storage.Collection{Medium: medium}).ValidateMedium(); err != nil {
		return preparedFeedCreate{}, fmt.Errorf("create feed: %w", err)
	}

	prep := preparedFeedCreate{
		feedURL:  resolved.FeedURL,
		format:   feedFormat,
		title:    resolved.Title,
		medium:   medium,
		settings: set,
	}
	if err := s.populateFeedPrepCandidates(ctx, resolved, opts, spec, &prep); err != nil {
		return preparedFeedCreate{}, err
	}
	return prep, nil
}

func (s *Service) validateFeedOptions(ctx context.Context, opts FeedOptions) (*episodespec.Spec, storage.CollectionSettings, error) {
	if opts.Backfill < 0 {
		return nil, storage.CollectionSettings{}, fmt.Errorf("create feed: %w: backfill must be >= 0", ErrInvalidBackfill)
	}
	episodesRaw := strings.TrimSpace(opts.Episodes)
	if opts.Backfill > 0 && episodesRaw != "" {
		return nil, storage.CollectionSettings{}, fmt.Errorf("create feed: %w: cannot combine backfill and episodes", ErrInvalidBackfill)
	}
	var spec *episodespec.Spec
	if episodesRaw != "" {
		parsed, err := episodespec.Parse(episodesRaw)
		if err != nil {
			return nil, storage.CollectionSettings{}, fmt.Errorf("create feed: %w: %w", ErrInvalidEpisodesSpec, err)
		}
		spec = parsed
	}

	var set storage.CollectionSettings
	if opts.Settings != nil {
		set = *opts.Settings
	}
	if opts.Medium != "" {
		if err := (&storage.Collection{Medium: opts.Medium}).ValidateMedium(); err != nil {
			return nil, storage.CollectionSettings{}, fmt.Errorf("create feed: %w", err)
		}
	}
	if err := s.validateCollectionSettings(ctx, set); err != nil {
		return nil, storage.CollectionSettings{}, fmt.Errorf("create feed: %w", err)
	}
	return spec, set, nil
}

func (s *Service) populateFeedPrepCandidates(
	ctx context.Context,
	resolved youtube.ResolvedFeed,
	opts FeedOptions,
	spec *episodespec.Spec,
	prep *preparedFeedCreate,
) error {
	if spec != nil || opts.DryRun {
		selected, err := s.selectFeedCandidates(ctx, resolved, resolved.FeedURL, opts.ProfileID, spec, opts.MaxDateLookups)
		if err != nil {
			return fmt.Errorf("create feed: %w", err)
		}
		if prep.title == "" {
			prep.title = selected.title
		}
		prep.selected = &selected
		return nil
	}
	if opts.Backfill > 0 {
		listing, err := youtube.ListBackfill(ctx, resolved.SourceURL, opts.Backfill)
		if err != nil {
			return fmt.Errorf("create feed: %w", err)
		}
		if prep.title == "" {
			prep.title = listing.Title
		}
		prep.listing = listing
	}
	return nil
}

func resolveFeedFormatAndMedium(format, medium string, resolved youtube.ResolvedFeed) (string, string) {
	feedFormat := strings.TrimSpace(format)
	if resolved.IsYouTube {
		if feedFormat == "" {
			feedFormat = youtubeAtomFormat
		}
		if medium == "" {
			medium = storage.MediumYouTube
		}
		return feedFormat, medium
	}
	if medium == "" {
		medium = storage.MediumForFeedURL(resolved.FeedURL)
	}
	return feedFormat, medium
}

func (s *Service) enqueueBackfillItems(ctx context.Context, feed *storage.Feed, col *storage.Collection, items []youtube.BackfillItem) (*FeedBackfillSummary, error) {
	summary := &FeedBackfillSummary{Total: len(items)}
	if len(items) == 0 {
		return summary, nil
	}

	pipe := s.backfillItemPipeline(ctx, col)
	seen := make(map[string]bool, len(items))
	now := time.Now().Truncate(time.Second)

	for _, item := range items {
		if seen[item.GUID] {
			summary.Deduplicated++
			continue
		}
		seen[item.GUID] = true

		deduped, err := s.dedupBackfillItem(ctx, feed.ID, col, item)
		if err != nil {
			return nil, err
		}
		if deduped {
			summary.Deduplicated++
			continue
		}

		if s.Queue == nil {
			continue
		}
		job := buildBackfillJob(feed, col, item, pipe, now)
		if err := s.Queue.Enqueue(ctx, job); err != nil {
			return nil, fmt.Errorf("enqueue backfill item %q: %w", item.GUID, err)
		}
		if s.Bus != nil {
			_ = s.Bus.Publish(ctx, kitbus.NewEvent(events.TopicJobEnqueued, sourceFeedBackfillJobs, job))
		}
		summary.Enqueued++
		summary.JobIDs = append(summary.JobIDs, job.ID)
	}

	return summary, nil
}

func (s *Service) backfillItemPipeline(ctx context.Context, col *storage.Collection) string {
	if col != nil && col.Settings.Pipeline != "" {
		return col.Settings.Pipeline
	}
	if s.pipelineExists(ctx, youtubeCaptionsPipe) {
		return youtubeCaptionsPipe
	}
	return defaultBackfillPipe
}

func (s *Service) dedupBackfillItem(ctx context.Context, feedID string, col *storage.Collection, item youtube.BackfillItem) (bool, error) {
	st := s.Store(ctx)
	if item.GUID != "" {
		exists, err := st.FeedItems().ExistsByGUID(ctx, feedID, item.GUID)
		if err != nil {
			return false, fmt.Errorf("check feed item %q: %w", item.GUID, err)
		}
		if exists {
			return true, nil
		}
	}

	if item.SourceKey == "" {
		return false, nil
	}

	existing, err := st.Objects().GetBySourceKey(ctx, item.SourceKey, col.ProfileID)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return false, fmt.Errorf("check source_key %q: %w", item.SourceKey, err)
	}
	if existing == nil {
		return false, nil
	}

	if err := s.linkBackfillExisting(ctx, feedID, col.ID, item, existing.ID); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Service) linkBackfillExisting(ctx context.Context, feedID, collectionID string, item youtube.BackfillItem, objectID string) error {
	st := s.Store(ctx)
	if feedID != "" && item.GUID != "" {
		fi := &storage.FeedItem{
			ID:       uuid.New().String(),
			FeedID:   feedID,
			GUID:     item.GUID,
			Link:     item.Link,
			ObjectID: objectID,
		}
		if err := st.FeedItems().Create(ctx, fi); err != nil && !errors.Is(err, storage.ErrAlreadyExists) {
			return fmt.Errorf("record feed item %q: %w", item.GUID, err)
		}
	}

	itemKey := item.GUID
	if itemKey == "" {
		itemKey = item.SourceKey
	}
	if collectionID != "" && itemKey != "" {
		_, err := st.Collections().AddItem(ctx, &storage.CollectionItem{
			CollectionID: collectionID,
			ObjectID:     objectID,
			ItemKey:      itemKey,
			Home:         true,
		})
		if err != nil {
			return fmt.Errorf("link collection item %q: %w", itemKey, err)
		}
	}
	return nil
}

func buildBackfillJob(feed *storage.Feed, col *storage.Collection, item youtube.BackfillItem, pipe string, now time.Time) *storage.Job {
	colMap := map[string]any{
		storageutil.CollectionIDKey:     col.ID,
		storageutil.CollectionFeedIDKey: feed.ID,
		storageutil.CollectionItemKey:   item.GUID,
	}
	if col.Settings.Language != "" {
		colMap[storageutil.CollectionLanguageKey] = col.Settings.Language
	}

	fiMap := map[string]any{
		"feed_id":  feed.ID,
		"feed_url": feed.URL,
		"guid":     item.GUID,
		"link":     item.Link,
		"title":    item.Title,
		"video_id": item.VideoID,
	}
	if item.ChannelID != "" {
		fiMap["channel_id"] = item.ChannelID
	}
	if item.Published != "" {
		fiMap["published"] = item.Published
	}
	if item.Duration > 0 {
		fiMap["duration"] = item.Duration
	}
	if item.Thumbnail != "" {
		fiMap["thumbnail"] = item.Thumbnail
	}

	payload, encoding := jobs.Payload(item.Link)
	return &storage.Job{
		ID:              uuid.New().String(),
		Type:            "ingest:feed_item",
		Status:          storage.JobPending,
		Payload:         payload,
		PayloadEncoding: encoding,
		Pipeline:        pipe,
		Source:          item.Link,
		MaxRetries:      3,
		CreatedAt:       now,
		UpdatedAt:       now,
		UserProfile:     col.ProfileID,
		UserSourceKey:   item.SourceKey,
		UserData: map[string]any{
			storageutil.CollectionDataKey: colMap,
			storageutil.FeedItemDataKey:   fiMap,
		},
	}
}
