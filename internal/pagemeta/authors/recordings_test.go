package authors

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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

// LinkedIn (real page structure, see the fixture's note): the post is found
// from the reactions bar's activity urn, with no language text involved;
// the actor is the first avatar profile link outside the comment subtrees,
// so neither the commenters who precede it in this frame nor the nav's
// viewer is credited.
func TestExtract_LinkedInPostFoundByItsActivityURN(t *testing.T) {
	page := recording(t, "linkedin_post_structure.html")
	want := Author{Name: "Satya Nadella", Handle: "satyanadella", Platform: "linkedin", ProfileURL: "https://www.linkedin.com/in/satyanadella/"}
	for _, u := range []string{
		"https://www.linkedin.com/feed/update/urn:li:activity:7411490079984250880",
		"https://www.linkedin.com/posts/satyanadella_looking-ahead-to-2026-activity-7411490079984250880-Vb5v",
	} {
		if got := Extract(u, page); len(got) != 1 || got[0] != want {
			t.Errorf("%s: got %+v want %+v", u, got, want)
		}
	}
}

// Without the heading and the card fallbacks the reactions bar alone has to
// find the post: by the URL's id, or, with no id, as the page's only bar.
func TestExtract_LinkedInReactionsBarAloneFindsThePost(t *testing.T) {
	page := strings.ReplaceAll(string(recording(t, "linkedin_post_structure.html")), "update-card-focus", "x-card")
	for _, u := range []string{
		"https://www.linkedin.com/feed/update/urn:li:activity:7411490079984250880",
		"https://www.linkedin.com/posts/satyanadella_some-title", // no id: the single bar
	} {
		if got := Extract(u, []byte(page)); len(got) != 1 || got[0].Handle != "satyanadella" {
			t.Errorf("%s: got %+v", u, got)
		}
	}
	// A feed (two bars) with no id in the URL names no post.
	feed := strings.Replace(page, "</main>", `<div data-testid="ReactionFacepileCollection-urn:li:activity:1"></div></main>`, 1)
	if got := Extract("https://www.linkedin.com/posts/satyanadella_some-title", []byte(feed)); len(got) != 0 {
		t.Errorf("two bars, no id: credited %+v", got)
	}
}

// ugcPost and share ids are post ids too.
func TestExtract_LinkedInPostByUgcPostAndShareURN(t *testing.T) {
	base := string(recording(t, "linkedin_post_structure.html"))
	for kind, url := range map[string]string{
		"ugcPost": "https://www.linkedin.com/feed/update/urn:li:ugcPost:555",
		"share":   "https://www.linkedin.com/feed/update/urn:li:share:555",
	} {
		page := strings.ReplaceAll(base, `urn:li:activity:7411490079984250880"></div>`, "urn:li:"+kind+`:555"></div>`)
		page = strings.ReplaceAll(page, "update-card-focus", "x-card") // only the id may find the post
		got := Extract(url, []byte(page))
		if len(got) != 1 || got[0].Handle != "satyanadella" {
			t.Errorf("%s: got %+v", kind, got)
		}
	}
}

// A commenter's avatar comes before an actor who has only a text link:
// the comment subtree is skipped in the avatar pass and the first-link pass.
func TestExtract_LinkedInCommenterAvatarIsNotTheActor(t *testing.T) {
	page := []byte(`<main><div data-testid="ReactionFacepileCollection-urn:li:activity:9">
<div componentkey="replaceableComment_urn:li:comment:(activity:9,1)"><a href="https://www.linkedin.com/in/commenter/"><img alt="c"></a></div>
<a href="https://www.linkedin.com/in/actor-text/">Actor Name</a></div></main>`)
	got := Extract("https://www.linkedin.com/feed/update/urn:li:activity:9", page)
	if len(got) != 1 || got[0].Handle != "actor-text" {
		t.Fatalf("got %+v", got)
	}
	onlyComment := []byte(`<main><div data-testid="ReactionFacepileCollection-urn:li:activity:9"><div data-id="urn:li:comment:(activity:9,1)"><a href="https://www.linkedin.com/in/commenter/"><img alt="c"></a></div></div></main>`)
	if got := Extract("https://www.linkedin.com/feed/update/urn:li:activity:9", onlyComment); len(got) != 0 {
		t.Fatalf("a post with only commenters credited %+v", got)
	}
}

// The post is the lowest ancestor holding a profile link OUTSIDE the
// comments: a bar whose own subtree has only comments is passed over.
func TestExtract_LinkedInPostContainerSkipsCommentOnlyAncestors(t *testing.T) {
	page := []byte(`<main><div><div data-testid="ReactionFacepileCollection-urn:li:activity:9">
<div componentkey="replaceableComment_urn:li:comment:(activity:9,1)"><a href="https://www.linkedin.com/in/commenter/"><img alt="c"></a></div></div>
<a href="https://www.linkedin.com/in/actor-example/"><img alt="a"></a></div></main>`)
	if got := Extract("https://www.linkedin.com/feed/update/urn:li:activity:9", page); len(got) != 1 || got[0].Handle != "actor-example" {
		t.Fatalf("got %+v", got)
	}
}

// A repost header's plain-text link precedes the actor's avatar link.
func TestExtract_LinkedInAvatarLinkBeatsAnEarlierTextLink(t *testing.T) {
	page := []byte(`<main><div data-testid="ReactionFacepileCollection-urn:li:activity:9"><a href="https://www.linkedin.com/in/reposter/">Reposter</a> reposted this<a href="https://www.linkedin.com/in/actor-example/"><img alt="a"></a></div></main>`)
	if got := Extract("https://www.linkedin.com/feed/update/urn:li:activity:9", page); len(got) != 1 || got[0].Handle != "actor-example" {
		t.Fatalf("got %+v", got)
	}
}

// When the reactions bar's ancestors reach the navigation before any
// actor, the rule gives up instead of crediting the viewer.
func TestExtract_LinkedInNeverCreditsTheNavigation(t *testing.T) {
	page := []byte(`<body><nav><a href="https://www.linkedin.com/in/viewer-example/"><img alt="v"></a></nav><div data-testid="ReactionFacepileCollection-urn:li:activity:9"></div></body>`)
	if got := Extract("https://www.linkedin.com/feed/update/urn:li:activity:9", page); len(got) != 0 {
		t.Fatalf("credited %+v", got)
	}
}

// With no reactions bar, update-card-focus holds the actor.
func TestExtract_LinkedInUpdateCardFocusIsTheSecondaryAnchor(t *testing.T) {
	page := []byte(`<header><nav><a href="https://www.linkedin.com/in/viewer-example/"><img alt="v"></a></nav></header>
<main><div componentkey="update-card-focusABC"><a href="https://www.linkedin.com/in/author-example/"><img alt="a"></a></div></main>`)
	if got := Extract("https://www.linkedin.com/feed/update/urn:li:activity:9", page); len(got) != 1 || got[0].Handle != "author-example" {
		t.Fatalf("got %+v", got)
	}
}

// An id the page does not carry, or a feed of several posts with no id,
// credits nobody.
func TestExtract_LinkedInUnknownActivityCreditsNobody(t *testing.T) {
	page := []byte(`<main><div data-testid="ReactionFacepileCollection-urn:li:activity:1"><a href="https://www.linkedin.com/in/a/"><img alt="a"></a></div><div data-testid="ReactionFacepileCollection-urn:li:activity:2"><a href="https://www.linkedin.com/in/b/"><img alt="b"></a></div></main>`)
	if got := Extract("https://www.linkedin.com/feed/update/urn:li:activity:999", page); len(got) != 0 {
		t.Fatalf("credited %+v", got)
	}
	if got := Extract("https://www.linkedin.com/feed/", page); len(got) != 0 {
		t.Fatalf("a feed of several posts credited %+v", got)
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
