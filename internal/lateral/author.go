package lateral

import "context"

// Author is the author of captured content as the capture saw it.
// Platform names the network the profile lives on ("medium", "x",
// "youtube", ...); empty when the capture could not attribute one.
// Handle is the platform handle without a leading "@". ProfileURL is
// the author's profile page when the page linked one. Name alone is
// not enough for a strategy to emit a profile candidate.
type Author struct {
	Name       string
	Handle     string
	ProfileURL string
	Platform   string
}

// AuthorResolver looks an author up over the network for a page whose
// capture carried none. It is optional: a nil resolver means no network
// call is ever made. Strategies only hold one for platforms they may
// call; X never does.
type AuthorResolver interface {
	ResolveAuthors(ctx context.Context, pageURL string) ([]Author, error)
}

// MaxAuthors caps the author-profile candidates one capture can emit.
const MaxAuthors = 5
