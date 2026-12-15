package authorx

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/ideacrafterslabs/ctxt/internal/lateral"
)

// userAgent identifies the lookup without naming a browser or a person.
const userAgent = "ctxt-author-lookup/1"

// maxPage bounds how much of a page the resolver reads.
const maxPage = 4 << 20

// HTTPResolver is the lateral.AuthorResolver that fetches the page and
// runs Extract on it. Client must be a guarded client (safefetch's
// Guard.Client) in production; a nil Client resolves nothing, so wiring
// none keeps lateral off the network. A non-2xx page (a bot wall, a
// missing page) yields no author and no error.
type HTTPResolver struct {
	Client *http.Client
}

var _ lateral.AuthorResolver = (*HTTPResolver)(nil)

// ResolveAuthors implements lateral.AuthorResolver.
func (r *HTTPResolver) ResolveAuthors(ctx context.Context, pageURL string) ([]lateral.Author, error) {
	if r == nil || r.Client == nil {
		return nil, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("authorx: %w", err)
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := r.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("authorx: fetch: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, nil
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxPage))
	if err != nil {
		return nil, fmt.Errorf("authorx: read: %w", err)
	}
	return Extract(pageURL, b), nil
}
