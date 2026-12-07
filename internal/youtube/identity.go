// Package youtube resolves YouTube channel and playlist URLs to official
// Atom feeds, enforces case-preserving video identity keys, and lists
// metadata-only back-catalog entries via yt-dlp.
package youtube

import (
	"net/url"
	"strings"
)

const (
	// VideoGUIDPrefix is the canonical YouTube Atom entry <id> prefix.
	VideoGUIDPrefix = "yt:video:"
	// VideoSourceKeyPrefix is the canonical KnowledgeObject source_key prefix.
	VideoSourceKeyPrefix = "youtube:"
	// WatchBaseURL is the canonical YouTube video watch URL prefix.
	WatchBaseURL = "https://www.youtube.com/watch?v="
	// AtomFeedBaseURL is the official YouTube Atom feed endpoint.
	AtomFeedBaseURL = "https://www.youtube.com/feeds/videos.xml"
	// ChannelBaseURL is the canonical YouTube channel URL prefix.
	ChannelBaseURL = "https://www.youtube.com/channel/"
	// PlaylistBaseURL is the canonical YouTube playlist URL prefix.
	PlaylistBaseURL = "https://www.youtube.com/playlist?list="
)

// VideoGUID returns the canonical case-preserving feed GUID for a YouTube
// video ID: "yt:video:<id>". Returns "" when videoID is blank.
func VideoGUID(videoID string) string {
	id := ExtractVideoID(videoID)
	if id == "" {
		return ""
	}
	return VideoGUIDPrefix + id
}

// VideoSourceKey returns the canonical case-preserving object source_key for a
// YouTube video ID: "youtube:<id>". Returns "" when videoID is blank.
func VideoSourceKey(videoID string) string {
	id := ExtractVideoID(videoID)
	if id == "" {
		return ""
	}
	return VideoSourceKeyPrefix + id
}

// ExtractVideoID strips a known YouTube GUID ("yt:video:") or source_key
// ("youtube:") prefix while preserving the exact case of the video ID.
func ExtractVideoID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if rest, ok := strings.CutPrefix(s, VideoGUIDPrefix); ok {
		return strings.TrimSpace(rest)
	}
	if rest, ok := strings.CutPrefix(s, VideoSourceKeyPrefix); ok {
		return strings.TrimSpace(rest)
	}
	return s
}

// WatchURL returns the canonical watch URL for videoID, or "" when blank.
func WatchURL(videoID string) string {
	id := ExtractVideoID(videoID)
	if id == "" {
		return ""
	}
	return WatchBaseURL + id
}

// ChannelAtomURL returns the official YouTube Atom feed URL for channelID.
func ChannelAtomURL(channelID string) string {
	id := strings.TrimSpace(channelID)
	if id == "" {
		return ""
	}
	return AtomFeedBaseURL + "?channel_id=" + url.QueryEscape(id)
}

// PlaylistAtomURL returns the official YouTube Atom feed URL for playlistID.
func PlaylistAtomURL(playlistID string) string {
	id := strings.TrimSpace(playlistID)
	if id == "" {
		return ""
	}
	return AtomFeedBaseURL + "?playlist_id=" + url.QueryEscape(id)
}

// ParseVideoURL extracts the case-preserving video ID from a single-video
// YouTube URL (watch, youtu.be, shorts, embed, live). Returns ("", false) for
// non-YouTube URLs, channels, playlists without a video ID, or malformed IDs.
func ParseVideoURL(rawURL string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	parts := splitPathSegments(strings.TrimRight(u.Path, "/"))

	if host == "youtu.be" || host == "www.youtu.be" {
		if len(parts) >= 1 && isValidVideoID(parts[0]) {
			return parts[0], true
		}
		return "", false
	}
	if !IsYouTubeHost(host) && host != "music.youtube.com" {
		return "", false
	}

	if len(parts) == 1 && parts[0] == "watch" {
		v := strings.TrimSpace(u.Query().Get("v"))
		if isValidVideoID(v) {
			return v, true
		}
		return "", false
	}
	if len(parts) >= 2 {
		switch parts[0] {
		case "shorts", "embed", "live", "v":
			if isValidVideoID(parts[1]) {
				return parts[1], true
			}
		}
	}
	return "", false
}

func isValidVideoID(id string) bool {
	if len(id) == 0 || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}
