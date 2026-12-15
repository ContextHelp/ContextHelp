// Package authors extracts the author(s) of a fetched page: JSON-LD,
// schema.org microdata, <link/a rel=author>, and the meta tags
// (author, article:author, citation_author, twitter:creator). It never
// fetches anything; the capture pipeline feeds it the page it already
// fetched, and a strategy's AuthorResolver feeds it a page it fetched
// itself.
package authors

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/url"
	"strings"

	"golang.org/x/net/html"
)

// Author is an author of a page as the page names them. Platform names the
// network the profile lives on ("medium", "x", ...); empty when the page
// gave none. Handle has no leading "@". Name alone identifies no profile.
type Author struct {
	Name       string
	Handle     string
	ProfileURL string
	Platform   string
}

// MaxAuthors caps the authors one page yields.
const MaxAuthors = 5

// Extract returns the authors of the page served at pageURL, strongest
// signal first, at most MaxAuthors. A page with no author signal
// yields nil.
func Extract(pageURL string, body []byte) []Author {
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return nil
	}
	s := &scan{meta: map[string][]string{}, host: hostOf(pageURL)}
	s.walk(doc)
	s.page = postAuthors(doc, s.host, pageURL)
	return s.authors(pageURL)
}

// Head is a page's head as ibr returns it next to an extraction: its
// <meta> and <link> tags as attribute maps and its JSON-LD script bodies.
type Head struct {
	Meta   []map[string]string `json:"meta"`
	Link   []map[string]string `json:"link"`
	JSONLD []HeadJSONLD        `json:"jsonld"`
}

// HeadJSONLD is one JSON-LD script body of a Head. It reads both forms
// ibr's head is recorded in: {"text": "..."} and the bare string.
type HeadJSONLD struct {
	Text string `json:"text"`
}

// UnmarshalJSON implements json.Unmarshaler.
func (j *HeadJSONLD) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		j.Text = s
		return nil
	}
	var o struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(b, &o); err != nil {
		return err
	}
	j.Text = o.Text
	return nil
}

func hostOf(pageURL string) string {
	if u, err := url.Parse(pageURL); err == nil {
		return strings.ToLower(u.Hostname())
	}
	return ""
}

func isHost(host, apex string) bool { return host == apex || strings.HasSuffix(host, "."+apex) }

// FromHead returns the authors of a page from its head alone; see Extract.
func FromHead(pageURL string, h Head) []Author {
	s := &scan{meta: map[string][]string{}, host: hostOf(pageURL)}
	for _, m := range h.Meta {
		k := strings.ToLower(firstNonEmpty(m["name"], m["property"]))
		if c := strings.TrimSpace(m["content"]); k != "" && c != "" {
			s.meta[k] = append(s.meta[k], c)
		}
	}
	for _, l := range h.Link {
		if relIs(l["rel"], "author") && l["href"] != "" {
			s.relAuthor = append(s.relAuthor, fromString(l["href"]))
		}
	}
	for _, j := range h.JSONLD {
		s.jsonld = append(s.jsonld, parseJSONLD(j.Text)...)
	}
	return s.authors(pageURL)
}

func relIs(rel, want string) bool {
	for _, f := range strings.Fields(strings.ToLower(rel)) {
		if f == want {
			return true
		}
	}
	return false
}

// authors assembles what a scan collected, strongest signal first.
func (s *scan) authors(pageURL string) []Author {
	host := hostOf(pageURL)
	var raw []Author
	raw = append(raw, s.jsonld...)
	raw = append(raw, s.micro...)
	raw = append(raw, s.page...)
	raw = append(raw, s.relAuthor...)
	for _, v := range s.meta["article:author"] {
		raw = append(raw, fromString(v))
	}
	for _, v := range s.meta["citation_author"] {
		raw = append(raw, Author{Name: flipName(v), Platform: platformOfHost(host)})
	}
	for _, v := range s.meta["author"] {
		raw = append(raw, Author{Name: strings.TrimSpace(v)})
	}
	for _, v := range s.meta["twitter:creator"] {
		raw = append(raw, xHandle(v, host))
	}
	if gh := s.meta["octolytics-dimension-user_login"]; len(gh) > 0 {
		raw = append(raw, Author{
			Name: gh[0], Handle: gh[0], Platform: "github",
			ProfileURL: "https://github.com/" + gh[0],
		})
	}
	return Merge(raw)
}

type scan struct {
	host      string
	page      []Author // platform page rules: the post's author block
	meta      map[string][]string
	jsonld    []Author
	micro     []Author
	relAuthor []Author
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func (s *scan) walk(n *html.Node) {
	if n.Type == html.ElementNode {
		s.element(n)
		if attr(n, "itemprop") == "author" && (attr(n, "itemscope") != "" || attr(n, "itemtype") != "") {
			if a, ok := microAuthor(n); ok {
				s.micro = append(s.micro, a)
			}
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		s.walk(c)
	}
}

func (s *scan) element(n *html.Node) {
	switch n.Data {
	case "meta":
		k := strings.ToLower(attr(n, "name"))
		if k == "" {
			k = strings.ToLower(attr(n, "property"))
		}
		if c := strings.TrimSpace(attr(n, "content")); k != "" && c != "" {
			s.meta[k] = append(s.meta[k], c)
		}
	case "link", "a":
		if !hasRel(n, "author") {
			return
		}
		h := attr(n, "href")
		if h == "" {
			return
		}
		a := fromString(h)
		if a.Name == "" && n.Data == "a" {
			a.Name = strings.TrimSpace(text(n))
		}
		s.relAuthor = append(s.relAuthor, a)
	case "script":
		if strings.EqualFold(attr(n, "type"), "application/ld+json") && n.FirstChild != nil {
			s.jsonld = append(s.jsonld, parseJSONLD(n.FirstChild.Data)...)
		}
	}
}

func hasRel(n *html.Node, want string) bool {
	for _, f := range strings.Fields(strings.ToLower(attr(n, "rel"))) {
		if f == want {
			return true
		}
	}
	return false
}

func text(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		b.WriteString(text(c))
	}
	return b.String()
}

// microAuthor reads the name and url props nested in an itemprop=author
// element.
func microAuthor(n *html.Node) (Author, bool) {
	var a Author
	var visit func(*html.Node)
	visit = func(c *html.Node) {
		if c.Type == html.ElementNode {
			switch attr(c, "itemprop") {
			case "name":
				if a.Name == "" {
					a.Name = firstNonEmpty(attr(c, "content"), strings.TrimSpace(text(c)))
				}
			case "url":
				if a.ProfileURL == "" {
					a.ProfileURL = firstNonEmpty(attr(c, "href"), attr(c, "content"))
				}
			}
		}
		for k := c.FirstChild; k != nil; k = k.NextSibling {
			visit(k)
		}
	}
	visit(n)
	if a.Name == "" && a.ProfileURL == "" {
		return a, false
	}
	return classify(a), true
}

func parseJSONLD(raw string) []Author {
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return nil
	}
	var out []Author
	var find func(any)
	find = func(v any) {
		switch t := v.(type) {
		case []any:
			for _, e := range t {
				find(e)
			}
		case map[string]any:
			for _, k := range []string{"author", "creator"} {
				if av, ok := t[k]; ok {
					out = append(out, jsonAuthors(av)...)
				}
			}
			if g, ok := t["@graph"]; ok {
				find(g)
			}
			// A profile page's author is the profile's own person.
			if t["@type"] == "ProfilePage" {
				if me, ok := t["mainEntity"]; ok {
					out = append(out, jsonAuthors(me)...)
				}
			}
		}
	}
	find(v)
	return out
}

func jsonAuthors(v any) []Author {
	switch t := v.(type) {
	case string:
		return []Author{fromString(t)}
	case []any:
		var out []Author
		for _, e := range t {
			out = append(out, jsonAuthors(e)...)
		}
		return out
	case map[string]any:
		a := Author{}
		a.Name, _ = t["name"].(string)
		a.ProfileURL, _ = t["url"].(string)
		if a.ProfileURL == "" {
			a.ProfileURL, _ = t["@id"].(string)
		}
		if !strings.HasPrefix(a.ProfileURL, "http") {
			a.ProfileURL = ""
		}
		if a.Name == "" && a.ProfileURL == "" {
			return nil
		}
		return []Author{classify(a)}
	}
	return nil
}

// fromString reads a profile URL or a plain name.
func fromString(s string) Author {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		return classify(Author{ProfileURL: s})
	}
	if strings.HasPrefix(s, "/") {
		return Author{}
	}
	return Author{Name: s}
}

func xHandle(v, pageHost string) Author {
	h := strings.TrimPrefix(strings.TrimSpace(v), "@")
	if h == "" {
		return Author{}
	}
	a := Author{Handle: h, ProfileURL: "https://x.com/" + h}
	// On X itself the creator tag names the post's author; elsewhere it is
	// the author's X account, which the page's own platform does not own.
	if pageHost == "x.com" || strings.HasSuffix(pageHost, ".x.com") ||
		pageHost == "twitter.com" || strings.HasSuffix(pageHost, ".twitter.com") {
		a.Platform = "x"
	}
	return a
}

// profileRule maps a profile-URL host to a platform and how its handle
// sits in the path.
type profileRule struct {
	platform string
	// prefix is the path form that carries the handle: "@" (the first
	// segment starts with it) or a literal first segment ("in",
	// "channel"); "" takes the first segment as is.
	prefix string
}

var profileHosts = map[string]profileRule{
	"medium.com":       {"medium", "@"},
	"substack.com":     {"substack", "@"},
	"www.substack.com": {"substack", "@"},
	"x.com":            {"x", ""},
	"www.x.com":        {"x", ""},
	"twitter.com":      {"x", ""},
	"www.twitter.com":  {"x", ""},
	"youtube.com":      {"youtube", "@"},
	"www.youtube.com":  {"youtube", "@"},
	"linkedin.com":     {"linkedin", "in"},
	"www.linkedin.com": {"linkedin", "in"},
	"github.com":       {"github", ""},
	"www.github.com":   {"github", ""},
}

// classify derives Platform and Handle from a profile URL.
func classify(a Author) Author {
	u, err := url.Parse(a.ProfileURL)
	if err != nil || u.Host == "" {
		return a
	}
	host := strings.ToLower(u.Hostname())
	rule, ok := profileHosts[host]
	if !ok && strings.HasSuffix(host, ".medium.com") {
		rule, ok = profileHosts["medium.com"], true
	}
	if !ok {
		return a
	}
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	first := segs[0]
	var handle string
	switch {
	case rule.prefix == "@" && strings.HasPrefix(first, "@"):
		handle = strings.TrimPrefix(first, "@")
	case rule.platform == "youtube" && first == "channel" && len(segs) > 1:
		handle = segs[1]
	case rule.prefix == "in" && first == "in" && len(segs) > 1:
		handle = segs[1]
	case rule.prefix == "" && first != "" && !strings.Contains(first, "."):
		handle = first
	}
	if handle != "" && !IsReservedHandle(rule.platform, handle) {
		a.Platform, a.Handle = rule.platform, handle
	}
	return a
}

func platformOfHost(host string) string {
	if host == "arxiv.org" || strings.HasSuffix(host, ".arxiv.org") {
		return "arxiv"
	}
	return ""
}

// flipName turns the "Last, First" of citation_author into "First Last".
func flipName(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, ","); i > 0 {
		return strings.TrimSpace(s[i+1:]) + " " + strings.TrimSpace(s[:i])
	}
	return s
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// Merge drops empties and duplicates, folding a name-only author into the
// profiled one that carries the same name.
func Merge(raw []Author) []Author {
	var out []Author
	for _, a := range raw {
		if a.Name == "" && a.Handle == "" && a.ProfileURL == "" {
			continue
		}
		dup := false
		for i := range out {
			if same(out[i], a) {
				if out[i].ProfileURL == "" {
					out[i].ProfileURL = a.ProfileURL
				}
				if out[i].Handle == "" {
					out[i].Handle = a.Handle
				}
				if out[i].Platform == "" {
					out[i].Platform = a.Platform
				}
				if out[i].Name == "" {
					out[i].Name = a.Name
				}
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, a)
		}
		if len(out) == MaxAuthors {
			break
		}
	}
	return out
}

func same(a, b Author) bool {
	if a.Handle != "" && b.Handle != "" {
		return strings.EqualFold(a.Handle, b.Handle) && (a.Platform == b.Platform || a.Platform == "" || b.Platform == "")
	}
	if a.ProfileURL != "" && a.ProfileURL == b.ProfileURL {
		return true
	}
	return a.Name != "" && strings.EqualFold(a.Name, b.Name)
}

// postAuthors reads the author of the post a platform page shows, from its
// own post block: never the first avatar or profile link of the page, which
// is the logged-in viewer's in the navigation, nor another post's in a
// thread. The page URL's status or activity decides which post is meant.
func postAuthors(doc *html.Node, host, pageURL string) []Author {
	u, err := url.Parse(pageURL)
	if err != nil {
		return nil
	}
	switch {
	case isHost(host, "x.com") || isHost(host, "twitter.com"):
		return xPostAuthor(doc, u)
	case isHost(host, "linkedin.com"):
		return linkedInPostAuthor(doc, u)
	}
	return nil
}

// xPostAuthor: the handle in a /<handle>/status/<id> URL first; else, for
// /i/web/status/<id> and /i/status/<id>, the author of the article of that
// status inside the page's main column (the article's own status link names
// its author).
func xPostAuthor(doc *html.Node, u *url.URL) []Author {
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	handle, id := "", ""
	for i, sg := range segs {
		if sg == "status" && i+1 < len(segs) && isDigits(segs[i+1]) {
			id = segs[i+1]
			if i >= 1 {
				handle = segs[i-1]
			}
		}
	}
	if id == "" {
		return nil
	}
	if handle != "" && handle != "web" && !IsReservedHandle("x", handle) {
		return []Author{xAuthor(handle)}
	}
	root := findFirst(doc, func(n *html.Node) bool { return n.Type == html.ElementNode && n.Data == "main" })
	if root == nil {
		root = doc
	}
	var out []Author
	walkNodes(root, func(n *html.Node) bool {
		if len(out) > 0 {
			return false
		}
		if n.Type != html.ElementNode || n.Data != "article" || attr(n, "data-testid") != "tweet" {
			return true
		}
		if h, aid := statusLink(n); aid == id && h != "" && !IsReservedHandle("x", h) {
			out = []Author{xAuthor(h)}
			return false
		}
		return false // an article is not searched for nested articles
	})
	return out
}

func xAuthor(h string) Author {
	return Author{Handle: h, Platform: "x", ProfileURL: "https://x.com/" + h}
}

// statusLink returns the handle and id of the first /<handle>/status/<id>
// link in n.
func statusLink(n *html.Node) (handle, id string) {
	a := findFirst(n, func(c *html.Node) bool {
		if c.Type != html.ElementNode || c.Data != "a" {
			return false
		}
		p := strings.Split(strings.Trim(attr(c, "href"), "/"), "/")
		return len(p) == 3 && p[1] == "status" && isDigits(p[2])
	})
	if a == nil {
		return "", ""
	}
	p := strings.Split(strings.Trim(attr(a, "href"), "/"), "/")
	return p[0], p[2]
}

// linkedInPostAuthor finds the post's actor on a LinkedIn page without
// reading any language text, from the page's own structure:
//
//  1. the post's reactions bar, the element whose data-testid ends in the
//     page URL's post urn (urn:li:activity|ugcPost|share:<id>); a URL with
//     no id accepts the page's single ReactionFacepileCollection-urn bar.
//     The post is the lowest ancestor of that bar holding a profile link
//     outside every comment subtree and holding no navigation;
//  2. else the update-card-focus container (the actor's header block);
//  3. only as a last resort, the container of a heading starting with
//     "Feed post" (English).
//
// Inside the post the actor is the first avatar profile link (one holding
// an image: a repost header's plain-text link is skipped), else the first
// profile link, never one inside a comment subtree (componentkey
// replaceableComment_ / CommentComponentReference_, data-id urn:li:comment)
// and never the navigation's. A page with no post credits nobody.
func linkedInPostAuthor(doc *html.Node, u *url.URL) []Author {
	container := linkedInPostContainer(doc, postURNs(u))
	if container == nil {
		slog.Debug("authors: no post container on a linkedin.com page", "path", u.Path)
		return nil
	}
	var first, avatar *Author
	walkNodes(container, func(n *html.Node) bool {
		if avatar != nil || isCommentSubtree(n) {
			return false
		}
		if a, ok := profileLink(n); ok {
			if first == nil {
				c := a
				first = &c
			}
			if hasImage(n) {
				c := a
				avatar = &c
			}
		}
		return true
	})
	switch {
	case avatar != nil:
		return []Author{*avatar}
	case first != nil:
		return []Author{*first}
	}
	slog.Debug("authors: no profile link in the linkedin.com post container", "path", u.Path)
	return nil
}

// hasImage reports whether n holds an avatar: an image, figure or svg.
func hasImage(n *html.Node) bool {
	return findFirst(n, func(c *html.Node) bool {
		return c.Type == html.ElementNode && (c.Data == "img" || c.Data == "figure" || c.Data == "svg")
	}) != nil
}

const facepilePrefix = "ReactionFacepileCollection-urn:li:activity:"

func linkedInPostContainer(doc *html.Node, urns []string) *html.Node {
	var marker *html.Node
	if len(urns) > 0 {
		marker = findFirst(doc, func(n *html.Node) bool {
			if n.Type != html.ElementNode {
				return false
			}
			id := attr(n, "data-testid")
			for _, urn := range urns {
				if id != "" && strings.HasSuffix(id, urn) {
					return true
				}
			}
			return false
		})
	} else {
		// No id in the URL: a page with exactly one reactions bar is one post.
		var bars []*html.Node
		walkNodes(doc, func(n *html.Node) bool {
			if n.Type == html.ElementNode && strings.HasPrefix(attr(n, "data-testid"), facepilePrefix) {
				bars = append(bars, n)
			}
			return true
		})
		if len(bars) == 1 {
			marker = bars[0]
		}
	}
	for a := marker; a != nil; a = a.Parent {
		if holdsPostLink(a) {
			if holdsNavigation(a) {
				break // reached past the post into the page chrome
			}
			return a
		}
	}
	if card := findFirst(doc, func(n *html.Node) bool {
		return n.Type == html.ElementNode && strings.HasPrefix(attr(n, "componentkey"), "update-card-focus")
	}); card != nil {
		return card
	}
	h2 := findFirst(doc, func(n *html.Node) bool {
		return n.Type == html.ElementNode && n.Data == "h2" && strings.HasPrefix(strings.TrimSpace(text(n)), "Feed post")
	})
	if h2 == nil {
		return nil
	}
	return h2.Parent
}

// postURNs reads the post ids of a LinkedIn URL as the urn suffixes a
// reactions bar's testid ends with: urn:li:activity|ugcPost|share:<id> in a
// feed/update path, or activity-|ugcPost-|share-<id> in a /posts/ slug.
func postURNs(u *url.URL) []string {
	var out []string
	for _, kind := range []string{"activity", "ugcPost", "share"} {
		if i := strings.Index(u.Path, "urn:li:"+kind+":"); i >= 0 {
			if id := leadingDigits(u.Path[i+len("urn:li:"+kind+":"):]); id != "" {
				out = append(out, "urn:li:"+kind+":"+id)
			}
		}
		if i := strings.LastIndex(u.Path, kind+"-"); i >= 0 {
			if id := leadingDigits(u.Path[i+len(kind)+1:]); id != "" {
				out = append(out, "urn:li:"+kind+":"+id)
			}
		}
	}
	return out
}

func leadingDigits(s string) string {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return s[:n]
}

// isCommentSubtree reports whether n is the root of a comment: the
// subtrees the actor search never enters.
func isCommentSubtree(n *html.Node) bool {
	if n.Type != html.ElementNode {
		return false
	}
	ck := attr(n, "componentkey")
	return strings.HasPrefix(ck, "replaceableComment_") || strings.HasPrefix(ck, "CommentComponentReference_") ||
		strings.HasPrefix(attr(n, "data-id"), "urn:li:comment")
}

// profileLink returns the LinkedIn profile an anchor links to.
func profileLink(n *html.Node) (Author, bool) {
	if n.Type != html.ElementNode || n.Data != "a" {
		return Author{}, false
	}
	a := classify(Author{ProfileURL: attr(n, "href")})
	if a.Platform != "linkedin" {
		return Author{}, false
	}
	a.Name = profileLabelName(n)
	return a, true
}

// holdsPostLink reports whether n holds a profile link outside every
// comment subtree.
func holdsPostLink(n *html.Node) bool {
	found := false
	walkNodes(n, func(c *html.Node) bool {
		if found || isCommentSubtree(c) {
			return false
		}
		if _, ok := profileLink(c); ok {
			found = true
		}
		return !found
	})
	return found
}

// holdsNavigation reports whether n holds the page's navigation chrome.
func holdsNavigation(n *html.Node) bool {
	return findFirst(n, func(c *html.Node) bool {
		return c.Type == html.ElementNode && (c.Data == "nav" || c.Data == "header" ||
			attr(c, "role") == "navigation" || attr(c, "role") == "banner")
	}) != nil
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// findFirst returns the first node under n (document order) that match accepts.
func findFirst(n *html.Node, match func(*html.Node) bool) *html.Node {
	var found *html.Node
	walkNodes(n, func(c *html.Node) bool {
		if found != nil {
			return false
		}
		if match(c) {
			found = c
			return false
		}
		return true
	})
	return found
}

// walkNodes visits n and its descendants in document order; visit returns
// false to skip a node's children.
func walkNodes(n *html.Node, visit func(*html.Node) bool) {
	if !visit(n) {
		return
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		walkNodes(c, visit)
	}
}

// IsReservedHandle reports whether name is a platform path segment that
// names no account (X routes, GitHub site sections), not a handle.
func IsReservedHandle(platform, name string) bool {
	switch platform {
	case "x":
		switch strings.ToLower(name) {
		case "search", "explore", "i", "home", "notifications", "messages", "compose",
			"settings", "login", "signup", "tos", "privacy", "about", "intent", "share", "hashtag":
			return true
		}
	case "github":
		switch strings.ToLower(name) {
		case "orgs", "organizations", "settings", "login", "logout", "join", "signup", "about", "pricing",
			"features", "explore", "topics", "trending", "marketplace", "sponsors", "notifications",
			"issues", "pulls", "search", "new", "intent", "home", "i", "apps", "enterprise", "customer-stories",
			"collections", "events", "readme", "security", "site", "contact", "git-guides", "codespaces":
			return true
		}
	}
	return false
}

// profileLabelName reads "Name" from the "View Name's profile" label (or
// alt text) LinkedIn puts on a profile link's avatar.
func profileLabelName(n *html.Node) string {
	var name string
	var visit func(*html.Node)
	visit = func(c *html.Node) {
		if name != "" {
			return
		}
		if c.Type == html.ElementNode {
			l := firstNonEmpty(attr(c, "aria-label"), attr(c, "alt"))
			if rest, ok := strings.CutPrefix(l, "View "); ok {
				for _, suffix := range []string{"\u2019s profile", "'s profile"} {
					if v, ok := strings.CutSuffix(rest, suffix); ok {
						name = strings.TrimSpace(v)
						return
					}
				}
			}
		}
		for k := c.FirstChild; k != nil; k = k.NextSibling {
			visit(k)
		}
	}
	visit(n)
	return name
}
