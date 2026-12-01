package steps

import (
	"math"
	"strconv"
	"strings"
)

// Namespaces used by podcast feeds. Publishers also declare the iTunes URI
// with capitalised path segments and Podcasting 2.0 under its original
// GitHub URI; each is read as a second field set, and the first non-empty
// value wins.
const (
	nsITunes  = "http://www.itunes.com/dtds/podcast-1.0.dtd"
	nsITunesU = "http://www.itunes.com/DTDs/Podcast-1.0.dtd"
	nsPodcast = "https://podcastindex.org/namespace/1.0"
	nsPodOld  = "https://github.com/Podcastindex-org/podcast-namespace/blob/main/docs/1.0.md"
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

	DurationU    string              `xml:"http://www.itunes.com/DTDs/Podcast-1.0.dtd duration"`
	EpisodeU     string              `xml:"http://www.itunes.com/DTDs/Podcast-1.0.dtd episode"`
	SeasonU      string              `xml:"http://www.itunes.com/DTDs/Podcast-1.0.dtd season"`
	ITunesAuthU  string              `xml:"http://www.itunes.com/DTDs/Podcast-1.0.dtd author"`
	ExplicitU    string              `xml:"http://www.itunes.com/DTDs/Podcast-1.0.dtd explicit"`
	TranscriptsO []podcastTranscript `xml:"https://github.com/Podcastindex-org/podcast-namespace/blob/main/docs/1.0.md transcript"`
	ChaptersO    []podcastChapters   `xml:"https://github.com/Podcastindex-org/podcast-namespace/blob/main/docs/1.0.md chapters"`
}

// firstNonEmpty returns the first value that is non-blank after trimming.
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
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
	// Length 0 means unknown.
	if n, ok := parseDigitsN(strings.TrimSpace(length), maxLengthDigits); ok && n > 0 {
		m["enclosure_length"] = n
	}
}

// addPodcastFields sets the iTunes and Podcasting 2.0 item keys that are
// present and well-formed.
func addPodcastFields(m map[string]any, p podcastItem) {
	p.Duration = firstNonEmpty(p.Duration, p.DurationU)
	p.Episode = firstNonEmpty(p.Episode, p.EpisodeU)
	p.Season = firstNonEmpty(p.Season, p.SeasonU)
	p.ITunesAuth = firstNonEmpty(p.ITunesAuth, p.ITunesAuthU)
	p.Explicit = firstNonEmpty(p.Explicit, p.ExplicitU)
	if len(p.Transcripts) == 0 {
		p.Transcripts = p.TranscriptsO
	}
	if len(p.Chapters) == 0 {
		p.Chapters = p.ChaptersO
	}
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
		m["itunes_author"] = a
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

// maxDigits caps one numeric segment; keeps products and sums in int64.
const maxDigits = 9

// parseDigits parses an unsigned decimal integer of at most maxDigits
// ASCII digits. Signs, spaces inside, exponents and overflow are rejected.
func parseDigits(s string) (int64, bool) {
	return parseDigitsN(s, maxDigits)
}

// maxLengthDigits caps enclosure byte sizes (fits int64).
const maxLengthDigits = 18

func parseDigitsN(s string, max int) (int64, bool) {
	if s == "" || len(s) > max {
		return 0, false
	}
	var n int64
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = n*10 + int64(s[i]-'0')
	}
	return n, true
}

func parseUint(s string) (int64, bool) {
	return parseDigits(strings.TrimSpace(s))
}

// parseDuration normalises SS, MM:SS, HH:MM:SS to seconds. The last segment
// may carry a decimal fraction, rounded to the nearest second. Segments after
// the first must be below 60.
func parseDuration(s string) (int64, bool) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) > 3 {
		return 0, false
	}
	last := len(parts) - 1
	var frac float64
	if i := strings.IndexByte(parts[last], '.'); i >= 0 {
		digits := parts[last][i+1:]
		if _, ok := parseDigits(digits); !ok {
			return 0, false
		}
		f, err := strconv.ParseFloat("0."+digits, 64)
		if err != nil {
			return 0, false
		}
		frac = f
		parts[last] = parts[last][:i]
	}
	var total int64
	for i, p := range parts {
		n, ok := parseDigits(p)
		if !ok || (i > 0 && n >= 60) {
			return 0, false
		}
		total = total*60 + n
	}
	return total + int64(math.Round(frac)), true
}

// setIfNotEmpty sets m[key] to the trimmed value when non-empty.
func setIfNotEmpty(m map[string]any, key, val string) {
	if v := strings.TrimSpace(val); v != "" {
		m[key] = v
	}
}
