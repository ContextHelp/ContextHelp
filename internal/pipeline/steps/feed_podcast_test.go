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
		"duration_seconds": int64(3723),
		"episode":          int64(1),
		"season":           int64(2),
		"itunes_author":    "Guest Name",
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
	for _, k := range []string{"enclosure_length", "enclosure_type", "episode", "season", "itunes_author", "explicit", "transcripts", "chapters_url"} {
		if _, ok := two[k]; ok {
			t.Errorf("item[1] should not carry %s", k)
		}
	}
	// MM:SS
	if two["duration_seconds"] != int64(330) {
		t.Errorf("MM:SS duration: %v", two["duration_seconds"])
	}

	// SS form; non-numeric episode absent; no enclosure keys.
	three := items[2]
	if three["duration_seconds"] != int64(90) {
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
		want int64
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
		{"+5", 0, false},
		{"1:+5", 0, false},
		{"-0", 0, false},
		{"1:xx", 0, false},
		{"153722867280912931:0:0", 0, false},
		{"1:75", 0, false},
		{"1:60", 0, false},
		{"1:60:00", 0, false},
		{"1:00:75", 0, false},
		{"1:59", 119, true},
		{"90.5", 91, true},
		{"90.4", 90, true},
		{"1:02:03.4", 3723, true},
		{"1.5:30", 0, false},
		{"90.", 0, false},
		{".5", 0, false},
		{"1e3", 0, false},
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
		"duration_seconds": int64(42),
	}
	if len(items) != 1 || !reflect.DeepEqual(items[0], want) {
		t.Errorf("items:\n got %#v\nwant %#v", items, want)
	}
}

// Expected values are what the parser produced before podcast support:
// guid falls back to link, content is the raw description, published is the
// raw pubDate string.
func TestFeedParserBlogFeedItemsUnchanged(t *testing.T) {
	got := runFeedFixture(t, "blog.rss.xml")
	want := []map[string]any{
		{
			"guid":      "blog-post-1",
			"title":     "First & Foremost",
			"link":      "https://blog.example.com/first",
			"content":   "<p>Hello <b>world</b></p>",
			"published": "Tue, 02 Jan 2024 10:00:00 +0000",
		},
		{
			"guid":      "https://blog.example.com/second",
			"title":     "Second",
			"link":      "https://blog.example.com/second",
			"content":   "Plain text body",
			"published": "",
		},
	}
	items := fixtureItems(t, got)
	if !reflect.DeepEqual(items, want) {
		t.Errorf("items:\n got %#v\nwant %#v", items, want)
	}
	for _, it := range items {
		if len(it) != 5 {
			t.Errorf("unexpected item keys: %#v", it)
		}
	}
	if got.Metadata["feed_title"] != "Example Blog" || got.Metadata["feed_format"] != "rss2.0" {
		t.Errorf("feed meta: %v %v", got.Metadata["feed_title"], got.Metadata["feed_format"])
	}
	if got.Metadata["feed_language"] != "en-GB" || got.Metadata["feed_image"] != "https://blog.example.com/logo.png" {
		t.Errorf("feed language/image: %v %v", got.Metadata["feed_language"], got.Metadata["feed_image"])
	}
	if _, ok := got.Metadata["feed_author"]; ok {
		t.Error("feed_author must be absent")
	}
}

func TestFeedParserRSSMultipleEnclosures(t *testing.T) {
	const feed = `<rss version="2.0"><channel><title>T</title>
<item><guid>a</guid><title>A</title>
<enclosure url="https://x/a.mp3" type="audio/mpeg" length="100"/>
<enclosure url="https://x/a.ogg"/></item>
<item><guid>b</guid><title>B</title>
<enclosure type="audio/mpeg" length="5"/>
<enclosure url="https://x/b.mp3" type="audio/mpeg" length="7"/></item>
</channel></rss>`
	got, err := NewFeedParser().Run(context.Background(), &storage.KnowledgeObject{RawContent: feed})
	if err != nil {
		t.Fatal(err)
	}
	items := fixtureItems(t, got)
	if items[0]["enclosure_url"] != "https://x/a.mp3" || items[0]["enclosure_type"] != "audio/mpeg" || items[0]["enclosure_length"] != int64(100) {
		t.Errorf("item a: %#v", items[0])
	}
	// First enclosure with a non-empty url wins; fields never mix elements.
	if items[1]["enclosure_url"] != "https://x/b.mp3" || items[1]["enclosure_type"] != "audio/mpeg" || items[1]["enclosure_length"] != int64(7) {
		t.Errorf("item b: %#v", items[1])
	}
}

func TestFeedParserAlternateNamespaces(t *testing.T) {
	const feed = `<rss version="2.0"
 xmlns:itunes="http://www.itunes.com/DTDs/Podcast-1.0.dtd"
 xmlns:podcast="https://github.com/Podcastindex-org/podcast-namespace/blob/main/docs/1.0.md">
<channel><title>T</title>
<itunes:author>Cap Host</itunes:author>
<itunes:image href="https://x/cap.jpg"/>
<item><guid>a</guid><title>A</title>
<itunes:duration>10:00</itunes:duration>
<itunes:episode>4</itunes:episode>
<itunes:season>3</itunes:season>
<itunes:author>Cap Guest</itunes:author>
<itunes:explicit>true</itunes:explicit>
<podcast:transcript url="https://x/a.srt" type="application/srt"/>
<podcast:chapters url="https://x/a.json"/>
</item></channel></rss>`
	got, err := NewFeedParser().Run(context.Background(), &storage.KnowledgeObject{RawContent: feed})
	if err != nil {
		t.Fatal(err)
	}
	if got.Metadata["feed_author"] != "Cap Host" || got.Metadata["feed_image"] != "https://x/cap.jpg" {
		t.Errorf("feed meta: %#v", got.Metadata)
	}
	it := fixtureItems(t, got)[0]
	want := map[string]any{
		"duration_seconds": int64(600),
		"episode":          int64(4),
		"season":           int64(3),
		"itunes_author":    "Cap Guest",
		"explicit":         true,
		"transcripts":      []map[string]any{{"url": "https://x/a.srt", "type": "application/srt"}},
		"chapters_url":     "https://x/a.json",
	}
	for k, v := range want {
		if !reflect.DeepEqual(it[k], v) {
			t.Errorf("%s: got %#v want %#v", k, it[k], v)
		}
	}
}

func TestFeedParserNumberEdgeCases(t *testing.T) {
	const feed = `<rss version="2.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd"><channel><title>T</title>
<item><guid>zero</guid><enclosure url="https://x/z.mp3" length="0"/></item>
<item><guid>plus</guid><enclosure url="https://x/p.mp3" length="+5"/><itunes:episode>+5</itunes:episode><itunes:season>-0</itunes:season></item>
<item><guid>big</guid><enclosure url="https://x/b.mp3" length="99999999999999999999"/><itunes:episode>99999999999999999999</itunes:episode></item>
<item><guid>ok</guid><enclosure url="https://x/o.mp3" length="5000000000"/><itunes:episode>0</itunes:episode></item>
</channel></rss>`
	got, err := NewFeedParser().Run(context.Background(), &storage.KnowledgeObject{RawContent: feed})
	if err != nil {
		t.Fatal(err)
	}
	items := fixtureItems(t, got)
	for _, i := range []int{0, 1, 2} {
		for _, k := range []string{"enclosure_length", "episode", "season"} {
			if v, ok := items[i][k]; ok {
				t.Errorf("item %d: %s should be absent, got %#v", i, k, v)
			}
		}
		if items[i]["enclosure_url"] == nil {
			t.Errorf("item %d: enclosure_url lost", i)
		}
	}
	if items[3]["enclosure_length"] != int64(5000000000) || items[3]["episode"] != int64(0) {
		t.Errorf("valid item: %#v", items[3])
	}
}

func TestFeedParserExplicitValues(t *testing.T) {
	cases := map[string]any{"yes": true, "true": true, "YES": true, "no": false, "false": false, "clean": false, "maybe": nil, "": nil}
	for in, want := range cases {
		raw := `<rss version="2.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd"><channel><title>T</title><item><guid>g</guid><itunes:explicit>` + in + `</itunes:explicit></item></channel></rss>`
		got, err := NewFeedParser().Run(context.Background(), &storage.KnowledgeObject{RawContent: raw})
		if err != nil {
			t.Fatal(err)
		}
		v, ok := fixtureItems(t, got)[0]["explicit"]
		if want == nil {
			if ok {
				t.Errorf("explicit %q: want absent, got %v", in, v)
			}
			continue
		}
		if v != want {
			t.Errorf("explicit %q: got %v want %v", in, v, want)
		}
	}
}

func TestFeedParserImagePrecedence(t *testing.T) {
	const hdr = `<rss version="2.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd" xmlns:googleplay="http://www.google.com/schemas/play-podcasts/1.0" xmlns:podcast="https://podcastindex.org/namespace/1.0"><channel><title>T</title>`
	rss := map[string]string{
		"https://x/itunes.jpg": `<googleplay:image href="https://x/g.jpg"/><image><url>https://x/std.jpg</url></image><itunes:image href="https://x/itunes.jpg"/>`,
		"https://x/std.jpg":    `<googleplay:image href="https://x/g.jpg"/><image><url>https://x/std.jpg</url></image>`,
		"https://x/g.jpg":      `<googleplay:image href="https://x/g.jpg"/>`,
	}
	for want, body := range rss {
		got, err := NewFeedParser().Run(context.Background(), &storage.KnowledgeObject{RawContent: hdr + body + `</channel></rss>`})
		if err != nil {
			t.Fatal(err)
		}
		if got.Metadata["feed_image"] != want {
			t.Errorf("rss image: got %v want %v", got.Metadata["feed_image"], want)
		}
	}

	const atomHdr = `<feed xmlns="http://www.w3.org/2005/Atom" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd"><title>T</title>`
	atom := map[string]string{
		"https://x/itunes.jpg": `<icon>https://x/icon.png</icon><logo>https://x/logo.png</logo><itunes:image href="https://x/itunes.jpg"/>`,
		"https://x/logo.png":   `<icon>https://x/icon.png</icon><logo>https://x/logo.png</logo>`,
		"https://x/icon.png":   `<icon>https://x/icon.png</icon>`,
	}
	for want, body := range atom {
		got, err := NewFeedParser().Run(context.Background(), &storage.KnowledgeObject{RawContent: atomHdr + body + `</feed>`})
		if err != nil {
			t.Fatal(err)
		}
		if got.Metadata["feed_image"] != want {
			t.Errorf("atom image: got %v want %v", got.Metadata["feed_image"], want)
		}
	}
}
