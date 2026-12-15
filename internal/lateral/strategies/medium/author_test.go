package medium

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/lateral"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/strategies/identitykey"
)

func authorCands(cs []lateral.Candidate) []lateral.Candidate {
	var out []lateral.Candidate
	for _, c := range cs {
		if c.CandidateType == CandidateTypeAuthor {
			out = append(out, c)
		}
	}
	return out
}

// A publication article's URL carries no @handle; the capture's author
// link supplies it.
func TestProbe_AuthorFromHintsOnPublicationArticle(t *testing.T) {
	ev := lateral.CapturedEvent{SourceURL: "https://medium.com/some-publication/an-article-abc123"}
	ev.Hints.Authors = []lateral.Author{{Name: "Pat", Handle: "pat", Platform: "medium", ProfileURL: "https://medium.com/@pat"}}
	got, err := NewParent(nil).Probe(context.Background(), ev, lateral.ActiveContext{})
	if err != nil {
		t.Fatal(err)
	}
	as := authorCands(got)
	if len(as) != 1 || as[0].URL != "https://medium.com/@pat" ||
		as[0].IdentityKey != identitykey.Build("medium", identitykey.EntityProfile, "pat") {
		t.Fatalf("got %+v", got)
	}
}

func TestProbe_AuthorMatchingURLHandleIsNotDuplicated(t *testing.T) {
	ev := lateral.CapturedEvent{SourceURL: "https://medium.com/@pat/an-article-abc123"}
	ev.Hints.Authors = []lateral.Author{{Handle: "pat", Platform: "medium"}}
	got, _ := NewParent(nil).Probe(context.Background(), ev, lateral.ActiveContext{})
	if n := len(authorCands(got)); n != 1 {
		t.Fatalf("want 1, got %d", n)
	}
}

// A bot-walled page (Medium answers non-browser clients 403) leaves the
// resolver with no author: no candidate, no error.
func TestProbe_ResolverWithoutAuthorEmitsNone(t *testing.T) {
	s := NewParent(nil)
	s.Authors = noneResolver{}
	got, err := s.Probe(context.Background(), lateral.CapturedEvent{SourceURL: "https://medium.com/some-publication/an-article-abc123"}, lateral.ActiveContext{})
	if err != nil || len(authorCands(got)) != 0 {
		t.Fatalf("got %+v err %v", got, err)
	}
}

type noneResolver struct{}

func (noneResolver) ResolveAuthors(context.Context, string) ([]lateral.Author, error) {
	return nil, nil
}
