package x

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/lateral"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/authorx/authorxtest"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/strategies/identitykey"
)

func profiles(cs []lateral.Candidate) []lateral.Candidate {
	var out []lateral.Candidate
	for _, c := range cs {
		if c.CandidateType == CandidateTypeProfile {
			out = append(out, c)
		}
	}
	return out
}

// A post URL without the user in it (x.com/i/web/status/<id>) carries no
// author; the capture's author hint supplies the profile.
func TestProbe_AuthorFromHintsWhenURLHasNoUser(t *testing.T) {
	ev := lateral.CapturedEvent{SourceURL: "https://x.com/i/web/status/20"}
	ev.Hints.Authors = authorxtest.Recorded(t, "https://x.com/jack/status/20", "x_post_author.html")
	got, err := New().Probe(context.Background(), ev, lateral.ActiveContext{})
	if err != nil {
		t.Fatal(err)
	}
	ps := profiles(got)
	if len(ps) != 1 || ps[0].URL != "https://x.com/jack" ||
		ps[0].IdentityKey != identitykey.Build("x", identitykey.EntityProfile, "jack") {
		t.Fatalf("got %+v", got)
	}
}

func TestProbe_AuthorMatchingURLUserIsNotDuplicated(t *testing.T) {
	ev := lateral.CapturedEvent{SourceURL: "https://x.com/jack/status/20"}
	ev.Hints.Authors = authorxtest.Recorded(t, ev.SourceURL, "x_post_author.html")
	got, _ := New().Probe(context.Background(), ev, lateral.ActiveContext{})
	if n := len(profiles(got)); n != 1 {
		t.Fatalf("want 1 profile, got %d: %+v", n, got)
	}
}

func TestProbe_NonXAuthorAndReservedHandleIgnored(t *testing.T) {
	ev := lateral.CapturedEvent{SourceURL: "https://x.com/i/web/status/1"}
	ev.Hints.Authors = []lateral.Author{
		{Handle: "someone", Platform: "medium"},
		{Handle: "explore", Platform: "x"},
	}
	got, _ := New().Probe(context.Background(), ev, lateral.ActiveContext{})
	if len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}
