package authors

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Excerpts of pages recorded through ibr while logged in (the author
// block of a post, the JSON-LD of a profile); everything else of the
// recorded pages is trimmed away.
func recording(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "recordings", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// x_post_page.html / linkedin_post_page.html are full-page frames: real
// recorded post blocks inside the page's nav (the logged-in viewer, a
// neutral placeholder) and, for X, a parent post of the thread. The
// viewer and the parent must never be credited.
func TestExtract_XFocalPostAuthorNotViewerNotParent(t *testing.T) {
	page := recording(t, "x_post_page.html")
	want := Author{Handle: "jack", Platform: "x", ProfileURL: "https://x.com/jack"}
	for _, u := range []string{
		"https://x.com/jack/status/20",    // the URL names the author
		"https://x.com/i/web/status/20",   // it does not: the focal article does
		"https://twitter.com/i/status/20", // other host and path form
	} {
		got := Extract(u, page)
		if len(got) != 1 || got[0] != want {
			t.Errorf("%s: got %+v want %+v", u, got, want)
		}
	}
}

// In a reply thread the page URL's status is the focal post: a URL naming
// the parent's status credits the parent, never the other way round.
func TestExtract_XThreadFollowsThePageStatus(t *testing.T) {
	got := Extract("https://x.com/i/web/status/19", recording(t, "x_post_page.html"))
	if len(got) != 1 || got[0].Handle != "parent_example" {
		t.Fatalf("got %+v", got)
	}
}

// A page that is no post (a profile, a status that is not on the page)
// takes no author from the DOM: the viewer's avatar in the nav is not one.
func TestExtract_XPageWithoutItsPostCreditsNobody(t *testing.T) {
	page := recording(t, "x_post_page.html")
	for _, u := range []string{"https://x.com/jack", "https://x.com/i/web/status/999", "https://x.com/home"} {
		if got := Extract(u, page); len(got) != 0 {
			t.Errorf("%s: credited %+v", u, got)
		}
	}
}

func TestExtract_LinkedInPostAuthorNotViewerNotCommenter(t *testing.T) {
	u := "https://www.linkedin.com/feed/update/urn:li:activity:7411490079984250880"
	got := Extract(u, recording(t, "linkedin_post_page.html"))
	want := Author{Name: "Satya Nadella", Handle: "satyanadella", Platform: "linkedin", ProfileURL: "https://www.linkedin.com/in/satyanadella/"}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

// Without a post container (a profile page) the first /in/ link is the
// viewer's nav entry, not an author.
func TestExtract_LinkedInPageWithoutPostCreditsNobody(t *testing.T) {
	page := []byte(`<header><nav><a href="https://www.linkedin.com/in/viewer-example/"></a></nav></header><main><h1>Someone</h1></main>`)
	if got := Extract("https://www.linkedin.com/in/someone/", page); len(got) != 0 {
		t.Fatalf("credited %+v", got)
	}
}

// The recorded head carries its JSON-LD as plain strings; the profile's
// owner is the ProfilePage's main entity.
func TestFromHead_XProfileOwnerFromProfilePageJSONLD(t *testing.T) {
	var h Head
	if err := json.Unmarshal(recording(t, "x_profile_head.json"), &h); err != nil {
		t.Fatal(err)
	}
	got := FromHead("https://x.com/jack", h)
	want := Author{Name: "jack", Handle: "jack", Platform: "x", ProfileURL: "https://x.com/jack"}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

// A page that is not on the platform does not borrow its author rules.
func TestExtract_PlatformRulesNeedThePlatformHost(t *testing.T) {
	if got := Extract("https://example.com/i/web/status/20", recording(t, "x_post_page.html")); len(got) != 0 {
		t.Fatalf("x rule fired off x.com: %+v", got)
	}
	if got := Extract("https://example.com/p", recording(t, "linkedin_post_page.html")); len(got) != 0 {
		t.Fatalf("linkedin rule fired off linkedin.com: %+v", got)
	}
}

// The URL names the author, so even a page without the post (the viewer's
// home timeline shell) credits that handle and nobody else.
func TestExtract_XStatusURLNamesTheAuthorWithoutTheDOM(t *testing.T) {
	shell := []byte(`<header><nav><div data-testid="UserAvatar-Container-viewer_example"></div></nav></header><main></main>`)
	got := Extract("https://x.com/jack/status/20", shell)
	if len(got) != 1 || got[0].Handle != "jack" {
		t.Fatalf("got %+v", got)
	}
}

// LinkedIn: the post is the container carrying the page URL's activity id,
// whatever language its headings are in; a repost header's plain-text link
// is skipped for the actor's avatar link, and another post's actor, the
// nav's viewer and a commenter are never credited. (linkedin_urn_frame.html
// is built for the tests: the real recording has no such container.)
func TestExtract_LinkedInPostByActivityURN(t *testing.T) {
	page := recording(t, "linkedin_urn_frame.html")
	for u, want := range map[string]string{
		"https://www.linkedin.com/feed/update/urn:li:activity:111":         "author-example",
		"https://www.linkedin.com/posts/someone_a-title-activity-111-AbCd": "author-example",
		"https://www.linkedin.com/feed/update/urn:li:activity:222":         "other-example",
	} {
		got := Extract(u, page)
		if len(got) != 1 || got[0].Handle != want || got[0].Name != "Author Example" && want == "author-example" {
			t.Errorf("%s: got %+v want handle %s", u, got, want)
		}
	}
}

// An activity id the page does not carry, and no heading to fall back on,
// credits nobody.
func TestExtract_LinkedInUnknownActivityCreditsNobody(t *testing.T) {
	got := Extract("https://www.linkedin.com/feed/update/urn:li:activity:999", recording(t, "linkedin_urn_frame.html"))
	if len(got) != 0 {
		t.Fatalf("credited %+v", got)
	}
}

// The heading fallback matches by prefix, not the exact English text.
func TestExtract_LinkedInHeadingFallbackMatchesByPrefix(t *testing.T) {
	page := []byte(`<header><nav><a href="https://www.linkedin.com/in/viewer-example/"><img alt="v"></a></nav></header>
<main><div><h2><span>Feed post number 1</span></h2><a href="https://www.linkedin.com/in/author-example/"><img alt="a"></a></div></main>`)
	got := Extract("https://www.linkedin.com/feed/update/urn:li:activity:5", page)
	if len(got) != 1 || got[0].Handle != "author-example" {
		t.Fatalf("got %+v", got)
	}
}
