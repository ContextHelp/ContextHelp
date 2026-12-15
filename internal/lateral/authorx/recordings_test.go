package authorx

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/lateral"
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

func TestExtract_XPostAuthorFromAvatarBlock(t *testing.T) {
	got := Extract("https://x.com/jack/status/20", recording(t, "x_post_author.html"))
	want := lateral.Author{Handle: "jack", Platform: "x", ProfileURL: "https://x.com/jack"}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

func TestExtract_LinkedInPostAuthorFromActorLink(t *testing.T) {
	u := "https://www.linkedin.com/posts/satyanadella_a-few-reflections-on-the-year-ahead-for-our-share-7411490079392595969-bElE/"
	got := Extract(u, recording(t, "linkedin_post_author.html"))
	want := lateral.Author{Name: "Satya Nadella", Handle: "satyanadella", Platform: "linkedin", ProfileURL: "https://www.linkedin.com/in/satyanadella/"}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("got %+v want %+v", got, want)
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
	want := lateral.Author{Name: "jack", Handle: "jack", Platform: "x", ProfileURL: "https://x.com/jack"}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

// A page that is not on the platform does not borrow its author rules.
func TestExtract_PlatformRulesNeedThePlatformHost(t *testing.T) {
	if got := Extract("https://example.com/p", recording(t, "x_post_author.html")); len(got) != 0 {
		t.Fatalf("x rule fired off x.com: %+v", got)
	}
	if got := Extract("https://example.com/p", recording(t, "linkedin_post_author.html")); len(got) != 0 {
		t.Fatalf("linkedin rule fired off linkedin.com: %+v", got)
	}
}
