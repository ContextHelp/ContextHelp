package steps

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// FeedParser parses RSS 2.0, Atom 1.0, or JSON Feed from draft.RawContent.
type FeedParser struct {
	pipeline.BaseContract
}

// NewFeedParser creates a FeedParser.
func NewFeedParser() *FeedParser {
	return &FeedParser{
		BaseContract: pipeline.NewBaseContract(pipeline.StepContract{
			Requires: []string{"RawContent"},
			Produces: []string{"Metadata", "Sections", "Graph"},
			// 2: podcast feeds also yield enclosure and episode keys per
			// item, and feed_author, feed_image and feed_language.
			// 3: YouTube Atom feeds also yield yt:videoId, yt:channelId,
			// media:description (description/show_notes), media:thumbnail,
			// and case-preserving source_key.
			Version: 3,
		}),
	}
}

func (s *FeedParser) Name() string { return "feed_parser" }

func (s *FeedParser) Run(_ context.Context, draft *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	if draft.Metadata == nil {
		draft.Metadata = make(map[string]any)
	}

	content := draft.RawContent
	if content == "" {
		return draft, nil
	}

	trimmed := strings.TrimSpace(content)

	var feedFormat string
	var feedTitle string
	var items []map[string]any
	var extra map[string]any

	switch {
	case strings.HasPrefix(trimmed, "{") && strings.Contains(trimmed, "jsonfeed.org"):
		feedFormat = "json1.1"
		title, parsed, err := parseJSONFeed(trimmed)
		if err != nil {
			return nil, fmt.Errorf("feed_parser: parse JSON Feed: %w", err)
		}
		feedTitle = title
		items = parsed
	case strings.Contains(trimmed, "<rss"):
		feedFormat = "rss2.0"
		title, parsed, meta, err := parseRSS(trimmed)
		if err != nil {
			return nil, fmt.Errorf("feed_parser: parse RSS: %w", err)
		}
		feedTitle = title
		items = parsed
		extra = meta
	case strings.Contains(trimmed, "<feed"):
		feedFormat = "atom1.0"
		title, parsed, meta, err := parseAtom(trimmed)
		if err != nil {
			return nil, fmt.Errorf("feed_parser: parse Atom: %w", err)
		}
		feedTitle = title
		items = parsed
		extra = meta
	default:
		return nil, fmt.Errorf("feed_parser: unrecognized feed format")
	}

	draft.Metadata["feed_format"] = feedFormat
	draft.Metadata["feed_title"] = feedTitle
	for k, v := range extra {
		draft.Metadata[k] = v
	}
	draft.Metadata["feed_items"] = items

	// Emit canonical graph nodes when ID is set.
	// Each feed item → one section node.
	if draft.ID == "" {
		return draft, nil
	}
	if draft.Graph == nil {
		draft.Graph = &storage.ObjectGraph{}
	}
	for i, item := range items {
		title, _ := item["title"].(string)
		content, _ := item["content"].(string)
		link, _ := item["link"].(string)
		guid, _ := item["guid"].(string)
		published, _ := item["published"].(string)

		secID := freeNodeID(draft.Graph, draft.ID, storage.NodeTypeSection, i)
		draft.Graph.Nodes = append(draft.Graph.Nodes, storage.GraphNode{
			ID:       secID,
			NodeType: storage.NodeTypeSection,
			Label:    title,
			Content:  content,
			Order:    i,
			Metadata: map[string]any{
				"guid":        guid,
				"link":        link,
				"published":   published,
				"feed_format": feedFormat,
			},
		})
		// Flat sections mirror for projection fallback.
		draft.Sections = append(draft.Sections, storage.Section{
			Title:   title,
			Content: content,
			Order:   i,
			Metadata: map[string]any{
				"guid":      guid,
				"link":      link,
				"published": published,
			},
		})
	}

	return draft, nil
}

// --- RSS 2.0 ---

type rssRoot struct {
	XMLName xml.Name   `xml:"rss"`
	Channel rssChannel `xml:"channel"`
}

type rssChannel struct {
	Title    string `xml:"title"`
	Language string `xml:"language"`
	Author   string `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd author"`
	AuthorU  string `xml:"http://www.itunes.com/DTDs/Podcast-1.0.dtd author"`
	// Images matches <image><url/></image> and <itunes:image href/> alike;
	// encoding/xml rejects a path tag beside a namespaced tag of the same name.
	Images []rssImage `xml:"image"`
	Items  []rssItem  `xml:"item"`
}

type rssImage struct {
	XMLName xml.Name
	URL     string `xml:"url"`
	Href    string `xml:"href,attr"`
}

type rssEnclosure struct {
	URL    string `xml:"url,attr"`
	Type   string `xml:"type,attr"`
	Length string `xml:"length,attr"`
}

type rssItem struct {
	GUID        string `xml:"guid"`
	Title       string `xml:"title"`
	Link        string `xml:"link"`
	Description string `xml:"description"`
	PubDate     string `xml:"pubDate"`

	Enclosures []rssEnclosure `xml:"enclosure"`
	podcastItem
}

func parseRSS(content string) (string, []map[string]any, map[string]any, error) {
	var root rssRoot
	if err := xml.Unmarshal([]byte(content), &root); err != nil {
		return "", nil, nil, err
	}
	items := make([]map[string]any, 0, len(root.Channel.Items))
	for _, item := range root.Channel.Items {
		guid := item.GUID
		if guid == "" {
			guid = item.Link
		}
		m := map[string]any{
			"guid":      guid,
			"title":     item.Title,
			"link":      item.Link,
			"content":   item.Description,
			"published": item.PubDate,
		}
		for _, e := range item.Enclosures {
			if strings.TrimSpace(e.URL) != "" {
				addEnclosure(m, e.URL, e.Type, e.Length)
				break
			}
		}
		addPodcastFields(m, item.podcastItem)
		items = append(items, m)
	}
	meta := map[string]any{}
	ch := root.Channel
	setIfNotEmpty(meta, "feed_author", firstNonEmpty(ch.Author, ch.AuthorU))
	setIfNotEmpty(meta, "feed_language", ch.Language)
	setIfNotEmpty(meta, "feed_image", rssFeedImage(ch.Images))
	return ch.Title, items, meta, nil
}

// rssFeedImage picks the feed image. Precedence: itunes:image href, then
// the RSS <image><url>, then the href of any other namespaced image
// (googleplay:image, podcast:image, ...).
func rssFeedImage(images []rssImage) string {
	var std, other string
	for _, im := range images {
		switch im.XMLName.Space {
		case nsITunes, nsITunesU:
			if v := strings.TrimSpace(im.Href); v != "" {
				return v
			}
		case "":
			if std == "" {
				std = strings.TrimSpace(im.URL)
			}
		default:
			if other == "" {
				other = strings.TrimSpace(im.Href)
			}
		}
	}
	return firstNonEmpty(std, other)
}

// --- Atom 1.0 ---

type atomFeed struct {
	XMLName xml.Name `xml:"feed"`
	Title   string   `xml:"title"`
	Lang    string   `xml:"http://www.w3.org/XML/1998/namespace lang,attr"`
	// Authors matches <author><name/></author> and <itunes:author>text</itunes:author>.
	Authors    []atomAuthor `xml:"author"`
	ITunesImg  itunesImage  `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd image"`
	ITunesImgU itunesImage  `xml:"http://www.itunes.com/DTDs/Podcast-1.0.dtd image"`
	Logo       string       `xml:"logo"`
	Icon       string       `xml:"icon"`
	ChannelID  string       `xml:"http://www.youtube.com/xml/schemas/2015 channelId"`
	Entries    []atomEntry  `xml:"entry"`
}

type atomEntry struct {
	ID        string     `xml:"id"`
	Title     string     `xml:"title"`
	Links     []atomLink `xml:"link"`
	Summary   string     `xml:"summary"`
	Content   string     `xml:"content"`
	Published string     `xml:"published"`
	Updated   string     `xml:"updated"`

	podcastItem
	youtubeAtomEntry
}

type atomAuthor struct {
	Name string `xml:"name"`
	Text string `xml:",chardata"`
}

type atomLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
	Type string `xml:"type,attr"`
	// Length is the enclosure size in bytes.
	Length string `xml:"length,attr"`
}

func parseAtom(content string) (string, []map[string]any, map[string]any, error) {
	var feed atomFeed
	if err := xml.Unmarshal([]byte(content), &feed); err != nil {
		return "", nil, nil, err
	}
	items := make([]map[string]any, 0, len(feed.Entries))
	for _, entry := range feed.Entries {
		link := ""
		for _, l := range entry.Links {
			if l.Rel == "" || l.Rel == "alternate" {
				link = l.Href
				break
			}
		}
		body := entry.Content
		if body == "" {
			body = entry.Summary
		}
		published := entry.Published
		if published == "" {
			published = entry.Updated
		}
		m := map[string]any{
			"guid":      entry.ID,
			"title":     entry.Title,
			"link":      link,
			"content":   body,
			"published": published,
		}
		for _, l := range entry.Links {
			if l.Rel == "enclosure" && strings.TrimSpace(l.Href) != "" {
				addEnclosure(m, l.Href, l.Type, l.Length)
				break
			}
		}
		addPodcastFields(m, entry.podcastItem)
		addYouTubeAtomFields(m, entry)
		items = append(items, m)
	}
	meta := map[string]any{}
	author := ""
	for _, a := range feed.Authors {
		if v := strings.TrimSpace(a.Name); v != "" {
			author = v
			break
		}
		if author == "" {
			author = strings.TrimSpace(a.Text)
		}
	}
	setIfNotEmpty(meta, "feed_author", author)
	setIfNotEmpty(meta, "feed_language", feed.Lang)
	setIfNotEmpty(meta, "feed_channel_id", feed.ChannelID)
	// Image precedence: itunes:image, logo, icon.
	setIfNotEmpty(meta, "feed_image", firstNonEmpty(feed.ITunesImg.Href, feed.ITunesImgU.Href, feed.Logo, feed.Icon))
	return feed.Title, items, meta, nil
}

// --- JSON Feed 1.1 ---

type jsonFeedDoc struct {
	Version string         `json:"version"`
	Title   string         `json:"title"`
	Items   []jsonFeedItem `json:"items"`
}

type jsonFeedItem struct {
	ID            string `json:"id"`
	URL           string `json:"url"`
	Title         string `json:"title"`
	ContentHTML   string `json:"content_html"`
	ContentText   string `json:"content_text"`
	DatePublished string `json:"date_published"`
}

func parseJSONFeed(content string) (string, []map[string]any, error) {
	var doc jsonFeedDoc
	if err := json.Unmarshal([]byte(content), &doc); err != nil {
		return "", nil, err
	}
	items := make([]map[string]any, 0, len(doc.Items))
	for _, item := range doc.Items {
		body := item.ContentHTML
		if body == "" {
			body = item.ContentText
		}
		items = append(items, map[string]any{
			"guid":      item.ID,
			"title":     item.Title,
			"link":      item.URL,
			"content":   body,
			"published": item.DatePublished,
		})
	}
	return doc.Title, items, nil
}
