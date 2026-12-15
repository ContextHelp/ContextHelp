package arxiv

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/lateral"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/authorx/authorxtest"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/strategies/identitykey"
)

const paperURL = "https://arxiv.org/abs/1706.03762"

func authorCands(cs []lateral.Candidate) []lateral.Candidate {
	var out []lateral.Candidate
	for _, c := range cs {
		if c.CandidateType == CandidateTypeAuthor {
			out = append(out, c)
		}
	}
	return out
}

func TestProbe_AuthorsFromCaptureHints(t *testing.T) {
	ev := lateral.CapturedEvent{SourceURL: paperURL}
	ev.Hints.Authors = authorxtest.Authors(t, "arxiv_abs", paperURL)
	got, err := New(nil).Probe(context.Background(), ev, lateral.ActiveContext{})
	if err != nil {
		t.Fatal(err)
	}
	as := authorCands(got)
	if len(as) != lateral.MaxAuthors {
		t.Fatalf("want %d author candidates, got %d", lateral.MaxAuthors, len(as))
	}
	want := identitykey.Build("arxiv", identitykey.EntityProfile, "ashish_vaswani")
	if as[0].IdentityKey != want || as[0].URL != "https://arxiv.org/a/ashish_vaswani.html" {
		t.Fatalf("first author %+v want key %q", as[0], want)
	}
}

func TestProbe_AuthorsFallBackToResolver(t *testing.T) {
	s := New(nil)
	s.Authors = authorxtest.Resolver{T: t, Name: "arxiv_abs"}
	got, _ := s.Probe(context.Background(), lateral.CapturedEvent{SourceURL: paperURL}, lateral.ActiveContext{})
	if len(authorCands(got)) != lateral.MaxAuthors {
		t.Fatalf("resolver fallback emitted %d", len(authorCands(got)))
	}
}

func TestProbe_NoAuthorsNoResolverEmitsNone(t *testing.T) {
	got, _ := New(nil).Probe(context.Background(), lateral.CapturedEvent{SourceURL: paperURL}, lateral.ActiveContext{})
	if len(authorCands(got)) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestProbe_ClientAuthorsDoNotDuplicateCaptureAuthors(t *testing.T) {
	ev := lateral.CapturedEvent{SourceURL: paperURL}
	ev.Hints.Authors = []lateral.Author{{Name: "Ashish Vaswani", Platform: "arxiv"}}
	got, _ := New(namesClient{"Ashish Vaswani"}).Probe(context.Background(), ev, lateral.ActiveContext{})
	if n := len(authorCands(got)); n != 1 {
		t.Fatalf("want 1 deduped author candidate, got %d", n)
	}
}

type namesClient []string

func (c namesClient) ListAuthors(context.Context, string) ([]string, error) { return c, nil }
