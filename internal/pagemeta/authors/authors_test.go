package authors

import (
	"io"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/httpcassette"
)

// The pages below are real public pages recorded once through xrr
// (XRR_MODE=record go test ./internal/pagemeta/authors/); replay is the
// default and never touches the network.
func fetch(t *testing.T, name, pageURL string) []byte {
	t.Helper()
	resp, err := httpcassette.Client(t, httpcassette.Dir(name)).Get(pageURL)
	if err != nil {
		t.Fatalf("get %s: %v", pageURL, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("get %s: status %d err %v", pageURL, resp.StatusCode, err)
	}
	return b
}

func TestExtract_YouTubeVideoChannel(t *testing.T) {
	u := "https://www.youtube.com/watch?v=dQw4w9WgXcQ"
	got := Extract(u, fetch(t, "youtube_watch", u))
	if len(got) == 0 {
		t.Fatal("no author")
	}
	want := Author{Name: "Rick Astley", Handle: "RickAstleyYT", Platform: "youtube", ProfileURL: "http://www.youtube.com/@RickAstleyYT"}
	if got[0] != want {
		t.Fatalf("got %+v want %+v", got[0], want)
	}
}

func TestExtract_ArxivAuthors(t *testing.T) {
	u := "https://arxiv.org/abs/1706.03762"
	got := Extract(u, fetch(t, "arxiv_abs", u))
	if len(got) != MaxAuthors {
		t.Fatalf("want %d authors (capped), got %d: %+v", MaxAuthors, len(got), got)
	}
	if got[0].Name != "Ashish Vaswani" || got[0].Platform != "arxiv" {
		t.Fatalf("first author %+v", got[0])
	}
}

func TestExtract_GitHubOwner(t *testing.T) {
	u := "https://github.com/golang/go"
	got := Extract(u, fetch(t, "github_repo", u))
	if len(got) == 0 || got[0].Platform != "github" || got[0].Handle != "golang" {
		t.Fatalf("got %+v", got)
	}
}

func TestExtract_SubstackPostName(t *testing.T) {
	u := "https://on.substack.com/p/how-writers-and-podcasters-use-substack"
	got := Extract(u, fetch(t, "substack_post", u))
	// The post's JSON-LD names the publication; the byline person is only
	// in <meta name="author">, without a profile link: name-only.
	var found bool
	for _, a := range got {
		if a.Name == "Substack Team" {
			found = true
			if a.Platform != "" || a.ProfileURL != "" {
				t.Fatalf("name-only byline gained a profile: %+v", a)
			}
		}
	}
	if !found {
		t.Fatalf("byline missing: %+v", got)
	}
}

func TestExtract_NoAuthorOnPlainDocument(t *testing.T) {
	if got := Extract("https://example.com/", []byte("<html><head><title>x</title></head><body>hi</body></html>")); got != nil {
		t.Fatalf("got %+v", got)
	}
}

// A real Substack post on a custom domain whose JSON-LD author carries a
// substack.com/@handle profile link.
func TestExtract_SubstackPostWithProfileLink(t *testing.T) {
	u := "https://www.astralcodexten.com/p/questionable-metaphors"
	got := Extract(u, fetch(t, "substack_post_profile", u))
	if len(got) == 0 {
		t.Fatal("no author")
	}
	want := Author{Name: "Scott Alexander", Handle: "astralcodexten", Platform: "substack", ProfileURL: "https://substack.com/@astralcodexten"}
	if got[0] != want {
		t.Fatalf("got %+v want %+v", got[0], want)
	}
}

// Platform routes are not handles: a profile-looking link to /intent or
// /orgs names no author.
func TestExtract_ReservedPathsAreNoHandles(t *testing.T) {
	for _, link := range []string{
		"https://x.com/intent/follow", "https://twitter.com/home", "https://x.com/i/lists",
		"https://github.com/orgs/golang", "https://github.com/settings/profile", "https://github.com/login",
	} {
		page := []byte(`<html><head><script type="application/ld+json">{"author":{"@type":"Person","name":"N","url":"` + link + `"}}</script></head></html>`)
		for _, a := range Extract("https://example.com/p", page) {
			if a.Handle != "" || a.Platform != "" {
				t.Errorf("%s classified as %+v", link, a)
			}
		}
	}
}
