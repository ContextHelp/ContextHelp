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
		{"ref", "https://example.com/a?ref=home", "https://example.com/a"},
		{"ref_src", "https://example.com/a?ref_src=twsrc", "https://example.com/a"},
		{"s and t", "https://example.com/a?s=20&t=abc", "https://example.com/a"},
		{"trk", "https://example.com/a?trk=public", "https://example.com/a"},
		{"trackingId", "https://example.com/a?trackingId=zz", "https://example.com/a"},
		{"rcm", "https://example.com/a?rcm=ACo", "https://example.com/a"},
		{"si", "https://example.com/a?si=abc", "https://example.com/a"},
		{"source", "https://example.com/a?source=rss", "https://example.com/a"},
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
		{"medium source", "https://medium.com/@jane/a-post-1a2b3c?source=rss-123", "https://medium.com/@jane/a-post-1a2b3c"},
		{"substack r and utm", "https://jane.substack.com/p/hello?r=2abc&utm_campaign=post", "https://jane.substack.com/p/hello"},
		{"x vs twitter", "https://x.com/jack/status/1234567890", "https://twitter.com/jack/status/1234567890"},
		{"x mobile twitter", "https://mobile.twitter.com/jack/status/1234567890?s=20", "https://x.com/jack/status/1234567890"},
		{"x www", "https://www.x.com/jack/status/1234567890/", "https://x.com/jack/status/1234567890"},
		{"x i/web", "https://x.com/i/web/status/1234567890", "https://x.com/jack/status/1234567890"},
		{"x i/status", "https://x.com/i/status/1234567890", "https://x.com/jack/status/1234567890"},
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
