package steps

import (
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/youtube"
)

type mediaThumbnail struct {
	URL    string `xml:"url,attr"`
	Width  string `xml:"width,attr"`
	Height string `xml:"height,attr"`
}

type mediaGroup struct {
	Title       string           `xml:"http://search.yahoo.com/mrss/ title"`
	Description string           `xml:"http://search.yahoo.com/mrss/ description"`
	Thumbnails  []mediaThumbnail `xml:"http://search.yahoo.com/mrss/ thumbnail"`
}

// youtubeAtomEntry holds YouTube and Media RSS Atom entry extensions.
type youtubeAtomEntry struct {
	VideoID    string     `xml:"http://www.youtube.com/xml/schemas/2015 videoId"`
	ChannelID  string     `xml:"http://www.youtube.com/xml/schemas/2015 channelId"`
	MediaGroup mediaGroup `xml:"http://search.yahoo.com/mrss/ group"`
}

// addYouTubeAtomFields enriches an Atom item map with YouTube video identity
// and Media RSS metadata. Video IDs are kept strictly case-sensitive and
// media:description is stored in "description" and "show_notes" without
// overwriting "content" so downstream caption/URL pipelines retain the link.
func addYouTubeAtomFields(m map[string]any, entry atomEntry) {
	videoID := strings.TrimSpace(entry.VideoID)
	if videoID == "" && strings.HasPrefix(strings.TrimSpace(entry.ID), youtube.VideoGUIDPrefix) {
		videoID = youtube.ExtractVideoID(entry.ID)
	}
	if videoID != "" {
		m["guid"] = youtube.VideoGUID(videoID)
		m["video_id"] = videoID
		m["source_key"] = youtube.VideoSourceKey(videoID)
		if link, _ := m["link"].(string); strings.TrimSpace(link) == "" {
			m["link"] = youtube.WatchURL(videoID)
		}
	}

	setIfNotEmpty(m, "channel_id", entry.ChannelID)

	if desc := strings.TrimSpace(entry.MediaGroup.Description); desc != "" {
		m["description"] = desc
		m["show_notes"] = desc
	}

	for _, th := range entry.MediaGroup.Thumbnails {
		if u := strings.TrimSpace(th.URL); u != "" {
			m["thumbnail"] = u
			break
		}
	}
}

func isYouTubeFeedItem(item map[string]any) bool {
	if vid, _ := item["video_id"].(string); strings.TrimSpace(vid) != "" {
		return true
	}
	if sk, _ := item["source_key"].(string); strings.HasPrefix(strings.TrimSpace(sk), youtube.VideoSourceKeyPrefix) {
		return true
	}
	if guid, _ := item["guid"].(string); strings.HasPrefix(strings.TrimSpace(guid), youtube.VideoGUIDPrefix) {
		return true
	}
	return false
}
