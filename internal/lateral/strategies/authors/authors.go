// Package authors is the shared author-profile plumbing of the platform
// strategies: pick the capture's authors for one platform, and append a
// candidate only when no candidate with that identity key is out yet.
//
// Whether the author is already in knowledge is not decided here. The
// strategy always emits the profile candidate with its identity key; the
// identity resolver downstream turns a known key into an edge-only result
// and an unknown one into a new candidate.
package authors

import (
	"context"

	"github.com/ideacrafterslabs/ctxt/internal/lateral"
)

// For returns the captured authors on platform, at most lateral.MaxAuthors.
// They come from the capture's hints; only when the capture carried no
// author at all, and r is non-nil, does r look the page up. A resolver
// error yields no authors (the lookup is best effort).
func For(ctx context.Context, ev lateral.CapturedEvent, platform string, r lateral.AuthorResolver) []lateral.Author {
	as := ev.Hints.Authors
	if len(as) == 0 && r != nil {
		if got, err := r.ResolveAuthors(ctx, ev.SourceURL); err == nil {
			as = got
		}
	}
	var out []lateral.Author
	for _, a := range as {
		if a.Platform != platform || (a.Handle == "" && a.Name == "") {
			continue
		}
		out = append(out, a)
		if len(out) == lateral.MaxAuthors {
			break
		}
	}
	return out
}

// Append adds c to out unless a candidate with the same non-empty
// identity key is already there.
func Append(out []lateral.Candidate, c lateral.Candidate) []lateral.Candidate {
	if c.IdentityKey != "" {
		for _, e := range out {
			if e.IdentityKey == c.IdentityKey {
				return out
			}
		}
	}
	return append(out, c)
}
