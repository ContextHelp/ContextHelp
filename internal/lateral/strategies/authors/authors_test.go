package authors_test

import (
	"context"
	"errors"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/lateral"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/authorx/authorxtest"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/identity"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/strategies/arxiv"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/strategies/authors"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/strategies/linkedin"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/strategies/medium"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/strategies/substack"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/strategies/x"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/strategies/youtube"
)

type res struct {
	as    []lateral.Author
	err   error
	calls int
}

func (r *res) ResolveAuthors(context.Context, string) ([]lateral.Author, error) {
	r.calls++
	return r.as, r.err
}

func TestFor_HintsWinAndResolverStaysQuiet(t *testing.T) {
	r := &res{as: []lateral.Author{{Handle: "net", Platform: "x"}}}
	ev := lateral.CapturedEvent{}
	ev.Hints.Authors = []lateral.Author{{Handle: "cap", Platform: "x"}, {Handle: "o", Platform: "medium"}}
	got := authors.For(context.Background(), ev, "x", r)
	if len(got) != 1 || got[0].Handle != "cap" || r.calls != 0 {
		t.Fatalf("got %+v calls %d", got, r.calls)
	}
}

func TestFor_ResolverOnlyWhenCaptureHasNoAuthors(t *testing.T) {
	r := &res{as: []lateral.Author{{Handle: "net", Platform: "x"}}}
	got := authors.For(context.Background(), lateral.CapturedEvent{}, "x", r)
	if len(got) != 1 || got[0].Handle != "net" || r.calls != 1 {
		t.Fatalf("got %+v calls %d", got, r.calls)
	}
}

func TestFor_ResolverErrorYieldsNone(t *testing.T) {
	r := &res{err: errors.New("boom")}
	if got := authors.For(context.Background(), lateral.CapturedEvent{}, "x", r); got != nil {
		t.Fatalf("got %+v", got)
	}
}

func TestFor_CapsAtMaxAuthors(t *testing.T) {
	ev := lateral.CapturedEvent{}
	for i := 0; i < 9; i++ {
		ev.Hints.Authors = append(ev.Hints.Authors, lateral.Author{Name: string(rune('a' + i)), Platform: "arxiv"})
	}
	if got := authors.For(context.Background(), ev, "arxiv", nil); len(got) != lateral.MaxAuthors {
		t.Fatalf("got %d", len(got))
	}
}

func TestAppend_SkipsSameIdentityKey(t *testing.T) {
	a := lateral.Candidate{URL: "u1", IdentityKey: "k"}
	out := authors.Append(authors.Append(nil, a), lateral.Candidate{URL: "u2", IdentityKey: "k"})
	if len(out) != 1 {
		t.Fatalf("got %+v", out)
	}
	if out = authors.Append(out, lateral.Candidate{URL: "u3"}); len(out) != 2 {
		t.Fatalf("keyless candidate dropped: %+v", out)
	}
}

type graph map[string]string

func (g graph) FindByURL(context.Context, string) (string, error) { return "", identity.ErrNotFound }
func (g graph) FindByIdentityKey(_ context.Context, k string) (string, error) {
	if id, ok := g[k]; ok {
		return id, nil
	}
	return "", identity.ErrNotFound
}

// Known-author skipping: every strategy emits the author profile with its
// identity key; the resolver yields edge-only for an author already in
// knowledge and a new candidate for one that is not.
func TestKnownAuthorIsEdgeOnlyUnknownIsNew(t *testing.T) {
	ctx := context.Background()
	paper := "https://arxiv.org/abs/1706.03762"
	cases := []struct {
		name    string
		probe   func(lateral.CapturedEvent) ([]lateral.Candidate, error)
		url     string
		typ     string
		authors []lateral.Author
	}{
		{"medium", func(e lateral.CapturedEvent) ([]lateral.Candidate, error) {
			return medium.NewParent(nil).Probe(ctx, e, lateral.ActiveContext{})
		}, "https://medium.com/pub/an-article-abc123", medium.CandidateTypeAuthor,
			[]lateral.Author{{Handle: "pat", Platform: "medium"}}},
		{"substack", func(e lateral.CapturedEvent) ([]lateral.Candidate, error) {
			return substack.NewPost(nil).Probe(ctx, e, lateral.ActiveContext{})
		}, "https://www.astralcodexten.com/p/questionable-metaphors", substack.CandidateTypeAuthor,
			authorxtest.Authors(t, "substack_post_profile", "https://www.astralcodexten.com/p/questionable-metaphors")},
		{"x", func(e lateral.CapturedEvent) ([]lateral.Candidate, error) {
			return x.New().Probe(ctx, e, lateral.ActiveContext{})
		}, "https://x.com/i/web/status/20", x.CandidateTypeProfile,
			authorxtest.Recorded(t, "https://x.com/i/web/status/20", "x_post_page.html")},
		{"linkedin", func(e lateral.CapturedEvent) ([]lateral.Candidate, error) {
			return linkedin.New().Probe(ctx, e, lateral.ActiveContext{})
		}, "https://www.linkedin.com/feed/update/urn:li:activity:7411490079984250880", linkedin.CandidateTypeProfile,
			authorxtest.Recorded(t, "https://www.linkedin.com/feed/update/urn:li:activity:7411490079984250880", "linkedin_post_page.html")},
		{"youtube", func(e lateral.CapturedEvent) ([]lateral.Candidate, error) {
			return youtube.New(nil).Probe(ctx, e, lateral.ActiveContext{})
		}, "https://www.youtube.com/watch?v=dQw4w9WgXcQ", youtube.CandidateTypeChannel,
			[]lateral.Author{{Handle: "RickAstleyYT", Platform: "youtube"}}},
		{"arxiv", func(e lateral.CapturedEvent) ([]lateral.Candidate, error) {
			return arxiv.New(nil).Probe(ctx, e, lateral.ActiveContext{})
		}, paper, arxiv.CandidateTypeAuthor, authorxtest.Authors(t, "arxiv_abs", paper)[:1]},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ev := lateral.CapturedEvent{SourceURL: tc.url}
			ev.Hints.MetaPlatform = "substack" // a custom-domain Substack capture names its platform
			ev.Hints.Authors = tc.authors
			cs, err := tc.probe(ev)
			if err != nil {
				t.Fatal(err)
			}
			var author lateral.Candidate
			for _, c := range cs {
				if c.CandidateType == tc.typ {
					author = c
				}
			}
			if author.IdentityKey == "" {
				t.Fatalf("no author candidate in %+v", cs)
			}
			in := identity.Candidate{URL: author.URL, IdentityKey: author.IdentityKey}
			known, err := identity.NewResolver(graph{author.IdentityKey: "o-1"}).Resolve(ctx, in)
			if err != nil || !known.EdgeOnly || known.CanonicalID != "o-1" {
				t.Fatalf("known author: %+v err %v", known, err)
			}
			fresh, err := identity.NewResolver(graph{}).Resolve(ctx, in)
			if err != nil || fresh.EdgeOnly {
				t.Fatalf("new author: %+v err %v", fresh, err)
			}
		})
	}
}
