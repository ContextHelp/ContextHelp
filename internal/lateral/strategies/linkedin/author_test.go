package linkedin

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/lateral"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/authorx/authorxtest"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/strategies/identitykey"
)

func TestProbe_AuthorFromHintsOnOpaquePostURL(t *testing.T) {
	ev := lateral.CapturedEvent{SourceURL: "https://www.linkedin.com/feed/update/urn:li:activity:7411490079984250880"}
	ev.Hints.Authors = authorxtest.Recorded(t, "https://www.linkedin.com/posts/satyanadella_a-few-reflections-on-the-year-ahead-for-our-share-7411490079392595969-bElE/", "linkedin_post_author.html")
	got, err := New().Probe(context.Background(), ev, lateral.ActiveContext{})
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, c := range got {
		if c.CandidateType == CandidateTypeProfile {
			found = true
			if c.URL != "https://www.linkedin.com/in/satyanadella" ||
				c.IdentityKey != identitykey.Build("linkedin", identitykey.EntityProfile, "satyanadella") {
				t.Fatalf("got %+v", c)
			}
		}
	}
	if !found {
		t.Fatalf("no profile in %+v", got)
	}
}

func TestProbe_AuthorMatchingPostSlugIsNotDuplicated(t *testing.T) {
	ev := lateral.CapturedEvent{SourceURL: "https://www.linkedin.com/posts/satyanadella_looking-ahead-to-2026-activity-7411490079984250880-Vb5v"}
	ev.Hints.Authors = authorxtest.Recorded(t, ev.SourceURL, "linkedin_post_author.html")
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
