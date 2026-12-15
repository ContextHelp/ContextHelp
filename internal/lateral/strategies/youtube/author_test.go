package youtube

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/lateral"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/authorx/authorxtest"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/strategies/identitykey"
)

const rickURL = "https://www.youtube.com/watch?v=dQw4w9WgXcQ"

func channelCands(cs []lateral.Candidate) []lateral.Candidate {
	var out []lateral.Candidate
	for _, c := range cs {
		if c.CandidateType == CandidateTypeChannel {
			out = append(out, c)
		}
	}
	return out
}

func TestProbe_AuthorFromCaptureHints(t *testing.T) {
	ev := lateral.CapturedEvent{SourceURL: rickURL}
	ev.Hints.Authors = authorxtest.Authors(t, "youtube_watch", rickURL)
	got, err := New(nil).Probe(context.Background(), ev, lateral.ActiveContext{})
	if err != nil {
		t.Fatal(err)
	}
	ch := channelCands(got)
	if len(ch) != 1 {
		t.Fatalf("want 1 channel candidate, got %+v", ch)
	}
	want := identitykey.Build("youtube", identitykey.EntityChannel, "handle_RickAstleyYT")
	if ch[0].IdentityKey != want || ch[0].URL != "https://www.youtube.com/@RickAstleyYT" {
		t.Fatalf("got %+v want key %q", ch[0], want)
	}
}

func TestProbe_AuthorFallsBackToResolverWhenCaptureHasNone(t *testing.T) {
	s := New(nil)
	s.Authors = authorxtest.Resolver{T: t, Name: "youtube_watch"}
	got, _ := s.Probe(context.Background(), lateral.CapturedEvent{SourceURL: rickURL}, lateral.ActiveContext{})
	if len(channelCands(got)) != 1 {
		t.Fatalf("resolver fallback emitted %+v", got)
	}
}

func TestProbe_ResolverNotCalledWhenCaptureHasAuthors(t *testing.T) {
	s := New(nil)
	s.Authors = panicResolver{}
	ev := lateral.CapturedEvent{SourceURL: rickURL}
	ev.Hints.Authors = authorxtest.Authors(t, "youtube_watch", rickURL)
	if _, err := s.Probe(context.Background(), ev, lateral.ActiveContext{}); err != nil {
		t.Fatal(err)
	}
}

func TestProbe_NoAuthorNoResolverEmitsNoChannel(t *testing.T) {
	got, _ := New(nil).Probe(context.Background(), lateral.CapturedEvent{SourceURL: rickURL}, lateral.ActiveContext{})
	if len(channelCands(got)) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestProbe_OtherPlatformAuthorIgnored(t *testing.T) {
	ev := lateral.CapturedEvent{SourceURL: rickURL}
	ev.Hints.Authors = []lateral.Author{{Name: "x", Handle: "x", Platform: "medium"}}
	got, _ := New(nil).Probe(context.Background(), ev, lateral.ActiveContext{})
	if len(channelCands(got)) != 0 {
		t.Fatalf("got %+v", got)
	}
}

type panicResolver struct{}

func (panicResolver) ResolveAuthors(context.Context, string) ([]lateral.Author, error) {
	panic("resolver called although the capture carried authors")
}
