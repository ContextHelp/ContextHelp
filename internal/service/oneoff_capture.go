package service

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	pipesteps "github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/youtube"
)

const analyzeContentTypeURL = "url"

type oneOffCaptureInfo struct {
	isYouTube  bool
	videoID    string
	isAudio    bool
	collection *storage.Collection
}

func (s *Service) normalizeOneOffCapture(
	ctx context.Context,
	req AnalyzeRequest,
	detectedType, jobSource string,
) (AnalyzeRequest, string, oneOffCaptureInfo, error) {
	var info oneOffCaptureInfo

	if detectedType == analyzeContentTypeURL && isHTTPURL(jobSource) && req.Pipeline != "feed.sync" {
		req, jobSource, info = s.normalizeEpisodeURL(ctx, req, jobSource)
	}

	if colRef := strings.TrimSpace(req.Collection); colRef != "" {
		col, err := s.ResolveCollection(ctx, colRef, req.Profile)
		if err != nil {
			return req, jobSource, info, err
		}
		info.collection = col
		if req.Profile == "" && col.ProfileID != "" {
			req.Profile = col.ProfileID
		}
	}

	return req, jobSource, info, nil
}

func (s *Service) normalizeEpisodeURL(ctx context.Context, req AnalyzeRequest, jobSource string) (AnalyzeRequest, string, oneOffCaptureInfo) {
	var info oneOffCaptureInfo

	if videoID, ok := youtube.ParseVideoURL(jobSource); ok {
		info.isYouTube = true
		info.videoID = videoID
		if strings.TrimSpace(req.SourceKey) == "" {
			req.SourceKey = youtube.VideoSourceKey(videoID)
		}
		if !req.Raw {
			canonical := youtube.WatchURL(videoID)
			req.Content = canonical
			jobSource = canonical
		}
		return req, jobSource, info
	}

	isAudio := pipesteps.IsAudioEnclosure(jobSource, "")
	if strings.TrimSpace(req.SourceKey) == "" {
		if match := s.matchSubscribedFeedEpisode(ctx, jobSource, isAudio); match.sourceKey != "" {
			req.SourceKey = match.sourceKey
			if match.isAudio {
				isAudio = true
				if match.enclosureURL != "" && match.enclosureURL != jobSource {
					data := make(map[string]any, len(req.Data)+1)
					maps.Copy(data, req.Data)
					data["enclosure_url"] = match.enclosureURL
					req.Data = data
				}
			}
		} else if isAudio {
			req.SourceKey = pipesteps.RSSURLSourceKey(jobSource)
		}
	}
	info.isAudio = isAudio
	return req, jobSource, info
}

type matchedFeedEpisode struct {
	sourceKey    string
	enclosureURL string
	isAudio      bool
}

// matchSubscribedFeedEpisode checks whether targetURL matches an item
// enclosure or link in any active non-YouTube subscribed feed, returning its
// canonical rss:<hash(feed_url+"\n"+guid)> source_key when matched.
func (s *Service) matchSubscribedFeedEpisode(ctx context.Context, targetURL string, isAudio bool) matchedFeedEpisode {
	if s.store == nil {
		return matchedFeedEpisode{}
	}
	feeds, err := s.Store(ctx).Feeds().List(ctx, storage.FeedFilter{Status: storage.FeedStatusActive})
	if err != nil || len(feeds) == 0 {
		return matchedFeedEpisode{}
	}
	target := strings.TrimSpace(targetURL)
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	for _, f := range feeds {
		if f == nil || storage.MediumForFeedURL(f.URL) == storage.MediumYouTube {
			continue
		}
		_, _, items, ferr := s.fetchAndParseFeedItems(probeCtx, f.URL)
		if ferr != nil {
			continue
		}
		for _, item := range items {
			encURL := strMapVal(item, "enclosure_url")
			link := strMapVal(item, "link")
			if encURL == target || link == target {
				guid := strMapVal(item, "guid")
				if key := pipesteps.RSSSourceKey(f.URL, guid); key != "" {
					encType := strMapVal(item, "enclosure_type")
					return matchedFeedEpisode{
						sourceKey:    key,
						enclosureURL: encURL,
						isAudio:      pipesteps.IsAudioEnclosure(encURL, encType) || isAudio,
					}
				}
			}
		}
	}
	return matchedFeedEpisode{}
}

// tryReuseForCollection checks if a keyed capture targeting a collection
// already exists in the profile. When found, it links the existing object into
// the collection without enqueueing any download or transcription job.
func (s *Service) tryReuseForCollection(ctx context.Context, req AnalyzeRequest, info oneOffCaptureInfo) (string, bool, error) {
	if info.collection == nil || strings.TrimSpace(req.SourceKey) == "" || req.Force || req.Raw || s.store == nil {
		return "", false, nil
	}
	existing, err := s.Store(ctx).Objects().GetBySourceKey(ctx, req.SourceKey, req.Profile)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("analyze: lookup existing episode %q: %w", req.SourceKey, err)
	}
	if existing == nil {
		return "", false, nil
	}
	if err := s.linkExistingToCollection(ctx, info.collection, existing.ID, req.SourceKey); err != nil {
		return "", false, fmt.Errorf("analyze: %w", err)
	}
	return existing.ID, true, nil
}

func (s *Service) linkExistingToCollection(ctx context.Context, col *storage.Collection, objectID, sourceKey string) error {
	if col == nil || objectID == "" {
		return nil
	}
	hasHome, err := s.objectHasHomeCollection(ctx, objectID, col.ID)
	if err != nil {
		return fmt.Errorf("check home collection for %s: %w", objectID, err)
	}
	itemKey := firstNonEmptyString(sourceKey, objectID)
	_, err = s.Store(ctx).Collections().AddItem(ctx, &storage.CollectionItem{
		CollectionID: col.ID,
		ObjectID:     objectID,
		ItemKey:      itemKey,
		Home:         !hasHome,
	})
	if err != nil {
		return fmt.Errorf("link %s to collection %s: %w", objectID, col.ID, err)
	}
	return nil
}

func attachCollectionToSubmission(req *AnalyzeRequest, info oneOffCaptureInfo) {
	if info.collection == nil {
		return
	}
	data := make(map[string]any, len(req.Data)+1)
	maps.Copy(data, req.Data)

	colMap := map[string]any{
		storageutil.CollectionIDKey:   info.collection.ID,
		storageutil.CollectionHomeKey: true,
	}
	if sk := strings.TrimSpace(req.SourceKey); sk != "" {
		colMap[storageutil.CollectionItemKey] = sk
	}
	if lang := strings.TrimSpace(info.collection.Settings.Language); lang != "" {
		colMap[storageutil.CollectionLanguageKey] = lang
	}
	if pipe := strings.TrimSpace(info.collection.Settings.Pipeline); pipe != "" {
		colMap[storageutil.CollectionPipelineKey] = pipe
	}
	data[storageutil.CollectionDataKey] = colMap
	req.Data = data
}

func (s *Service) resolveOneOffPipeline(ctx context.Context, info oneOffCaptureInfo) string {
	if info.collection != nil && strings.TrimSpace(info.collection.Settings.Pipeline) != "" {
		return strings.TrimSpace(info.collection.Settings.Pipeline)
	}
	if info.isYouTube {
		if s.pipelineExists(ctx, youtubeCaptionsPipe) {
			return youtubeCaptionsPipe
		}
		if _, known := pipeline.UnavailableReason(s.Pipes, youtubeCaptionsPipe); known {
			return youtubeCaptionsPipe
		}
	}
	if info.isAudio {
		if s.pipelineExists(ctx, podcastLocalPipeline) {
			return podcastLocalPipeline
		}
		if _, known := pipeline.UnavailableReason(s.Pipes, podcastLocalPipeline); known {
			return podcastLocalPipeline
		}
	}
	return ""
}
