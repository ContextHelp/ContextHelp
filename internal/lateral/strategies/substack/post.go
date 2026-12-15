package substack

import (
	"context"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/lateral"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/strategies/authors"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/strategies/customdomain"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/strategies/identitykey"
)

// PostStrategy claims /p/<slug> single-post URLs. Specificity 3.
type PostStrategy struct {
	Client SubstackClient
}

func NewPost(c SubstackClient) *PostStrategy { return &PostStrategy{Client: c} }

func (*PostStrategy) ID() string                     { return IDPost }
func (*PostStrategy) Family() lateral.StrategyFamily { return lateral.FamilyPlatform }
func (*PostStrategy) Preconditions() []string        { return nil }

func (*PostStrategy) Applies(_ context.Context, ev lateral.CapturedEvent) lateral.AppliesResult {
	d := customdomain.Detect(ev.SourceURL, hintsFromEvent(ev))
	if d.Platform != customdomain.PlatformSubstack {
		return lateral.AppliesResult{}
	}
	_, parts, err := parseURL(ev.SourceURL)
	if err != nil || len(parts) < 2 {
		return lateral.AppliesResult{}
	}
	if parts[0] == "p" && parts[1] != "" {
		return lateral.AppliesResult{Matches: true, Specificity: 3}
	}
	return lateral.AppliesResult{}
}

func (s *PostStrategy) Probe(ctx context.Context, ev lateral.CapturedEvent, _ lateral.ActiveContext) ([]lateral.Candidate, error) {
	u, parts, err := parseURL(ev.SourceURL)
	if err != nil || len(parts) < 2 {
		return nil, err
	}
	host := strings.ToLower(u.Hostname())
	slug := canonicalSlug(ctx, host, s.Client)
	root := canonicalRoot(slug)
	postSlug := parts[1]

	postKey := identitykey.Build("substack", identitykey.EntityPost, slug, postSlug)
	pubKey := identitykey.Build("substack", identitykey.EntityPublication, slug)

	out := []lateral.Candidate{
		{
			URL:           root + "/p/" + postSlug,
			CandidateType: CandidateTypePost,
			Strategy:      IDPost,
			IdentityKey:   postKey,
			Preview:       map[string]any{"slug": slug, "post": postSlug},
		},
		{
			URL:           root,
			CandidateType: CandidateTypePublication,
			Strategy:      IDPost,
			IdentityKey:   pubKey,
			Preview:       map[string]any{"slug": slug},
		},
		{
			URL:           root + "/p/" + postSlug + "/comments",
			CandidateType: CandidateTypePost,
			Strategy:      IDPost,
			IdentityKey:   postKey,
			Preview:       map[string]any{"slug": slug, "post": postSlug, "facet": "comments"},
		},
	}
	// The byline person, when the capture linked a substack.com profile.
	// Substack is capture-metadata only: no network fallback.
	for _, a := range authors.For(ctx, ev, "substack", nil) {
		if a.Handle == "" {
			continue
		}
		out = authors.Append(out, lateral.Candidate{
			URL:           "https://substack.com/@" + a.Handle,
			CandidateType: CandidateTypeAuthor,
			Strategy:      IDPost,
			IdentityKey:   identitykey.Build("substack", identitykey.EntityProfile, a.Handle),
			Preview:       map[string]any{"handle": a.Handle, "name": a.Name},
		})
	}
	return out, nil
}
