package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// AuthoritySource is the source the access authority acts under: the
// holds it places and releases, and the erasures it orders, carry it.
const AuthoritySource = "bos"

// ErrNotAuthority is returned when a caller that is not the access
// authority asks to act under the authority's source or names the
// authority as the actor. Nothing is changed.
var ErrNotAuthority = errors.New("only the access authority may act as the authority")

type authorityKey struct{}

// WithAuthority marks ctx as acting for the access authority. Only the
// serving layer sets it, once it has admitted the configured authority
// peer (the check that guards the access routes), and the obligation
// receiver, which that same check guards. A source named in a request
// never sets it.
func WithAuthority(ctx context.Context) context.Context {
	return context.WithValue(ctx, authorityKey{}, true)
}

// IsAuthority reports whether ctx acts for the access authority.
func IsAuthority(ctx context.Context) bool {
	v, _ := ctx.Value(authorityKey{}).(bool)
	return v
}

// actingAs resolves the source and actor of a hold or erasure request.
// An empty source is the operator's. Any other source is the access
// authority's, and only a context acting for the authority may use it;
// a caller that is not the authority may not name it as the actor
// either. The actor defaults to the source.
func actingAs(ctx context.Context, source, actor string) (src, by string, err error) {
	src = strings.TrimSpace(source)
	if src == "" {
		src = defaultOperatorSource
	}
	by = strings.TrimSpace(actor)
	authority := IsAuthority(ctx)
	if src != defaultOperatorSource && (src != AuthoritySource || !authority) {
		return "", "", fmt.Errorf("%w: source %q is reserved; callers other than the access authority act as %q", ErrNotAuthority, src, defaultOperatorSource)
	}
	if !authority && strings.EqualFold(by, AuthoritySource) {
		return "", "", fmt.Errorf("%w: %q names the access authority", ErrNotAuthority, by)
	}
	if by == "" {
		by = src
	}
	return src, by, nil
}
