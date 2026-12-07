package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/episodespec"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	pipesteps "github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/youtube"
)

// ErrInvalidEpisodesSpec wraps rejected --episodes specifications.
var ErrInvalidEpisodesSpec = errors.New("invalid episodes spec")

const (
	defaultSelectiveYouTubeScanLimit = 100
	defaultDryRunYouTubeScanLimit    = 15
	podcastLocalPipeline             = "podcast.local"
	textLongPipeline                 = "text.long"
	textShortPipeline                = "text.short"
	transcriptUnavailableNotice      = "Transcript text is not yet stored for uningested episodes; keyword matching searched titles and descriptions only."
)

// EpisodeMatch describes one episode matched by an --episodes spec or dry-run preview.
type EpisodeMatch struct {
	GUID          string `json:"guid,omitempty"`
	SourceKey     string `json:"source_key,omitempty"`
	VideoID       string `json:"video_id,omitempty"`
	Title         string `json:"title,omitempty"`
	Link          string `json:"link,omitempty"`
	Published     string `json:"published,omitempty"`
	EnclosureURL  string `json:"enclosure_url,omitempty"`
	AlreadyStored bool   `json:"already_stored,omitempty"`
}

// FeedSyncOptions configures selective episode sync and dry-run previews.
type FeedSyncOptions struct {
	Episodes       string `json:"episodes,omitempty"`
	DryRun         bool   `json:"dry_run,omitempty"`
	MaxDateLookups int    `json:"max_date_lookups,omitempty"`
}

// FeedSyncResult reports the outcome of POST /api/v1/feeds/{id}/sync.
type FeedSyncResult struct {
	JobID                 string         `json:"job_id,omitempty"`
	DryRun                bool           `json:"dry_run,omitempty"`
	EpisodesSpec          string         `json:"episodes,omitempty"`
	Matched               []EpisodeMatch `json:"matched,omitempty"`
	TotalCandidates       int            `json:"total_candidates,omitempty"`
	Enqueued              int            `json:"enqueued,omitempty"`
	Deduplicated          int            `json:"deduplicated,omitempty"`
	JobIDs                []string       `json:"job_ids,omitempty"`
	DateLookups           int            `json:"date_lookups,omitempty"`
	DateLookupCapped      bool           `json:"date_lookup_capped,omitempty"`
	TranscriptUnavailable bool           `json:"transcript_unavailable,omitempty"`
	Note                  string         `json:"note,omitempty"`
}

type selectiveCandidate struct {
	ep            episodespec.Candidate
	feedURL       string
	feedLanguage  string
	enclosureURL  string
	enclosureType string
	channelID     string
	duration      int64
	thumbnail     string
	isYouTube     bool
	isAudio       bool
	alreadyStored bool
}

type selectedFeedCandidates struct {
	title                 string
	matched               []selectiveCandidate
	totalCandidates       int
	dateLookups           int
	dateLookupCapped      bool
	transcriptUnavailable bool
	note                  string
}

func (s selectedFeedCandidates) episodeMatches() []EpisodeMatch {
	out := make([]EpisodeMatch, 0, len(s.matched))
	for _, c := range s.matched {
		out = append(out, EpisodeMatch{
			GUID:          c.ep.GUID,
			SourceKey:     c.ep.SourceKey,
			VideoID:       c.ep.VideoID,
			Title:         c.ep.Title,
			Link:          c.ep.Link,
			Published:     c.ep.Published,
			EnclosureURL:  c.enclosureURL,
			AlreadyStored: c.alreadyStored,
		})
	}
	return out
}

// SyncFeedWithOptions triggers either a standard feed.sync job (when Episodes
// is empty and DryRun is false), a dry-run preview (zero writes/jobs), or a
// selective episode sync enqueueing only episodes matching opts.Episodes.
func (s *Service) SyncFeedWithOptions(ctx context.Context, id string, opts FeedSyncOptions) (*FeedSyncResult, error) {
	episodesRaw := strings.TrimSpace(opts.Episodes)
	if episodesRaw == "" && !opts.DryRun {
		jobID, err := s.SyncFeed(ctx, id)
		if err != nil {
			return nil, err
		}
		return &FeedSyncResult{JobID: jobID}, nil
	}

	var spec *episodespec.Spec
	if episodesRaw != "" {
		parsed, err := episodespec.Parse(episodesRaw)
		if err != nil {
			return nil, fmt.Errorf("sync feed: %w: %w", ErrInvalidEpisodesSpec, err)
		}
		spec = parsed
	}

	feed, err := s.Store(ctx).Feeds().Get(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("feed not found: %w", err)
	}

	col, err := s.lookupOrEnsureFeedCollection(ctx, id, opts.DryRun)
	if err != nil {
		return nil, fmt.Errorf("sync feed: %w", err)
	}
	profileID := ""
	if col != nil {
		profileID = col.ProfileID
	}

	resolved, err := youtube.ResolveFeedURL(ctx, feed.URL)
	if err != nil {
		return nil, fmt.Errorf("sync feed: %w", err)
	}

	selected, err := s.selectFeedCandidates(ctx, resolved, feed.URL, profileID, spec, opts.MaxDateLookups)
	if err != nil {
		return nil, fmt.Errorf("sync feed: %w", err)
	}

	res := &FeedSyncResult{
		DryRun:                opts.DryRun,
		EpisodesSpec:          episodesRaw,
		Matched:               selected.episodeMatches(),
		TotalCandidates:       selected.totalCandidates,
		DateLookups:           selected.dateLookups,
		DateLookupCapped:      selected.dateLookupCapped,
		TranscriptUnavailable: selected.transcriptUnavailable,
		Note:                  selected.note,
	}
	if opts.DryRun {
		return res, nil
	}

	summary, err := s.enqueueSelectiveCandidates(ctx, feed, col, selected.matched)
	if err != nil {
		return nil, fmt.Errorf("sync feed: %w", err)
	}
	res.Enqueued = summary.Enqueued
	res.Deduplicated = summary.Deduplicated
	res.JobIDs = summary.JobIDs
	return res, nil
}

func (s *Service) lookupOrEnsureFeedCollection(ctx context.Context, feedID string, dryRun bool) (*storage.Collection, error) {
	if !dryRun {
		return s.EnsureFeedCollection(ctx, feedID)
	}
	col, err := s.Store(ctx).Collections().GetByFeed(ctx, feedID)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, nil
	}
	return col, err
}

func (s *Service) selectFeedCandidates(
	ctx context.Context,
	resolved youtube.ResolvedFeed,
	feedURL, profileID string,
	spec *episodespec.Spec,
	maxDateLookups int,
) (selectedFeedCandidates, error) {
	now := time.Now().UTC()
	var (
		cands            []selectiveCandidate
		title            string
		dateLookups      int
		dateLookupCapped bool
		err              error
	)

	if resolved.IsYouTube {
		cands, title, dateLookups, dateLookupCapped, err = s.fetchYouTubeCandidates(ctx, resolved, spec, maxDateLookups, now)
	} else {
		cands, title, err = s.fetchStandardFeedCandidates(ctx, feedURL)
	}
	if err != nil {
		return selectedFeedCandidates{}, err
	}

	s.enrichCandidatesFromStore(ctx, cands, profileID)

	out := selectedFeedCandidates{
		title:            title,
		totalCandidates:  len(cands),
		dateLookups:      dateLookups,
		dateLookupCapped: dateLookupCapped,
	}
	if spec == nil {
		out.matched = cands
		return out, nil
	}

	epCands := make([]episodespec.Candidate, len(cands))
	for i := range cands {
		epCands[i] = cands[i].ep
		epCands[i].Index = i + 1
	}
	filtered := spec.Filter(epCands, now)
	matched := make([]selectiveCandidate, 0, len(filtered.Matched))
	for _, m := range filtered.Matched {
		idx := m.Index - 1
		if idx >= 0 && idx < len(cands) {
			matched = append(matched, cands[idx])
		}
	}
	out.matched = matched
	out.transcriptUnavailable = filtered.TranscriptUnavailable
	if filtered.TranscriptUnavailable {
		out.note = transcriptUnavailableNotice
	}
	return out, nil
}

func (s *Service) fetchYouTubeCandidates(
	ctx context.Context,
	resolved youtube.ResolvedFeed,
	spec *episodespec.Spec,
	maxDateLookups int,
	now time.Time,
) ([]selectiveCandidate, string, int, bool, error) {
	limit := defaultDryRunYouTubeScanLimit
	if spec != nil {
		limit = spec.SuggestedFetchLimit(defaultSelectiveYouTubeScanLimit)
	}
	listing, err := youtube.ListBackfill(ctx, resolved.SourceURL, limit)
	if err != nil {
		return nil, "", 0, false, err
	}

	items := listing.Items
	var dateLookups int
	var dateLookupCapped bool
	if spec != nil && spec.NeedsDates() {
		dateRes, derr := youtube.PopulateUploadDates(ctx, items, youtube.DateLookupOptions{
			MaxLookups:      maxDateLookups,
			EarlyStopBefore: spec.EarliestDateBound(now),
		})
		if derr != nil {
			return nil, "", 0, false, derr
		}
		items = dateRes.Items
		dateLookups = dateRes.DateLookups
		dateLookupCapped = dateRes.DateLookupCapped
	}

	cands := make([]selectiveCandidate, 0, len(items))
	for i, it := range items {
		cands = append(cands, selectiveCandidate{
			ep: episodespec.Candidate{
				Index:     i + 1,
				GUID:      it.GUID,
				SourceKey: it.SourceKey,
				VideoID:   it.VideoID,
				Title:     it.Title,
				Link:      it.Link,
				Published: it.Published,
			},
			feedURL:   resolved.FeedURL,
			channelID: it.ChannelID,
			duration:  it.Duration,
			thumbnail: it.Thumbnail,
			isYouTube: true,
		})
	}
	return cands, listing.Title, dateLookups, dateLookupCapped, nil
}

func (s *Service) fetchStandardFeedCandidates(ctx context.Context, feedURL string) ([]selectiveCandidate, string, error) {
	feedTitle, feedLang, rawItems, err := s.fetchAndParseFeedItems(ctx, feedURL)
	if err != nil {
		return nil, "", err
	}

	cands := make([]selectiveCandidate, 0, len(rawItems))
	for i, item := range rawItems {
		cands = append(cands, candidateFromFeedItemMap(i+1, feedURL, feedLang, item))
	}
	return cands, feedTitle, nil
}

func (s *Service) fetchAndParseFeedItems(ctx context.Context, feedURL string) (string, string, []map[string]any, error) {
	fetcher := s.resolveFeedFetcherStep()
	draft := &storage.KnowledgeObject{
		Source:   feedURL,
		Metadata: map[string]any{},
	}
	fetched, err := fetcher.Run(ctx, draft)
	if err != nil {
		return "", "", nil, err
	}
	if notMod, _ := fetched.Metadata["not_modified"].(bool); notMod {
		return "", "", nil, nil
	}
	if gone, _ := fetched.Metadata["feed_gone"].(bool); gone {
		return "", "", nil, fmt.Errorf("feed %q is gone or not found: %w", feedURL, storage.ErrNotFound)
	}
	parsed, err := pipesteps.NewFeedParser().Run(ctx, fetched)
	if err != nil {
		return "", "", nil, err
	}
	title, _ := parsed.Metadata["feed_title"].(string)
	lang, _ := parsed.Metadata["feed_language"].(string)
	items, _ := parsed.Metadata["feed_items"].([]map[string]any)
	return title, lang, items, nil
}

func (s *Service) resolveFeedFetcherStep() pipeline.PipelineStep {
	if s.Pipes != nil {
		if p, err := s.Pipes.Get("feed.sync"); err == nil && p != nil {
			for _, st := range p.Steps {
				if st.Name() == "feed_fetcher" {
					return st
				}
			}
		}
	}
	return pipesteps.NewFeedFetcher(pipesteps.WithFeedFetchGuard(config.FetchGuard(&s.Cfg)))
}

func candidateFromFeedItemMap(index int, feedURL, feedLang string, item map[string]any) selectiveCandidate {
	guid := strMapVal(item, "guid")
	title := strMapVal(item, "title")
	link := strMapVal(item, "link")
	published := strMapVal(item, "published")
	desc := firstNonEmptyString(strMapVal(item, "show_notes"), strMapVal(item, "description"), strMapVal(item, "content"))
	encURL := strMapVal(item, "enclosure_url")
	encType := strMapVal(item, "enclosure_type")
	videoID := strMapVal(item, "video_id")
	channelID := strMapVal(item, "channel_id")
	thumbnail := strMapVal(item, "thumbnail")

	sourceKey := strMapVal(item, "source_key")
	isYT := videoID != "" || strings.HasPrefix(guid, youtube.VideoGUIDPrefix)
	if sourceKey == "" {
		if isYT {
			if videoID != "" {
				sourceKey = youtube.VideoSourceKey(videoID)
			} else {
				sourceKey = youtube.VideoSourceKey(guid)
			}
		} else {
			sourceKey = pipesteps.RSSSourceKey(feedURL, guid)
		}
	}
	if videoID == "" && isYT {
		videoID = youtube.ExtractVideoID(firstNonEmptyString(guid, sourceKey))
	}

	return selectiveCandidate{
		ep: episodespec.Candidate{
			Index:       index,
			GUID:        guid,
			SourceKey:   sourceKey,
			VideoID:     videoID,
			Title:       title,
			Description: desc,
			Link:        link,
			Published:   published,
			Raw:         item,
		},
		feedURL:       feedURL,
		feedLanguage:  feedLang,
		enclosureURL:  encURL,
		enclosureType: encType,
		channelID:     channelID,
		thumbnail:     thumbnail,
		isYouTube:     isYT,
		isAudio:       pipesteps.IsAudioEnclosure(encURL, encType),
	}
}
