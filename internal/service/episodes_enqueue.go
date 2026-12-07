package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	kitbus "hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	pipesteps "github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/youtube"
)

func (s *Service) enrichCandidatesFromStore(ctx context.Context, cands []selectiveCandidate, profileID string) {
	if s.store == nil || len(cands) == 0 {
		return
	}
	objs := s.Store(ctx).Objects()
	for i := range cands {
		existing := s.findExistingCandidateObject(ctx, objs, cands[i], profileID)
		if existing == nil {
			continue
		}
		cands[i].alreadyStored = true
		if txt := extractStoredTranscript(existing); txt != "" {
			cands[i].ep.Transcript = txt
			cands[i].ep.HasStoredTranscript = true
		}
	}
}

func (s *Service) findExistingCandidateObject(ctx context.Context, objs storage.ObjectStore, c selectiveCandidate, profileID string) *storage.KnowledgeObject {
	for _, key := range candidateLookupKeys(c) {
		existing, err := objs.GetBySourceKey(ctx, key, profileID)
		if err == nil && existing != nil {
			return existing
		}
	}
	return nil
}

func candidateLookupKeys(c selectiveCandidate) []string {
	var keys []string
	add := func(k string) {
		k = strings.TrimSpace(k)
		if k == "" {
			return
		}
		for _, prev := range keys {
			if prev == k {
				return
			}
		}
		keys = append(keys, k)
	}
	add(c.ep.SourceKey)
	if !c.isYouTube {
		add(pipesteps.RSSURLSourceKey(c.enclosureURL))
		add(pipesteps.RSSURLSourceKey(c.ep.Link))
	}
	return keys
}

func extractStoredTranscript(obj *storage.KnowledgeObject) string {
	if obj == nil {
		return ""
	}
	if status, _ := obj.Metadata[pipesteps.MetaTranscriptStatus].(string); status == pipesteps.TranscriptStatusNoTranscript {
		return ""
	}
	var parts []string
	if raw := strings.TrimSpace(obj.RawContent); raw != "" {
		parts = append(parts, raw)
	}
	for _, sec := range obj.Sections {
		if c := strings.TrimSpace(sec.Content); c != "" {
			parts = append(parts, c)
		}
	}
	if obj.Graph != nil {
		for _, n := range obj.Graph.Nodes {
			if c := strings.TrimSpace(n.Content); c != "" {
				parts = append(parts, c)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func (s *Service) enqueueSelectiveCandidates(
	ctx context.Context,
	feed *storage.Feed,
	col *storage.Collection,
	cands []selectiveCandidate,
) (*FeedBackfillSummary, error) {
	summary := &FeedBackfillSummary{Total: len(cands)}
	if len(cands) == 0 {
		return summary, nil
	}

	seen := make(map[string]bool, len(cands))
	now := time.Now().Truncate(time.Second)

	for _, c := range cands {
		dedupKey := firstNonEmptyString(c.ep.GUID, c.ep.SourceKey, c.ep.Link)
		if dedupKey != "" {
			if seen[dedupKey] {
				summary.Deduplicated++
				continue
			}
			seen[dedupKey] = true
		}

		deduped, err := s.dedupSelectiveCandidate(ctx, feed.ID, col, c)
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

		pipe := s.selectiveCandidatePipeline(ctx, col, c)
		job := buildSelectiveItemJob(feed, col, c, pipe, now)
		if err := s.Queue.Enqueue(ctx, job); err != nil {
			return nil, fmt.Errorf("enqueue selective episode %q: %w", dedupKey, err)
		}
		if s.Bus != nil {
			_ = s.Bus.Publish(ctx, kitbus.NewEvent(events.TopicJobEnqueued, sourceFeedBackfillJobs, job))
		}
		summary.Enqueued++
		summary.JobIDs = append(summary.JobIDs, job.ID)
	}
	return summary, nil
}

func (s *Service) dedupSelectiveCandidate(ctx context.Context, feedID string, col *storage.Collection, c selectiveCandidate) (bool, error) {
	st := s.Store(ctx)
	if c.ep.GUID != "" {
		exists, err := st.FeedItems().ExistsByGUID(ctx, feedID, c.ep.GUID)
		if err != nil {
			return false, fmt.Errorf("check feed item %q: %w", c.ep.GUID, err)
		}
		if exists {
			return true, nil
		}
	}

	profileID := ""
	collectionID := ""
	if col != nil {
		profileID = col.ProfileID
		collectionID = col.ID
	}
	existing := s.findExistingCandidateObject(ctx, st.Objects(), c, profileID)
	if existing == nil {
		return false, nil
	}

	backfillItem := youtube.BackfillItem{
		GUID:      c.ep.GUID,
		SourceKey: c.ep.SourceKey,
		Link:      c.ep.Link,
	}
	if err := s.linkBackfillExisting(ctx, feedID, collectionID, backfillItem, existing.ID); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Service) selectiveCandidatePipeline(ctx context.Context, col *storage.Collection, c selectiveCandidate) string {
	if col != nil && col.Settings.Pipeline != "" {
		return col.Settings.Pipeline
	}
	if c.isAudio {
		if s.pipelineExists(ctx, podcastLocalPipeline) {
			return podcastLocalPipeline
		}
		if _, known := pipeline.UnavailableReason(s.Pipes, podcastLocalPipeline); known {
			return podcastLocalPipeline
		}
	}
	if c.isYouTube {
		return s.backfillItemPipeline(ctx, col)
	}
	if strings.TrimSpace(c.ep.Description) != "" {
		if s.pipelineExists(ctx, textLongPipeline) {
			return textLongPipeline
		}
		if s.pipelineExists(ctx, textShortPipeline) {
			return textShortPipeline
		}
	}
	return defaultBackfillPipe
}

func buildSelectiveItemJob(
	feed *storage.Feed,
	col *storage.Collection,
	c selectiveCandidate,
	pipe string,
	now time.Time,
) *storage.Job {
	itemKey := firstNonEmptyString(c.ep.GUID, c.ep.SourceKey)
	colMap := map[string]any{
		storageutil.CollectionIDKey:     col.ID,
		storageutil.CollectionFeedIDKey: feed.ID,
		storageutil.CollectionItemKey:   itemKey,
		storageutil.CollectionHomeKey:   true,
	}
	lang := col.Settings.Language
	if lang == "" && (c.isAudio || c.isYouTube) {
		lang = c.feedLanguage
	}
	if lang != "" {
		colMap[storageutil.CollectionLanguageKey] = lang
	}

	fiMap := map[string]any{
		"feed_id":  feed.ID,
		"feed_url": feed.URL,
		"guid":     c.ep.GUID,
		"link":     c.ep.Link,
		"title":    c.ep.Title,
	}
	setMapIfNotEmpty(fiMap, "video_id", c.ep.VideoID)
	setMapIfNotEmpty(fiMap, "channel_id", c.channelID)
	setMapIfNotEmpty(fiMap, "published", c.ep.Published)
	setMapIfNotEmpty(fiMap, "thumbnail", c.thumbnail)
	setMapIfNotEmpty(fiMap, "enclosure_url", c.enclosureURL)
	setMapIfNotEmpty(fiMap, "enclosure_type", c.enclosureType)
	setMapIfNotEmpty(fiMap, "show_notes", c.ep.Description)
	if c.duration > 0 {
		fiMap["duration"] = c.duration
	}

	payloadStr := c.ep.Link
	sourceStr := firstNonEmptyString(c.ep.Link, c.enclosureURL, c.ep.GUID)
	switch {
	case c.isAudio:
		payloadStr = c.enclosureURL
	case c.isYouTube:
		payloadStr = c.ep.Link
	case strings.TrimSpace(c.ep.Description) != "":
		payloadStr = c.ep.Description
	}

	payload, encoding := jobs.Payload(payloadStr)
	return &storage.Job{
		ID:              uuid.New().String(),
		Type:            "ingest:feed_item",
		Status:          storage.JobPending,
		Payload:         payload,
		PayloadEncoding: encoding,
		Pipeline:        pipe,
		Source:          sourceStr,
		MaxRetries:      3,
		CreatedAt:       now,
		UpdatedAt:       now,
		UserProfile:     col.ProfileID,
		UserSourceKey:   c.ep.SourceKey,
		UserData: map[string]any{
			storageutil.CollectionDataKey: colMap,
			storageutil.FeedItemDataKey:   fiMap,
		},
	}
}

func strMapVal(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, _ := m[key].(string)
	return strings.TrimSpace(v)
}

func firstNonEmptyString(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func setMapIfNotEmpty(m map[string]any, key, val string) {
	if s := strings.TrimSpace(val); s != "" {
		m[key] = s
	}
}
