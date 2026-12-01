package github

import (
	"slices"
	"testing"

	ghapi "github.com/ideacrafterslabs/ctxt/internal/github"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
)

// The hints the star importer submits come through the tag rule
// unchanged under every joiner setting: "starred" is plain with no
// joiner, and star-list:<slug> is prefixed, kept as written whatever
// joiner its slug holds.
func TestStarHintsSurviveTagRule(t *testing.T) {
	snap := &ghapi.StarSnapshot{Repos: []ghapi.StarRepo{{
		FullName: "a/one", URL: "https://github.com/a/one", Starred: true,
		Lists: []ghapi.StarList{{Slug: "dev-tools", Name: "Dev tools"}, {Slug: "snake_list", Name: "Snake list"}},
	}}}
	hints := BuildStarItems(snap)[0].Hints
	if want := []string{"starred", "star-list:dev-tools", "star-list:snake_list"}; !slices.Equal(hints, want) {
		t.Fatalf("hints = %q, want %q", hints, want)
	}
	for _, v := range []string{"hyphen", "-", "underscore", "_", "both", "-_"} {
		j, _ := taglabel.ParseJoiners(v)
		prev := taglabel.SetJoiners(j)
		got, err := taglabel.Parse(hints)
		taglabel.SetJoiners(prev)
		if err != nil || !slices.Equal(got, hints) {
			t.Errorf("joiner %s: Parse(hints) = %q, %v; want them unchanged", v, got, err)
		}
	}
}
