package youtube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/providers"
)

// TrackKind distinguishes publisher-uploaded manual subtitles from YouTube's
// original-language automatic captions.
type TrackKind string

const (
	// TrackManual identifies publisher-uploaded captions from yt-dlp "subtitles".
	TrackManual TrackKind = "manual"
	// TrackAutomatic identifies original-language ASR captions from yt-dlp "automatic_captions".
	TrackAutomatic TrackKind = "automatic"

	vttExt      = "vtt"
	liveChatKey = "live_chat"
	origSuffix  = "-orig"
	defaultLang = "en"
)

// SubtitleFormat describes one downloadable caption format entry in yt-dlp JSON.
type SubtitleFormat struct {
	Ext  string `json:"ext"`
	URL  string `json:"url"`
	Name string `json:"name,omitempty"`
}

// VideoCaptionInfo holds the metadata-only fields returned by
// "yt-dlp --skip-download --no-playlist -J <videoURL>".
type VideoCaptionInfo struct {
	ID                string                      `json:"id"`
	Title             string                      `json:"title"`
	Description       string                      `json:"description"`
	ChannelID         string                      `json:"channel_id"`
	Channel           string                      `json:"channel"`
	Uploader          string                      `json:"uploader"`
	Language          string                      `json:"language"`
	Duration          *float64                    `json:"duration"`
	Timestamp         *int64                      `json:"timestamp"`
	UploadDate        string                      `json:"upload_date"`
	Thumbnail         string                      `json:"thumbnail"`
	Thumbnails        []ytdlpThumbnail            `json:"thumbnails"`
	WebpageURL        string                      `json:"webpage_url"`
	Subtitles         map[string][]SubtitleFormat `json:"subtitles"`
	AutomaticCaptions map[string][]SubtitleFormat `json:"automatic_captions"`
}

// Published formats Timestamp or UploadDate as RFC3339, or returns "" when both
// are absent. Dates are never fabricated.
func (v VideoCaptionInfo) Published() string {
	return formatFlatPublished(v.Timestamp, v.UploadDate)
}

// DurationSeconds returns the rounded positive video duration in seconds.
func (v VideoCaptionInfo) DurationSeconds() int64 {
	if v.Duration == nil || *v.Duration <= 0 {
		return 0
	}
	return int64(math.Round(*v.Duration))
}

// BestThumbnail returns the highest-resolution thumbnail URL available.
func (v VideoCaptionInfo) BestThumbnail() string {
	if best := pickThumbnailURL(v.Thumbnails); best != "" {
		return best
	}
	return strings.TrimSpace(v.Thumbnail)
}

// CanonicalChannel returns the channel display name when present.
func (v VideoCaptionInfo) CanonicalChannel() string {
	if c := strings.TrimSpace(v.Channel); c != "" {
		return c
	}
	return strings.TrimSpace(v.Uploader)
}

// CanonicalURL returns the canonical watch URL for the video when ID is known,
// falling back to WebpageURL.
func (v VideoCaptionInfo) CanonicalURL() string {
	if id := strings.TrimSpace(v.ID); id != "" {
		return WatchURL(id)
	}
	return strings.TrimSpace(v.WebpageURL)
}

// CaptionTrack identifies the selected WebVTT caption track to fetch.
type CaptionTrack struct {
	Lang string
	Kind TrackKind
}

// CaptionFetchResult bundles video metadata with the fetched WebVTT payload.
// When HasCaptions is false, the video exists but has zero eligible caption tracks.
type CaptionFetchResult struct {
	Info        VideoCaptionInfo
	Track       CaptionTrack
	HasCaptions bool
	VTTBytes    []byte
}

// SelectCaptionTrack chooses the single best eligible WebVTT caption track from
// info according to ADR-088 priority rules:
//  1. Publisher-uploaded tracks ("subtitles") beat automatic tracks for the same language.
//  2. Preferred language order: preferredLang (collection/feed setting) when set,
//     then the video's original language, then "en" only when the original
//     language is unset and manual "en" (or sole non-translated auto "en") exists.
//  3. Auto-translated tracks (format URL carries tlang= or automatic language
//     differs from the video's original language) are NEVER selected.
func SelectCaptionTrack(info VideoCaptionInfo, preferredLang string) (CaptionTrack, bool) {
	manual := eligibleManualTracks(info.Subtitles)
	origLang := effectiveOriginalLanguage(info)
	auto := eligibleAutoTracks(info.AutomaticCaptions, origLang)

	pref := strings.TrimSpace(preferredLang)
	if pref != "" {
		if track, ok := pickTrackForLang(manual, auto, pref); ok {
			return track, true
		}
	}
	if origLang != "" {
		if track, ok := pickTrackForLang(manual, auto, origLang); ok {
			return track, true
		}
		return CaptionTrack{}, false
	}

	// Original language is unset: fall back to "en" when manual "en" exists, or
	// when "en" is the sole non-auto-translated automatic track.
	if lang, ok := matchTrackKey(manual, defaultLang); ok {
		return CaptionTrack{Lang: lang, Kind: TrackManual}, true
	}
	if len(auto) == 1 {
		if lang, ok := matchTrackKey(auto, defaultLang); ok {
			return CaptionTrack{Lang: lang, Kind: TrackAutomatic}, true
		}
	}
	return CaptionTrack{}, false
}

func pickTrackForLang(manual, auto map[string][]SubtitleFormat, wantLang string) (CaptionTrack, bool) {
	if lang, ok := matchTrackKey(manual, wantLang); ok {
		return CaptionTrack{Lang: lang, Kind: TrackManual}, true
	}
	if lang, ok := matchTrackKey(auto, wantLang); ok {
		return CaptionTrack{Lang: lang, Kind: TrackAutomatic}, true
	}
	return CaptionTrack{}, false
}

func eligibleManualTracks(subs map[string][]SubtitleFormat) map[string][]SubtitleFormat {
	if len(subs) == 0 {
		return nil
	}
	out := make(map[string][]SubtitleFormat, len(subs))
	for k, fmts := range subs {
		if isIgnoredSubtitleKey(k) || !hasVTTFormat(fmts) {
			continue
		}
		out[k] = fmts
	}
	return out
}

func eligibleAutoTracks(auto map[string][]SubtitleFormat, origLang string) map[string][]SubtitleFormat {
	if len(auto) == 0 {
		return nil
	}
	_, origPrimary, _ := normalizeLangTag(origLang)
	out := make(map[string][]SubtitleFormat, len(auto))
	for k, fmts := range auto {
		if isIgnoredSubtitleKey(k) || !hasVTTFormat(fmts) || isAutoTranslated(fmts) {
			continue
		}
		if origPrimary != "" {
			_, primary, _ := normalizeLangTag(k)
			if primary != origPrimary {
				continue
			}
		}
		out[k] = fmts
	}
	return out
}

func effectiveOriginalLanguage(info VideoCaptionInfo) string {
	if lang := strings.TrimSpace(info.Language); lang != "" {
		return lang
	}
	keys := sortedMapKeys(info.AutomaticCaptions)
	for _, k := range keys {
		full, _, isOrig := normalizeLangTag(k)
		if !isOrig {
			continue
		}
		fmts := info.AutomaticCaptions[k]
		if hasVTTFormat(fmts) && !isAutoTranslated(fmts) {
			return full
		}
	}
	return ""
}

func isIgnoredSubtitleKey(key string) bool {
	trimmed := strings.TrimSpace(key)
	return trimmed == "" || strings.EqualFold(trimmed, liveChatKey)
}

func hasVTTFormat(fmts []SubtitleFormat) bool {
	if len(fmts) == 0 {
		return true
	}
	for _, f := range fmts {
		if f.Ext == "" || strings.EqualFold(strings.TrimSpace(f.Ext), vttExt) {
			return true
		}
	}
	return false
}

// isAutoTranslated reports whether a caption track's format URLs indicate
// YouTube auto-translation (a non-empty tlang query parameter).
func isAutoTranslated(fmts []SubtitleFormat) bool {
	vttFound := false
	for _, f := range fmts {
		if strings.EqualFold(strings.TrimSpace(f.Ext), vttExt) {
			vttFound = true
			if urlHasAutoTranslate(f.URL) {
				return true
			}
		}
	}
	if vttFound {
		return false
	}
	for _, f := range fmts {
		if urlHasAutoTranslate(f.URL) {
			return true
		}
	}
	return false
}

func urlHasAutoTranslate(rawURL string) bool {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return false
	}
	u, err := url.Parse(s)
	if err != nil {
		return strings.Contains(strings.ToLower(s), "tlang=")
	}
	for k, vals := range u.Query() {
		if strings.EqualFold(k, "tlang") && len(vals) > 0 && strings.TrimSpace(vals[0]) != "" {
			return true
		}
	}
	return false
}

// matchTrackKey finds the best deterministic key in tracks matching wantLang.
// Exact BCP-47 tag match wins over "-orig" match, which wins over primary
// subtag match (e.g. "fr" matches "fr-CA" / "fr-FR").
func matchTrackKey(tracks map[string][]SubtitleFormat, wantLang string) (string, bool) {
	if len(tracks) == 0 {
		return "", false
	}
	wantFull, wantPrimary, _ := normalizeLangTag(wantLang)
	if wantPrimary == "" {
		return "", false
	}

	keys := sortedMapKeys(tracks)
	var exactOrig, primaryMatch string
	for _, k := range keys {
		full, primary, isOrig := normalizeLangTag(k)
		if full == wantFull && !isOrig {
			return k, true
		}
		if full == wantFull && isOrig && exactOrig == "" {
			exactOrig = k
			continue
		}
		if primary == wantPrimary && primaryMatch == "" {
			primaryMatch = k
		}
	}
	if exactOrig != "" {
		return exactOrig, true
	}
	if primaryMatch != "" {
		return primaryMatch, true
	}
	return "", false
}

// normalizeLangTag lower-cases tag, converts underscores to hyphens, strips a
// trailing yt-dlp "-orig" marker, and returns both full normalized tag and
// primary language subtag.
func normalizeLangTag(raw string) (full, primary string, isOrig bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, "_", "-")
	if rest, ok := strings.CutSuffix(s, origSuffix); ok && rest != "" {
		s = rest
		isOrig = true
	}
	if s == "" {
		return "", "", isOrig
	}
	primary, _, _ = strings.Cut(s, "-")
	return s, primary, isOrig
}

func sortedMapKeys(m map[string][]SubtitleFormat) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// FetchCaptions inspects available caption tracks for videoURL via yt-dlp
// (--skip-download), selects the single best eligible track per ADR-088, and
// downloads ONLY its WebVTT file into a job-private 0700 temp directory that is
// removed before returning. Media is never downloaded.
func FetchCaptions(ctx context.Context, videoURL, preferredLang string) (*CaptionFetchResult, error) {
	videoURL = strings.TrimSpace(videoURL)
	if videoURL == "" {
		return nil, errors.New("youtube video URL is required")
	}
	if _, err := CheckYTDLPVersion(ctx); err != nil {
		return nil, err
	}

	info, err := fetchVideoCaptionInfo(ctx, videoURL)
	if err != nil {
		return nil, err
	}

	track, ok := SelectCaptionTrack(info, preferredLang)
	if !ok {
		return &CaptionFetchResult{Info: info, HasCaptions: false}, nil
	}

	vttBytes, found, err := downloadSelectedVTT(ctx, videoURL, track)
	if err != nil {
		return nil, err
	}
	if !found {
		return &CaptionFetchResult{Info: info, HasCaptions: false}, nil
	}

	return &CaptionFetchResult{
		Info:        info,
		Track:       track,
		HasCaptions: true,
		VTTBytes:    vttBytes,
	}, nil
}

func fetchVideoCaptionInfo(ctx context.Context, videoURL string) (VideoCaptionInfo, error) {
	res, err := providers.RunCommand(
		ctx,
		YTDLPBinary,
		"--skip-download",
		"--no-playlist",
		"-J",
		videoURL,
	)
	if err != nil {
		var code int
		var stderr string
		if res != nil {
			code = res.ExitCode
			stderr = res.Stderr
		}
		return VideoCaptionInfo{}, ClassifyYTDLPError(code, stderr, err)
	}
	trimmed := strings.TrimSpace(res.Stdout)
	if trimmed == "" || trimmed == jsonNull {
		return VideoCaptionInfo{}, fmt.Errorf("%w: empty metadata response", ErrNotFound)
	}
	var info VideoCaptionInfo
	if err := json.Unmarshal([]byte(trimmed), &info); err != nil {
		return VideoCaptionInfo{}, fmt.Errorf("parse yt-dlp video metadata: %w", err)
	}
	return info, nil
}

func downloadSelectedVTT(ctx context.Context, videoURL string, track CaptionTrack) ([]byte, bool, error) {
	tmpDir, err := os.MkdirTemp("", "ctxt-ytcap-*")
	if err != nil {
		return nil, false, fmt.Errorf("youtube captions: create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	subFlag := "--write-subs"
	if track.Kind == TrackAutomatic {
		subFlag = "--write-auto-subs"
	}
	outTemplate := filepath.Join(tmpDir, "%(id)s.%(ext)s")

	res, err := providers.RunCommand(
		ctx,
		YTDLPBinary,
		"--skip-download",
		"--no-playlist",
		subFlag,
		"--sub-langs", track.Lang,
		"--sub-format", vttExt,
		"-o", outTemplate,
		videoURL,
	)
	if err != nil {
		var code int
		var stderr string
		if res != nil {
			code = res.ExitCode
			stderr = res.Stderr
		}
		return nil, false, ClassifyYTDLPError(code, stderr, err)
	}

	return readVTTFromDir(tmpDir, track.Lang)
}

func readVTTFromDir(dir, preferredLang string) ([]byte, bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, false, fmt.Errorf("youtube captions: read temp dir: %w", err)
	}
	candidates := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.EqualFold(filepath.Ext(name), "."+vttExt) {
			candidates = append(candidates, name)
		}
	}
	if len(candidates) == 0 {
		return nil, false, nil
	}
	sort.Strings(candidates)
	chosen := pickVTTFilename(candidates, preferredLang)
	data, err := os.ReadFile(filepath.Join(dir, chosen)) // #nosec G304 -- filename comes from private temp dir created by downloadSelectedVTT
	if err != nil {
		return nil, false, fmt.Errorf("youtube captions: read vtt file: %w", err)
	}
	return data, true, nil
}

func pickVTTFilename(candidates []string, preferredLang string) string {
	suffix := "." + strings.ToLower(strings.TrimSpace(preferredLang)) + "." + vttExt
	for _, name := range candidates {
		if strings.HasSuffix(strings.ToLower(name), suffix) {
			return name
		}
	}
	return candidates[0]
}
