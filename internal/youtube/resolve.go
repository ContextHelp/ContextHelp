package youtube

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// ResolvedFeed describes the result of resolving a feed URL for YouTube.
type ResolvedFeed struct {
	// IsYouTube reports whether rawURL resolved to a YouTube channel or
	// playlist Atom feed.
	IsYouTube bool
	// FeedURL is the official Atom feed URL (or rawURL unchanged when not YouTube).
	FeedURL string
	// SourceURL is the channel or playlist URL suitable for yt-dlp flat listing.
	SourceURL string
	// ChannelID is populated when known from the URL or handle resolution.
	ChannelID string
	// PlaylistID is populated for playlist feeds.
	PlaylistID string
	// Title is populated when handle resolution returned channel metadata.
	Title string
}

// IsYouTubeHost reports whether host is an official YouTube web host.
func IsYouTubeHost(host string) bool {
	switch strings.ToLower(strings.TrimSpace(host)) {
	case "youtube.com", "www.youtube.com", "m.youtube.com":
		return true
	default:
		return false
	}
}

func parseYouTubeURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, false
	}
	if (u.Scheme != "http" && u.Scheme != "https") || !IsYouTubeHost(u.Hostname()) {
		return nil, false
	}
	return u, true
}

// ResolveFeedURL resolves YouTube channel, playlist, handle, custom, and user
// URLs into the official YouTube Atom feed URL. Official Atom URLs pass through
// with IsYouTube=true. Non-YouTube URLs (and single-video watch URLs without a
// list query parameter) pass through untouched with IsYouTube=false.
func ResolveFeedURL(ctx context.Context, rawURL string) (ResolvedFeed, error) {
	trimmed := strings.TrimSpace(rawURL)
	u, ok := parseYouTubeURL(trimmed)
	if !ok {
		return ResolvedFeed{IsYouTube: false, FeedURL: rawURL}, nil
	}

	cleanPath := strings.TrimRight(u.Path, "/")
	if cleanPath == "/feeds/videos.xml" {
		return resolveAtomPassthrough(trimmed, u), nil
	}

	if res, ok := resolveDirectYouTubeURL(trimmed, cleanPath, u.Query()); ok {
		return res, nil
	}

	if isResolvableHandlePath(cleanPath) {
		return resolveHandleViaYTDLP(ctx, trimmed)
	}

	return ResolvedFeed{IsYouTube: false, FeedURL: rawURL}, nil
}

func resolveAtomPassthrough(rawURL string, u *url.URL) ResolvedFeed {
	q := u.Query()
	channelID := strings.TrimSpace(q.Get("channel_id"))
	playlistID := strings.TrimSpace(q.Get("playlist_id"))
	user := strings.TrimSpace(q.Get("user"))

	sourceURL := rawURL
	switch {
	case channelID != "":
		sourceURL = ChannelBaseURL + channelID + "/videos"
	case playlistID != "":
		sourceURL = PlaylistBaseURL + url.QueryEscape(playlistID)
	case user != "":
		sourceURL = "https://www.youtube.com/user/" + url.PathEscape(user) + "/videos"
	}

	return ResolvedFeed{
		IsYouTube:  true,
		FeedURL:    rawURL,
		SourceURL:  sourceURL,
		ChannelID:  channelID,
		PlaylistID: playlistID,
	}
}

func resolveDirectYouTubeURL(rawURL, cleanPath string, q url.Values) (ResolvedFeed, bool) {
	parts := splitPathSegments(cleanPath)
	if len(parts) >= 2 && parts[0] == "channel" && parts[1] != "" {
		channelID := parts[1]
		return ResolvedFeed{
			IsYouTube: true,
			FeedURL:   ChannelAtomURL(channelID),
			SourceURL: rawURL,
			ChannelID: channelID,
		}, true
	}

	if cleanPath == "/playlist" {
		if listID := strings.TrimSpace(q.Get("list")); listID != "" {
			return ResolvedFeed{
				IsYouTube:  true,
				FeedURL:    PlaylistAtomURL(listID),
				SourceURL:  rawURL,
				PlaylistID: listID,
			}, true
		}
	}

	if cleanPath == "/watch" {
		if listID := strings.TrimSpace(q.Get("list")); listID != "" {
			return ResolvedFeed{
				IsYouTube:  true,
				FeedURL:    PlaylistAtomURL(listID),
				SourceURL:  PlaylistBaseURL + url.QueryEscape(listID),
				PlaylistID: listID,
			}, true
		}
	}

	return ResolvedFeed{}, false
}

func isResolvableHandlePath(cleanPath string) bool {
	parts := splitPathSegments(cleanPath)
	if len(parts) == 0 {
		return false
	}
	if strings.HasPrefix(parts[0], "@") && len(parts[0]) > 1 {
		return true
	}
	if len(parts) >= 2 && (parts[0] == "c" || parts[0] == "user") && parts[1] != "" {
		return true
	}
	return false
}

func resolveHandleViaYTDLP(ctx context.Context, rawURL string) (ResolvedFeed, error) {
	stdout, err := runYTDLPMetadata(ctx, "--flat-playlist", "--playlist-end", "1", "-J", rawURL)
	if err != nil {
		return ResolvedFeed{}, err
	}
	trimmed := strings.TrimSpace(stdout)
	if trimmed == "" || trimmed == jsonNull {
		return ResolvedFeed{}, fmt.Errorf("%w: empty metadata response", ErrNotFound)
	}
	var meta ytdlpFlatOutput
	if err := json.Unmarshal([]byte(trimmed), &meta); err != nil {
		return ResolvedFeed{}, fmt.Errorf("parse yt-dlp channel metadata: %w", err)
	}

	channelID := strings.TrimSpace(meta.ChannelID)
	if channelID == "" && strings.HasPrefix(strings.TrimSpace(meta.ID), "UC") {
		channelID = strings.TrimSpace(meta.ID)
	}
	if channelID == "" {
		return ResolvedFeed{}, fmt.Errorf("%w: channel ID not found in metadata", ErrNotFound)
	}

	title := strings.TrimSpace(meta.Channel)
	if title == "" {
		title = strings.TrimSpace(meta.Title)
	}

	return ResolvedFeed{
		IsYouTube: true,
		FeedURL:   ChannelAtomURL(channelID),
		SourceURL: rawURL,
		ChannelID: channelID,
		Title:     title,
	}, nil
}

func splitPathSegments(cleanPath string) []string {
	trimmed := strings.Trim(cleanPath, "/")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "/")
}
