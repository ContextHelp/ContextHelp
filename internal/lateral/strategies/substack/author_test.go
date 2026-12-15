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

// A real custom-domain Substack post whose author links a substack.com
// profile: the profile is a candidate.
func TestProbe_AuthorWithProfileLinkEmitsAuthor(t *testing.T) {
	const u = "https://www.astralcodexten.com/p/questionable-metaphors"
	ev := lateral.CapturedEvent{SourceURL: u}
	ev.Hints.MetaPlatform = "substack"
	ev.Hints.Authors = authorxtest.Authors(t, "substack_post_profile", u)
	got, err := NewPost(nil).Probe(context.Background(), ev, lateral.ActiveContext{})
	if err != nil {
		t.Fatal(err)
	}
	as := authorCands(got)
	if len(as) != 1 || as[0].URL != "https://substack.com/@astralcodexten" ||
		as[0].IdentityKey != identitykey.Build("substack", identitykey.EntityProfile, "astralcodexten") {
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
