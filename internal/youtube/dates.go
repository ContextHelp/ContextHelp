package youtube

import (
	"context"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/providers"
)

// DefaultMaxDateLookups bounds per-video metadata lookups performed when a
// date-filtered --episodes selector runs against a flat YouTube playlist.
const DefaultMaxDateLookups = 25

// DateLookupOptions configures bounded per-video upload_date metadata lookup.
type DateLookupOptions struct {
	// MaxLookups caps the number of yt-dlp metadata invocations. Zero or
	// negative defaults to DefaultMaxDateLookups.
	MaxLookups int
	// EarlyStopBefore, when non-zero, stops scanning once a looked-up video's
	// upload date falls strictly before this instant.
	EarlyStopBefore time.Time
	// ShouldStop, when set, stops scanning after returning true for a resolved item.
	ShouldStop func(item BackfillItem, published time.Time) bool
}

// DateLookupResult holds the enriched items and bounded lookup telemetry.
type DateLookupResult struct {
	Items            []BackfillItem
	DateLookups      int
	DateLookupCapped bool
}

// PopulateUploadDates enriches undated BackfillItems with upload_date metadata
// via bounded metadata-only yt-dlp invocations (--skip-download --no-playlist
// --print upload_date). Media is never downloaded and missing dates remain
// empty rather than fabricated.
func PopulateUploadDates(ctx context.Context, items []BackfillItem, opts DateLookupOptions) (DateLookupResult, error) {
	out := make([]BackfillItem, len(items))
	copy(out, items)

	if !hasUndatedItem(out) {
		return DateLookupResult{Items: out}, nil
	}
	if _, err := CheckYTDLPVersion(ctx); err != nil {
		return DateLookupResult{}, err
	}

	maxLookups := opts.MaxLookups
	if maxLookups <= 0 {
		maxLookups = DefaultMaxDateLookups
	}

	res := DateLookupResult{Items: out}
	for i := range out {
		if strings.TrimSpace(out[i].Published) != "" {
			if shouldStopOnPublished(out[i], opts) {
				break
			}
			continue
		}
		if res.DateLookups >= maxLookups {
			res.DateLookupCapped = true
			break
		}

		watchURL := candidateWatchURL(out[i])
		if watchURL == "" {
			continue
		}
		res.DateLookups++
		parsed, ok, err := fetchVideoUploadDate(ctx, watchURL)
		if err != nil {
			return DateLookupResult{}, err
		}
		if !ok {
			continue
		}
		out[i].Published = parsed.UTC().Format(time.RFC3339)
		if shouldStop(out[i], parsed, opts) {
			break
		}
	}
	return res, nil
}

func hasUndatedItem(items []BackfillItem) bool {
	for _, it := range items {
		if strings.TrimSpace(it.Published) == "" {
			return true
		}
	}
	return false
}

func candidateWatchURL(item BackfillItem) string {
	if link := strings.TrimSpace(item.Link); strings.HasPrefix(link, "http://") || strings.HasPrefix(link, "https://") {
		return link
	}
	return WatchURL(item.VideoID)
}

func fetchVideoUploadDate(ctx context.Context, watchURL string) (time.Time, bool, error) {
	res, err := providers.RunCommand(
		ctx,
		YTDLPBinary,
		"--skip-download",
		"--no-playlist",
		"--print", "upload_date",
		watchURL,
	)
	if err != nil {
		var code int
		var stderr string
		if res != nil {
			code = res.ExitCode
			stderr = res.Stderr
		}
		return time.Time{}, false, ClassifyYTDLPError(code, stderr, err)
	}
	return parseUploadDateOutput(res.Stdout)
}

func parseUploadDateOutput(raw string) (time.Time, bool, error) {
	line := firstLine(raw)
	if line == "" || strings.EqualFold(line, "NA") || strings.EqualFold(line, jsonNull) {
		return time.Time{}, false, nil
	}
	if len(line) == 8 {
		if t, err := time.Parse("20060102", line); err == nil {
			return t.UTC(), true, nil
		}
	}
	if t, err := time.Parse(time.RFC3339, line); err == nil {
		return t.UTC(), true, nil
	}
	return time.Time{}, false, nil
}

func shouldStopOnPublished(item BackfillItem, opts DateLookupOptions) bool {
	if opts.EarlyStopBefore.IsZero() && opts.ShouldStop == nil {
		return false
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(item.Published))
	if err != nil {
		return false
	}
	return shouldStop(item, t, opts)
}

func shouldStop(item BackfillItem, parsed time.Time, opts DateLookupOptions) bool {
	if !opts.EarlyStopBefore.IsZero() && parsed.Before(opts.EarlyStopBefore) {
		return true
	}
	if opts.ShouldStop != nil && opts.ShouldStop(item, parsed) {
		return true
	}
	return false
}
