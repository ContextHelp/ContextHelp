package authors

import (
	"encoding/json"
	"net/url"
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

// post builds one post card of a LinkedIn page in the real structure:
// update-card-focus holding the actor's avatar link, then the post's
// reactions bar; urn is the bar's urn suffix (e.g. activity:11).
func post(actor, urn string) string {
	return `<div class="post"><div componentkey="update-card-focus-` + actor + `"><a href="https://www.linkedin.com/in/` + actor + `/"><img alt="x"></a></div>` +
		`<div data-testid="ReactionFacepileCollection-urn:li:` + urn + `"></div></div>`
}

const chrome = `<header><nav><a href="https://www.linkedin.com/in/viewer-example/"><img alt="v"></a></nav></header>`

// A feed of several posts, each with its card: the post is the one whose
// reactions bar matches the URL's id. An id the page does not carry, a URL
// with no id, and pages that are no post (/feed/, a recent-activity list)
// name no post, and the first card's actor is never credited by default.
func TestExtract_LinkedInFeedOfPostsNamesOnlyTheMatchingOne(t *testing.T) {
	feed := []byte(chrome + `<main>` + post("author-one", "activity:11") + post("author-two", "activity:22") + `</main>`)
	if got := Extract("https://www.linkedin.com/feed/update/urn:li:activity:22", feed); len(got) != 1 || got[0].Handle != "author-two" {
		t.Errorf("matching id: got %+v", got)
	}
	if got := Extract("https://www.linkedin.com/posts/someone_t-activity-11-AbCd", feed); len(got) != 1 || got[0].Handle != "author-one" {
		t.Errorf("slug id: got %+v", got)
	}
	for _, u := range []string{
		"https://www.linkedin.com/feed/update/urn:li:activity:999", // wrong id, two posts
		"https://www.linkedin.com/posts/someone_a-title",           // no id, two bars
		"https://www.linkedin.com/feed/",
		"https://www.linkedin.com/in/someone/recent-activity/all/",
	} {
		if got := Extract(u, feed); len(got) != 0 {
			t.Errorf("%s: credited %+v", u, got)
		}
	}
}

// Several reactions bars but a single card (the other posts' cards are not
// rendered yet) is still a feed: an id that matches no bar names no post.
func TestExtract_LinkedInTwoBarsOneCardIsStillAFeed(t *testing.T) {
	page := []byte(chrome + `<main>` + post("author-one", "activity:11") + `<div class="post"><div data-testid="ReactionFacepileCollection-urn:li:activity:22"></div></div></main>`)
	if got := Extract("https://www.linkedin.com/feed/update/urn:li:activity:999", page); len(got) != 0 {
		t.Fatalf("credited %+v", got)
	}
}

// A page of exactly one post names it even under a wrong id (a share id in
// the URL, a redirected URL): the one card is the post.
func TestExtract_LinkedInOnePostPageSurvivesAWrongID(t *testing.T) {
	page := []byte(chrome + `<main>` + post("author-one", "activity:11") + `</main>`)
	for _, u := range []string{
		"https://www.linkedin.com/feed/update/urn:li:activity:999",
		"https://www.linkedin.com/posts/someone_t-share-7411490079392595969-bElE/",
	} {
		if got := Extract(u, page); len(got) != 1 || got[0].Handle != "author-one" {
			t.Errorf("%s: got %+v", u, got)
		}
	}
	// ... but not a page that is not a post.
	if got := Extract("https://www.linkedin.com/feed/", page); len(got) != 0 {
		t.Errorf("/feed/ credited %+v", got)
	}
}

// Bars of every urn kind count: two posts of different kinds are a feed.
func TestExtract_LinkedInBarsOfAnyKindCountAsPosts(t *testing.T) {
	page := []byte(chrome + `<main>` + post("author-one", "activity:11") + post("author-two", "ugcPost:22") + `</main>`)
	if got := Extract("https://www.linkedin.com/posts/someone_a-title", page); len(got) != 0 {
		t.Fatalf("credited %+v", got)
	}
}

// The viewer's comment composer sits inside the post's card: its avatar
// link, ahead of the actor in document order, is never credited.
func TestExtract_LinkedInComposerAvatarIsNotTheActor(t *testing.T) {
	page := []byte(chrome + `<main><div componentkey="update-card-focusX">
<div componentkey="commentBox-Y"><a href="https://www.linkedin.com/in/viewer-example/"><img alt="v"></a><div role="textbox"></div></div>
<a href="https://www.linkedin.com/in/actor-example/"><img alt="a"></a>
<div data-testid="ReactionFacepileCollection-urn:li:activity:9"></div></div></main>`)
	if got := Extract("https://www.linkedin.com/feed/update/urn:li:activity:9", page); len(got) != 1 || got[0].Handle != "actor-example" {
		t.Fatalf("got %+v", got)
	}
}

// Inside the container found from the bar, update-card-focus is preferred:
// a wide container (the comment list) also holds other profile links.
func TestExtract_LinkedInPrefersTheCardInsideTheContainer(t *testing.T) {
	page := []byte(`<main><div data-testid="CgsI-commentList">
<a href="https://www.linkedin.com/in/stray-example/"><img alt="s"></a>
<div componentkey="update-card-focusX"><a href="https://www.linkedin.com/in/actor-example/"><img alt="a"></a></div>
<div data-testid="ReactionFacepileCollection-urn:li:activity:9"></div></div></main>`)
	if got := Extract("https://www.linkedin.com/feed/update/urn:li:activity:9", page); len(got) != 1 || got[0].Handle != "actor-example" {
		t.Fatalf("got %+v", got)
	}
}

// Only the slug's trailing -<kind>-<id> segment is a post id: a title
// containing "share-5" or "activity-3" is not.
func TestPostURNs_OnlyTheTrailingSlugSegment(t *testing.T) {
	cases := map[string][]string{
		"/posts/x_the-share-5-ways-activity-3-notes-activity-7411490079984250880-Vb5v": {"urn:li:activity:7411490079984250880"},
		"/posts/x_t-ugcPost-123-AbCd/":       {"urn:li:ugcPost:123"},
		"/posts/x_t-share-9":                 {"urn:li:share:9"},
		"/feed/update/urn:li:activity:77":    {"urn:li:activity:77"},
		"/posts/x_the-share-5-ways-and-more": nil,
	}
	for path, want := range cases {
		u, _ := url.Parse("https://www.linkedin.com" + path)
		got := postURNs(u)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s: got %v want %v", path, got, want)
		}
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
