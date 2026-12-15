package service

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func keyOf(source string) string {
	return postKey(&storage.KnowledgeObject{ID: "id-" + source, Source: source})
}

// Each row is one post however it was reached; each pair of keys must be
// equal.
func TestPostKey_SamePost(t *testing.T) {
	for _, tc := range []struct{ name, a, b string }{
		{"utm", "https://example.com/a?utm_source=tw&utm_medium=x", "https://example.com/a"},
		{"fbclid", "https://example.com/a?fbclid=AbC", "https://example.com/a"},
		{"gclid", "https://example.com/a?gclid=1", "https://example.com/a"},
		{"mc", "https://example.com/a?mc_cid=1&mc_eid=2", "https://example.com/a"},
		{"x ref_src on a profile", "https://x.com/jack?ref_src=twsrc", "https://x.com/jack"},
		{"x s and t", "https://x.com/jack?s=20&t=abc", "https://x.com/jack"},
		{"youtube t and si", "https://youtu.be/abc?t=30&si=zz", "https://youtu.be/abc"},
		{"youtube t on watch", "https://www.youtube.com/watch?v=abc&t=30s", "https://youtube.com/watch?v=abc"},
		{"trk", "https://example.com/a?trk=public", "https://example.com/a"},
		{"trackingId", "https://example.com/a?trackingId=zz", "https://example.com/a"},
		{"rcm", "https://example.com/a?rcm=ACo", "https://example.com/a"},
		{"igshid", "https://example.com/a?igshid=1", "https://example.com/a"},
		{"case of a tracking name", "https://example.com/a?UTM_Source=1&TrackingID=2", "https://example.com/a"},
		{"param order", "https://example.com/a?b=2&c=3", "https://example.com/a?c=3&b=2"},
		{"www vs apex", "https://www.example.com/a", "https://example.com/a"},
		{"mobile host", "https://m.example.com/a", "https://example.com/a"},
		{"mobile. host", "https://mobile.example.com/a", "https://example.com/a"},
		{"host case", "https://EXAMPLE.com/a", "https://example.com/a"},
		{"fragment", "https://example.com/a#section", "https://example.com/a"},
		{"trailing slash", "https://example.com/a/", "https://example.com/a"},
		{"default port", "https://example.com:443/a", "https://example.com/a"},
		{"scheme", "http://example.com/a", "https://example.com/a"},
		{"youtube keeps v, drops si", "https://www.youtube.com/watch?v=abc&si=zz", "https://youtube.com/watch?v=abc"},
		{"medium source and ref", "https://medium.com/@jane/a-post-1a2b3c?source=rss-123&ref=x", "https://medium.com/@jane/a-post-1a2b3c"},
		{"medium subdomain source", "https://jane.medium.com/a-post-1a2b3c?source=rss", "https://jane.medium.com/a-post-1a2b3c"},
		{"substack r and utm", "https://jane.substack.com/p/hello?r=2abc&utm_campaign=post", "https://jane.substack.com/p/hello"},
		{"x vs twitter", "https://x.com/jack/status/1234567890", "https://twitter.com/jack/status/1234567890"},
		{"x mobile twitter", "https://mobile.twitter.com/jack/status/1234567890?s=20", "https://x.com/jack/status/1234567890"},
		{"x www", "https://www.x.com/jack/status/1234567890/", "https://x.com/jack/status/1234567890"},
		{"x i/web", "https://x.com/i/web/status/1234567890", "https://x.com/jack/status/1234567890"},
		{"x i/status", "https://x.com/i/status/1234567890", "https://x.com/jack/status/1234567890"},
		{"x photo suffix", "https://x.com/jack/status/1234567890/photo/1", "https://x.com/jack/status/1234567890"},
		{"x video suffix", "https://twitter.com/jack/status/1234567890/video/2?s=20", "https://x.com/jack/status/1234567890"},
		{"x analytics suffix", "https://x.com/jack/status/1234567890/analytics", "https://x.com/jack/status/1234567890"},
		{"x i/web with suffix", "https://x.com/i/web/status/1234567890/photo/1", "https://x.com/jack/status/1234567890"},
		{"x another handle spelling", "https://x.com/JACK/status/1234567890", "https://x.com/jack/status/1234567890"},
		{"linkedin posts vs feed update", "https://www.linkedin.com/posts/jane-doe_hello-activity-7100000000000000000-AbCd?trk=x", "https://www.linkedin.com/feed/update/urn:li:activity:7100000000000000000/"},
		{"linkedin ugcPost", "https://www.linkedin.com/feed/update/urn:li:ugcPost:7200000000000000000", "https://linkedin.com/posts/jane_x-ugcPost-7200000000000000000-Zz9_"},
	} {
		if a, b := keyOf(tc.a), keyOf(tc.b); a != b || a == "" {
			t.Errorf("%s: %q -> %q, %q -> %q: want one post", tc.name, tc.a, a, tc.b, b)
		}
	}
}

func TestPostKey_DifferentPosts(t *testing.T) {
	for _, tc := range []struct{ name, a, b string }{
		{"youtube v", "https://youtube.com/watch?v=aaa", "https://youtube.com/watch?v=bbb"},
		{"hn id", "https://news.ycombinator.com/item?id=1", "https://news.ycombinator.com/item?id=2"},
		{"path", "https://example.com/a", "https://example.com/b"},
		{"host", "https://example.com/a", "https://example.org/a"},
		{"x ids", "https://x.com/jack/status/1", "https://x.com/jack/status/2"},
		{"x status vs profile", "https://x.com/jack/status/1", "https://x.com/jack"},
		{"linkedin ids", "https://www.linkedin.com/feed/update/urn:li:activity:71", "https://www.linkedin.com/feed/update/urn:li:activity:72"},
		{"meaningful param", "https://example.com/a?page=2", "https://example.com/a?page=3"},
		{"phpBB topic", "https://forum.example.com/viewtopic.php?f=2&t=123", "https://forum.example.com/viewtopic.php?f=2&t=124"},
		{"vBulletin thread", "https://forum.example.com/showthread.php?t=1", "https://forum.example.com/showthread.php?t=2"},
		{"github ref", "https://github.com/o/r/blob/x/README.md?ref=main", "https://github.com/o/r/blob/x/README.md?ref=dev"},
		{"generic s", "https://example.com/a?s=1", "https://example.com/a?s=2"},
		{"generic source", "https://example.com/a?source=a", "https://example.com/a?source=b"},
		{"generic r", "https://example.com/a?r=1", "https://example.com/a?r=2"},
		{"x status vs its photo of another post", "https://x.com/jack/status/1/photo/1", "https://x.com/jack/status/2/photo/1"},
	} {
		if a, b := keyOf(tc.a), keyOf(tc.b); a == b {
			t.Errorf("%s: %q and %q share key %q", tc.name, tc.a, tc.b, a)
		}
	}
}

func TestPostKey_ObjectWithoutSourceIsItsOwnPost(t *testing.T) {
	a := postKey(&storage.KnowledgeObject{ID: "a"})
	b := postKey(&storage.KnowledgeObject{ID: "b"})
	if a == "" || a == b {
		t.Fatalf("keys %q %q", a, b)
	}
}

// The canonical URL the capture stored beats the URL it was fetched at:
// the ibr head's rel=canonical link, else og:url.
func TestPostKey_CanonicalFromTheCapturedHead(t *testing.T) {
	plain := &storage.KnowledgeObject{ID: "p", Source: "https://example.com/story"}
	viaLink := &storage.KnowledgeObject{ID: "l", Source: "https://example.com/story?id=77&view=amp", Metadata: map[string]any{
		"ibr_head": map[string]any{"link": []any{
			map[string]any{"rel": "author", "href": "https://example.com/jane"},
			map[string]any{"rel": "Canonical nofollow", "href": "https://example.com/story"},
		}},
	}}
	viaOG := &storage.KnowledgeObject{ID: "o", Source: "https://short.example/x1", Metadata: map[string]any{
		"ibr_head": map[string]any{"meta": []any{map[string]any{"property": "og:url", "content": "https://www.example.com/story/"}}},
	}}
	k := postKey(plain)
	if postKey(viaLink) != k || postKey(viaOG) != k {
		t.Fatalf("keys %q %q %q", k, postKey(viaLink), postKey(viaOG))
	}
	// A canonical that is a platform post resolves to its id.
	xs := &storage.KnowledgeObject{ID: "x", Source: "https://t.co/abc", Metadata: map[string]any{
		"ibr_head": map[string]any{"link": []any{map[string]any{"rel": "canonical", "href": "https://twitter.com/jack/status/99"}}},
	}}
	if postKey(xs) != keyOf("https://x.com/jack/status/99") {
		t.Fatalf("x canonical: %q", postKey(xs))
	}
}

// A canonical or og:url that says nothing about the page, a site root on a
// page that is not the root, must not merge two posts into one.
func TestPostKey_RootCanonicalIsIgnored(t *testing.T) {
	root := func(id, source string) *storage.KnowledgeObject {
		return &storage.KnowledgeObject{ID: id, Source: source, Metadata: map[string]any{"ibr_head": map[string]any{
			"link": []any{map[string]any{"rel": "canonical", "href": "https://example.com/"}},
			"meta": []any{map[string]any{"property": "og:url", "content": "https://example.com"}},
		}}}
	}
	a, b := postKey(root("a", "https://example.com/p/one")), postKey(root("b", "https://example.com/p/two"))
	if a == b || a != keyOf("https://example.com/p/one") {
		t.Fatalf("root canonical merged posts: %q %q", a, b)
	}
	// A root canonical on a page that is itself the root is fine.
	if postKey(root("r", "https://example.com/")) != keyOf("https://example.com/") {
		t.Fatal("root page lost its own key")
	}
	// A bad canonical falls through to a good og:url.
	viaOG := &storage.KnowledgeObject{ID: "o", Source: "https://example.com/p/one?utm_source=x", Metadata: map[string]any{"ibr_head": map[string]any{
		"link": []any{map[string]any{"rel": "canonical", "href": "https://example.com/"}},
		"meta": []any{map[string]any{"property": "og:url", "content": "https://example.com/p/one"}},
	}}}
	if postKey(viaOG) != keyOf("https://example.com/p/one") {
		t.Fatalf("og:url not used after a root canonical: %q", postKey(viaOG))
	}
}

// A relative canonical is resolved against the page's own URL, so the same
// relative path on two sites is two pages; one that is not http(s) is
// ignored.
func TestPostKey_RelativeCanonicalResolvesAgainstTheSource(t *testing.T) {
	rel := func(id, source, href string) *storage.KnowledgeObject {
		return &storage.KnowledgeObject{ID: id, Source: source, Metadata: map[string]any{"ibr_head": map[string]any{
			"link": []any{map[string]any{"rel": "canonical", "href": href}},
		}}}
	}
	a := postKey(rel("a", "https://a.example/x?utm_source=1", "/post/1"))
	b := postKey(rel("b", "https://b.example/y", "/post/1"))
	if a == b {
		t.Fatalf("relative canonicals collided: %q", a)
	}
	if a != keyOf("https://a.example/post/1") {
		t.Fatalf("relative canonical not resolved: %q", a)
	}
	for _, bad := range []string{"mailto:a@b.c", "javascript:void(0)", "ftp://a.example/x"} {
		got := postKey(rel("c", "https://a.example/page", bad))
		if got != keyOf("https://a.example/page") {
			t.Errorf("canonical %q used: %q", bad, got)
		}
	}
}

// One LinkedIn post can be named by an activity id and a ugcPost id; a
// head that carries the canonical makes both captures one post. A URL
// alone cannot tell the two ids apart, so two captures that name the post
// by different ids with no head stay two (documented limit).
func TestPostKey_LinkedInHeadUnifiesIDs(t *testing.T) {
	withHead := &storage.KnowledgeObject{ID: "h", Source: "https://www.linkedin.com/feed/update/urn:li:ugcPost:222/", Metadata: map[string]any{
		"ibr_head": map[string]any{"link": []any{map[string]any{"rel": "canonical", "href": "https://www.linkedin.com/feed/update/urn:li:activity:111/"}}},
	}}
	if postKey(withHead) != keyOf("https://www.linkedin.com/posts/jane_x-activity-111-Zz9_") {
		t.Fatalf("head canonical not used: %q", postKey(withHead))
	}
	if keyOf("https://www.linkedin.com/feed/update/urn:li:ugcPost:222/") == keyOf("https://www.linkedin.com/feed/update/urn:li:activity:111/") {
		t.Fatal("ids with no head must stay distinct: they are not provably one post")
	}
}
