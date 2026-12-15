package substack

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/lateral"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/authorx/authorxtest"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/strategies/identitykey"
)

const postURL = "https://on.substack.com/p/how-writers-and-podcasters-use-substack"

func authorCands(cs []lateral.Candidate) []lateral.Candidate {
	var out []lateral.Candidate
	for _, c := range cs {
		if c.CandidateType == CandidateTypeAuthor {
			out = append(out, c)
		}
	}
	return out
}

func TestProbe_AuthorWithProfileLinkEmitsAuthor(t *testing.T) {
	ev := lateral.CapturedEvent{SourceURL: postURL}
	ev.Hints.Authors = []lateral.Author{{Name: "Hamish", Handle: "hamish", Platform: "substack", ProfileURL: "https://substack.com/@hamish"}}
	got, err := NewPost(nil).Probe(context.Background(), ev, lateral.ActiveContext{})
	if err != nil {
		t.Fatal(err)
	}
	as := authorCands(got)
	if len(as) != 1 || as[0].URL != "https://substack.com/@hamish" ||
		as[0].IdentityKey != identitykey.Build("substack", identitykey.EntityProfile, "hamish") {
		t.Fatalf("got %+v", got)
	}
}

// The real on.substack.com post names its byline person only as plain
// text in <meta name="author">: no profile link, so no author candidate.
func TestProbe_NameOnlyByLineOfRealPostEmitsNoAuthor(t *testing.T) {
	ev := lateral.CapturedEvent{SourceURL: postURL}
	ev.Hints.Authors = authorxtest.Authors(t, "substack_post", postURL)
	got, _ := NewPost(nil).Probe(context.Background(), ev, lateral.ActiveContext{})
	if n := len(authorCands(got)); n != 0 {
		t.Fatalf("got %d author candidates: %+v", n, got)
	}
}
