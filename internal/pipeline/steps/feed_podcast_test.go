package steps

import (
	"context"
	"os"
	"reflect"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func runFeedFixture(t *testing.T, name string) *storage.KnowledgeObject {
	t.Helper()
	raw, err := os.ReadFile("testdata/feeds/" + name)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	got, err := NewFeedParser().Run(context.Background(), &storage.KnowledgeObject{RawContent: string(raw)})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	return got
}

func fixtureItems(t *testing.T, d *storage.KnowledgeObject) []map[string]any {
	t.Helper()
	items, ok := d.Metadata["feed_items"].([]map[string]any)
	if !ok {
		t.Fatalf("feed_items type %T", d.Metadata["feed_items"])
	}
	return items
}

func TestFeedParserPodcastRSS(t *testing.T) {
	got := runFeedFixture(t, "podcast.rss.xml")
	for k, want := range map[string]string{
		"feed_title":    "The Show",
		"feed_author":   "Show Host",
		"feed_image":    "https://example.com/art.jpg",
		"feed_language": "en-us",
	} {
		if got.Metadata[k] != want {
			t.Errorf("%s: got %v want %v", k, got.Metadata[k], want)
		}
	}
	items := fixtureItems(t, got)
	if len(items) != 3 {
		t.Fatalf("items: %d", len(items))
	}
	want := map[string]any{
		"guid":             "ep-1",
		"title":            "Episode One",
		"link":             "https://example.com/ep1",
		"content":          "First episode",
		"published":        "Mon, 01 Jan 2024 00:00:00 GMT",
		"enclosure_url":    "https://example.com/ep1.mp3",
		"enclosure_type":   "audio/mpeg",
		"enclosure_length": int64(12345678),
		"duration_seconds": 3723,
		"episode":          1,
		"season":           2,
		"author":           "Guest Name",
		"explicit":         true,
		"transcripts": []map[string]any{
			{"url": "https://example.com/ep1.vtt", "type": "text/vtt"},
			{"url": "https://example.com/ep1.html", "type": "text/html"},
		},
		"chapters_url": "https://example.com/ep1.chapters.json",
	}
	if !reflect.DeepEqual(items[0], want) {
		t.Errorf("item[0]:\n got %#v\nwant %#v", items[0], want)
	}
}

func TestFeedParserPodcastRSSMalformed(t *testing.T) {
	items := fixtureItems(t, runFeedFixture(t, "podcast.rss.xml"))

	// Non-numeric length and missing type: url kept, others absent.
	two := items[1]
	if two["enclosure_url"] != "https://example.com/ep2.mp3" {
		t.Errorf("enclosure_url: %v", two["enclosure_url"])
	}
	for _, k := range []string{"enclosure_length", "enclosure_type", "episode", "season", "author", "explicit", "transcripts", "chapters_url"} {
		if _, ok := two[k]; ok {
			t.Errorf("item[1] should not carry %s", k)
		}
	}
	// MM:SS
	if two["duration_seconds"] != 330 {
		t.Errorf("MM:SS duration: %v", two["duration_seconds"])
	}

	// SS form; non-numeric episode absent; no enclosure keys.
	three := items[2]
	if three["duration_seconds"] != 90 {
		t.Errorf("SS duration: %v", three["duration_seconds"])
	}
	for _, k := range []string{"episode", "enclosure_url", "enclosure_type", "enclosure_length"} {
		if _, ok := three[k]; ok {
			t.Errorf("item[2] should not carry %s", k)
		}
	}
}

func TestParseDuration(t *testing.T) {
	cases := []struct {
		in   string
		want int
		ok   bool
	}{
		{"45", 45, true},
		{"05:30", 330, true},
		{"1:02:03", 3723, true},
		{" 10 ", 10, true},
		{"", 0, false},
		{"abc", 0, false},
		{"1:2:3:4", 0, false},
		{"-5", 0, false},
		{"1:xx", 0, false},
	}
	for _, c := range cases {
		got, ok := parseDuration(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("parseDuration(%q) = %d,%v want %d,%v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestFeedParserPodcastAtom(t *testing.T) {
	got := runFeedFixture(t, "podcast.atom.xml")
	for k, want := range map[string]string{
		"feed_title":    "Atom Show",
		"feed_author":   "Atom Host",
		"feed_image":    "https://example.com/logo.png",
		"feed_language": "fr",
	} {
		if got.Metadata[k] != want {
			t.Errorf("%s: got %v want %v", k, got.Metadata[k], want)
		}
	}
	items := fixtureItems(t, got)
	want := map[string]any{
		"guid":             "urn:uuid:atom-ep-1",
		"title":            "Atom Episode",
		"link":             "https://example.com/atom/ep1",
		"content":          "Atom summary",
		"published":        "2024-01-01T00:00:00Z",
		"enclosure_url":    "https://example.com/atom/ep1.mp3",
		"enclosure_type":   "audio/mpeg",
		"enclosure_length": int64(4096),
		"duration_seconds": 42,
	}
	if len(items) != 1 || !reflect.DeepEqual(items[0], want) {
		t.Errorf("items:\n got %#v\nwant %#v", items, want)
	}
}

func TestFeedParserPlainFeedUnchanged(t *testing.T) {
	got := runFeedFixture(t, "plain.rss.xml")
	want := map[string]any{
		"guid":      "p-1",
		"title":     "Plain One",
		"link":      "https://example.com/p1",
		"content":   "Plain content",
		"published": "Mon, 01 Jan 2024 00:00:00 GMT",
	}
	items := fixtureItems(t, got)
	if len(items) != 1 || !reflect.DeepEqual(items[0], want) {
		t.Errorf("items:\n got %#v\nwant %#v", items, want)
	}
	for k := range got.Metadata {
		switch k {
		case "feed_format", "feed_title", "feed_items":
		default:
			t.Errorf("unexpected metadata key %s", k)
		}
	}
}
