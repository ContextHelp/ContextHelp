package linkedin

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/lateral"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/strategies/identitykey"
)

func TestProbe_AuthorFromHintsOnOpaquePostURL(t *testing.T) {
	ev := lateral.CapturedEvent{SourceURL: "https://www.linkedin.com/feed/update/urn:li:activity:7000000000000000000"}
	ev.Hints.Authors = []lateral.Author{{Name: "Ada L", Handle: "ada-l", Platform: "linkedin"}}
	got, err := New().Probe(context.Background(), ev, lateral.ActiveContext{})
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, c := range got {
		if c.CandidateType == CandidateTypeProfile {
			found = true
			if c.URL != "https://www.linkedin.com/in/ada-l" ||
				c.IdentityKey != identitykey.Build("linkedin", identitykey.EntityProfile, "ada-l") {
				t.Fatalf("got %+v", c)
			}
		}
	}
	if !found {
		t.Fatalf("no profile in %+v", got)
	}
}

func TestProbe_AuthorMatchingPostSlugIsNotDuplicated(t *testing.T) {
	ev := lateral.CapturedEvent{SourceURL: "https://www.linkedin.com/posts/ada-l_hello-activity-1"}
	ev.Hints.Authors = []lateral.Author{{Handle: "ada-l", Platform: "linkedin"}}
	got, _ := New().Probe(context.Background(), ev, lateral.ActiveContext{})
	n := 0
	for _, c := range got {
		if c.CandidateType == CandidateTypeProfile {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("want 1 profile, got %d: %+v", n, got)
	}
}
