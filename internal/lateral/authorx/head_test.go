package authorx

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/lateral"
)

// The heads below are the real output of `ibr snap --head <url>`, the page
// head ibr returns next to its extraction (internal/browser/testdata/head).
func realHead(t *testing.T, name string) Head {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "browser", "testdata", "head", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var h Head
	if err := json.Unmarshal(b, &h); err != nil {
		t.Fatal(err)
	}
	return h
}

func TestFromHead_ArxivCitationAuthors(t *testing.T) {
	got := FromHead("https://arxiv.org/abs/1706.03762", realHead(t, "arxiv_abs"))
	if len(got) != lateral.MaxAuthors || got[0].Name != "Ashish Vaswani" || got[0].Platform != "arxiv" {
		t.Fatalf("got %+v", got)
	}
}

func TestFromHead_SubstackJSONLDProfileLink(t *testing.T) {
	got := FromHead("https://www.astralcodexten.com/p/questionable-metaphors", realHead(t, "substack_post_profile"))
	want := lateral.Author{Name: "Scott Alexander", Handle: "astralcodexten", Platform: "substack", ProfileURL: "https://substack.com/@astralcodexten"}
	if len(got) == 0 || got[0] != want {
		t.Fatalf("got %+v", got)
	}
}

func TestFromHead_GitHubOwnerMeta(t *testing.T) {
	got := FromHead("https://github.com/golang/go", realHead(t, "github_repo"))
	if len(got) == 0 || got[0].Platform != "github" || got[0].Handle != "golang" {
		t.Fatalf("got %+v", got)
	}
}

func TestFromHead_EmptyHeadHasNoAuthors(t *testing.T) {
	if got := FromHead("https://example.com/", Head{}); got != nil {
		t.Fatalf("got %+v", got)
	}
}
