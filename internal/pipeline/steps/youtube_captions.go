package steps

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/subtitle"
	"github.com/ideacrafterslabs/ctxt/internal/youtube"
)

const (
	// MetaTranscriptStatus records transcript availability on spoken media objects.
	MetaTranscriptStatus = "transcript_status"
	// MetaTranscriptReason explains why a transcript is unavailable (e.g. "no_captions").
	MetaTranscriptReason = "transcript_reason"
	// TranscriptStatusAvailable marks an episode with an imported transcript.
	TranscriptStatusAvailable = "available"
	// TranscriptStatusNoTranscript marks an episode persisted without a transcript.
	TranscriptStatusNoTranscript = "no_transcript"
	// TranscriptReasonNoCaptions marks a YouTube video with zero eligible caption tracks.
	TranscriptReasonNoCaptions = "no_captions"
	// metaNoTranscript is the boolean metadata flag set when no transcript is available.
	metaNoTranscript = "no_transcript"
)

// YouTubeCaptions fetches WebVTT captions for a YouTube video via yt-dlp
// (--skip-download; media is never downloaded) and imports them through the
// shared sidecar subtitle importer into timed transcript nodes, flat sections,
// and a rune-offset segment map. Caption-less videos are kept with visible
// no_transcript / no_captions state rather than skipped or failed.
type YouTubeCaptions struct {
	pipeline.BaseContract
	runner providers.CommandRunner
}

// YouTubeCaptionsOption configures a YouTubeCaptions step.
type YouTubeCaptionsOption func(*YouTubeCaptions)

// WithYouTubeCommandRunner overrides the subprocess runner used by the step
// (intended for deterministic hermetic tests).
func WithYouTubeCommandRunner(r providers.CommandRunner) YouTubeCaptionsOption {
	return func(y *YouTubeCaptions) { y.runner = r }
}

// NewYouTubeCaptions constructs a YouTubeCaptions step.
func NewYouTubeCaptions(opts ...YouTubeCaptionsOption) *YouTubeCaptions {
	s := &YouTubeCaptions{
		BaseContract: pipeline.NewBaseContract(pipeline.StepContract{
			Requires:  []string{},
			Produces:  []string{"RawContent", "Sections", "Metadata", "Graph"},
			Resources: []string{pipeline.ResourceNetwork},
			Version:   1,
		}),
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func (s *YouTubeCaptions) Name() string { return "youtube_captions" }

func (s *YouTubeCaptions) Run(ctx context.Context, draft *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	if s.runner != nil {
		ctx = providers.WithCommandRunner(ctx, s.runner)
	}
	if draft.Metadata == nil {
		draft.Metadata = make(map[string]any)
	}

	preserveYouTubeMetadata(draft.Metadata)

	videoURL := youtubeURLFromDraft(draft)
	if videoURL == "" {
		return nil, pipeline.Permanent(errors.New("youtube_captions: no YouTube video URL or video_id on draft"))
	}

	preferredLang := transcriptionLanguageHint(draft.Metadata)
	res, err := youtube.FetchCaptions(ctx, videoURL, preferredLang)
	if err != nil {
		return nil, wrapYouTubeCaptionError(err)
	}

	mergeYouTubeVideoInfo(draft.Metadata, res.Info, videoURL)
	providers.ReportFetched(ctx, pipeline.FetchHost(videoURL))

	if !res.HasCaptions || len(res.VTTBytes) == 0 {
		markNoCaptions(draft)
		return draft, nil
	}

	imp, err := ImportSubtitles(draft, res.VTTBytes, subtitle.VTT)
	if err != nil {
		if errors.Is(err, ErrNoUsableCue) {
			markNoCaptions(draft)
			return draft, nil
		}
		return nil, pipeline.Permanent(fmt.Errorf("youtube_captions: parse WebVTT: %w", err))
	}
	if len(imp.Segments) == 0 {
		markNoCaptions(draft)
		return draft, nil
	}

	applySubtitleImport(draft, imp, subtitle.VTT)
	draft.Metadata[MetaTranscriptStatus] = TranscriptStatusAvailable
	delete(draft.Metadata, MetaTranscriptReason)
	delete(draft.Metadata, metaNoTranscript)
	draft.Metadata["caption_track_lang"] = res.Track.Lang
	draft.Metadata["caption_track_kind"] = string(res.Track.Kind)
	draft.Metadata["caption_source"] = "youtube"
	return draft, nil
}

func wrapYouTubeCaptionError(err error) error {
	wrapped := fmt.Errorf("youtube_captions: %w", err)
	if errors.Is(err, youtube.ErrYTDLPNotInstalled) ||
		errors.Is(err, youtube.ErrYTDLPOutdated) ||
		errors.Is(err, youtube.ErrNotFound) ||
		errors.Is(err, youtube.ErrAuthRequired) {
		return pipeline.Permanent(wrapped)
	}
	return wrapped
}

func markNoCaptions(draft *storage.KnowledgeObject) {
	draft.RawContent = ""
	draft.Sections = nil
	if draft.Metadata == nil {
		draft.Metadata = make(map[string]any)
	}
	draft.Metadata[MetaTranscriptStatus] = TranscriptStatusNoTranscript
	draft.Metadata[MetaTranscriptReason] = TranscriptReasonNoCaptions
	draft.Metadata[metaNoTranscript] = true
	delete(draft.Metadata, MetaTranscriptSegments)
}

func isNoTranscriptDraft(draft *storage.KnowledgeObject) bool {
	if draft == nil || draft.Metadata == nil {
		return false
	}
	status, _ := draft.Metadata[MetaTranscriptStatus].(string)
	return status == TranscriptStatusNoTranscript && strings.TrimSpace(draft.RawContent) == ""
}

// hasNoTranscript reports whether draft is explicitly marked as lacking a
// transcript (for example a caption-less YouTube episode). Knowledge steps use
// it to avoid inventing language, entities, or claims or calling an LLM.
func hasNoTranscript(draft *storage.KnowledgeObject) bool {
	if draft == nil || draft.Metadata == nil {
		return false
	}
	if v, ok := draft.Metadata[metaNoTranscript].(bool); ok && v {
		return true
	}
	status, _ := draft.Metadata[MetaTranscriptStatus].(string)
	return status == TranscriptStatusNoTranscript
}

// youtubeURLFromDraft resolves the YouTube video URL to fetch captions for.
func youtubeURLFromDraft(draft *storage.KnowledgeObject) string {
	if u := youtubeURLFromMetadata(draft.Metadata); u != "" {
		return u
	}
	if isHTTPURL(draft.RawContent) {
		return strings.TrimSpace(draft.RawContent)
	}
	if isHTTPURL(draft.Source) {
		return strings.TrimSpace(draft.Source)
	}
	if vid := youtubeVideoIDFromDraft(draft.Metadata, draft.SourceKey); vid != "" {
		return youtube.WatchURL(vid)
	}
	return ""
}

func youtubeURLFromMetadata(md map[string]any) string {
	if md == nil {
		return ""
	}
	for _, k := range []string{"video_url", "url", "link"} {
		if u, _ := md[k].(string); isHTTPURL(u) {
			return strings.TrimSpace(u)
		}
	}
	data, _ := md[storageutil.MetadataDataKey].(map[string]any)
	if data == nil {
		return ""
	}
	fi, _ := data[storageutil.FeedItemDataKey].(map[string]any)
	for _, src := range []map[string]any{fi, data} {
		if src == nil {
			continue
		}
		for _, k := range []string{"link", "url", "video_url"} {
			if u, _ := src[k].(string); isHTTPURL(u) {
				return strings.TrimSpace(u)
			}
		}
	}
	return ""
}

func youtubeVideoIDFromDraft(md map[string]any, sourceKey string) string {
	if md != nil {
		if v, _ := md["video_id"].(string); strings.TrimSpace(v) != "" {
			return youtube.ExtractVideoID(v)
		}
		if data, _ := md[storageutil.MetadataDataKey].(map[string]any); data != nil {
			if fi, _ := data[storageutil.FeedItemDataKey].(map[string]any); fi != nil {
				if v, _ := fi["video_id"].(string); strings.TrimSpace(v) != "" {
					return youtube.ExtractVideoID(v)
				}
			}
		}
	}
	if strings.HasPrefix(strings.TrimSpace(sourceKey), youtube.VideoSourceKeyPrefix) {
		return youtube.ExtractVideoID(sourceKey)
	}
	return ""
}

// preserveYouTubeMetadata copies feed-supplied YouTube metadata from
// Metadata["data"]["feed_item"] onto top-level episode metadata without
// touching RawContent or TextContent.
func preserveYouTubeMetadata(md map[string]any) {
	data, _ := md[storageutil.MetadataDataKey].(map[string]any)
	if data == nil {
		return
	}
	fi, _ := data[storageutil.FeedItemDataKey].(map[string]any)
	for _, key := range []string{"title", "video_id", "channel_id", "thumbnail", "show_notes", "description", "published"} {
		copyMetaString(md, key, fi, data)
	}
	if _, ok := md["duration"]; !ok && fi != nil {
		if d, ok := fi["duration"]; ok {
			md["duration"] = d
		}
	}
	syncDescriptionAndShowNotes(md)
}

func mergeYouTubeVideoInfo(md map[string]any, info youtube.VideoCaptionInfo, fallbackURL string) {
	setMetaIfBlank(md, "title", info.Title)
	setMetaIfBlank(md, "video_id", youtube.ExtractVideoID(info.ID))
	setMetaIfBlank(md, "channel_id", info.ChannelID)
	setMetaIfBlank(md, "channel", info.CanonicalChannel())
	setMetaIfBlank(md, "thumbnail", info.BestThumbnail())
	setMetaIfBlank(md, "description", info.Description)
	setMetaIfBlank(md, "show_notes", info.Description)
	setMetaIfBlank(md, "published", info.Published())
	setMetaIfBlank(md, "video_language", info.Language)

	canonURL := info.CanonicalURL()
	if canonURL == "" {
		canonURL = strings.TrimSpace(fallbackURL)
	}
	setMetaIfBlank(md, "url", canonURL)

	if _, ok := md["duration"]; !ok {
		if secs := info.DurationSeconds(); secs > 0 {
			md["duration"] = secs
		}
	}
	syncDescriptionAndShowNotes(md)
}

func copyMetaString(dst map[string]any, key string, sources ...map[string]any) {
	if existing, _ := dst[key].(string); strings.TrimSpace(existing) != "" {
		return
	}
	for _, src := range sources {
		if src == nil {
			continue
		}
		if v, _ := src[key].(string); strings.TrimSpace(v) != "" {
			dst[key] = v
			return
		}
	}
}

func setMetaIfBlank(md map[string]any, key, val string) {
	val = strings.TrimSpace(val)
	if val == "" {
		return
	}
	if existing, _ := md[key].(string); strings.TrimSpace(existing) != "" {
		return
	}
	md[key] = val
}

func syncDescriptionAndShowNotes(md map[string]any) {
	if sn, _ := md["show_notes"].(string); strings.TrimSpace(sn) != "" {
		setMetaIfBlank(md, "description", sn)
	} else if desc, _ := md["description"].(string); strings.TrimSpace(desc) != "" {
		setMetaIfBlank(md, "show_notes", desc)
	}
}
