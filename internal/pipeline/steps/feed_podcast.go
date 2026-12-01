package steps

import (
	"strconv"
	"strings"
)

// Namespaces used by podcast feeds.
const (
	nsITunes  = "http://www.itunes.com/dtds/podcast-1.0.dtd"
	nsPodcast = "https://podcastindex.org/namespace/1.0"
)

// podcastItem holds per-item podcast elements. Embedded in rssItem and
// atomEntry; encoding/xml resolves the namespaced tags on both.
type podcastItem struct {
	Duration    string              `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd duration"`
	Episode     string              `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd episode"`
	Season      string              `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd season"`
	ITunesAuth  string              `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd author"`
	Explicit    string              `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd explicit"`
	Transcripts []podcastTranscript `xml:"https://podcastindex.org/namespace/1.0 transcript"`
	Chapters    []podcastChapters   `xml:"https://podcastindex.org/namespace/1.0 chapters"`
}

type podcastTranscript struct {
	URL  string `xml:"url,attr"`
	Type string `xml:"type,attr"`
}

type podcastChapters struct {
	URL string `xml:"url,attr"`
}

// itunesImage is <itunes:image href="..."/>.
type itunesImage struct {
	Href string `xml:"href,attr"`
}

// addEnclosure sets enclosure_* keys when url is non-empty. A missing type
// or non-numeric length leaves just that key absent.
func addEnclosure(m map[string]any, url, mime, length string) {
	url = strings.TrimSpace(url)
	if url == "" {
		return
	}
	m["enclosure_url"] = url
	if mime = strings.TrimSpace(mime); mime != "" {
		m["enclosure_type"] = mime
	}
	if n, err := strconv.ParseInt(strings.TrimSpace(length), 10, 64); err == nil && n >= 0 {
		m["enclosure_length"] = n
	}
}

// addPodcastFields sets the iTunes and Podcasting 2.0 item keys that are
// present and well-formed.
func addPodcastFields(m map[string]any, p podcastItem) {
	if secs, ok := parseDuration(p.Duration); ok {
		m["duration_seconds"] = secs
	}
	if n, ok := parseUint(p.Episode); ok {
		m["episode"] = n
	}
	if n, ok := parseUint(p.Season); ok {
		m["season"] = n
	}
	if a := strings.TrimSpace(p.ITunesAuth); a != "" {
		m["author"] = a
	}
	switch strings.ToLower(strings.TrimSpace(p.Explicit)) {
	case "yes", "true", "explicit":
		m["explicit"] = true
	case "no", "false", "clean":
		m["explicit"] = false
	}
	var ts []map[string]any
	for _, t := range p.Transcripts {
		u := strings.TrimSpace(t.URL)
		if u == "" {
			continue
		}
		e := map[string]any{"url": u}
		if typ := strings.TrimSpace(t.Type); typ != "" {
			e["type"] = typ
		}
		ts = append(ts, e)
	}
	if len(ts) > 0 {
		m["transcripts"] = ts
	}
	for _, c := range p.Chapters {
		if u := strings.TrimSpace(c.URL); u != "" {
			m["chapters_url"] = u
			break
		}
	}
}

func parseUint(s string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// parseDuration normalises SS, MM:SS, HH:MM:SS to seconds.
func parseDuration(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	parts := strings.Split(s, ":")
	if len(parts) > 3 {
		return 0, false
	}
	total := 0
	for _, p := range parts {
		n, ok := parseUint(p)
		if !ok {
			return 0, false
		}
		total = total*60 + n
	}
	return total, true
}

// setIfNotEmpty sets m[key] to the trimmed value when non-empty.
func setIfNotEmpty(m map[string]any, key, val string) {
	if v := strings.TrimSpace(val); v != "" {
		m[key] = v
	}
}
