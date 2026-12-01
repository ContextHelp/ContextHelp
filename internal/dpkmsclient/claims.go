package dpkmsclient

import (
	"context"
	"net/url"
	"strconv"

	"github.com/ideacrafterslabs/ctxt/internal/claimlink"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// ClaimQuery selects the claims ListClaims returns; every field narrows.
type ClaimQuery struct {
	Object string
	Entity string
	Lang   string
	Kind   string
	Limit  int
}

// ListClaims lists the claims the caller may see, from GET /api/v1/claims.
// A claim is visible only with its object. An unknown object is a
// NOT_FOUND error.
func (c *Client) ListClaims(ctx context.Context, q ClaimQuery) ([]storage.ClaimView, error) {
	v := url.Values{}
	for k, s := range map[string]string{"object": q.Object, "entity": q.Entity, "lang": q.Lang, "kind": q.Kind} {
		if s != "" {
			v.Set(k, s)
		}
	}
	if q.Limit > 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	var out struct {
		Data []storage.ClaimView `json:"data"`
	}
	if err := c.Get(ctx, "/api/v1/claims", v, &out); err != nil {
		return nil, err
	}
	return out.Data, nil
}

// GetClaim returns the claim with node ID id (<object>/claim/<n>), from
// GET /api/v1/claims/{object}/{n}. An unknown or hidden claim is a
// NOT_FOUND error.
func (c *Client) GetClaim(ctx context.Context, object string, n int) (*storage.ClaimView, error) {
	var out storage.ClaimView
	if err := c.Get(ctx, "/api/v1/claims/"+url.PathEscape(object)+"/"+strconv.Itoa(n), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ClaimLinkQuery selects the claim links ListClaimLinks returns: those of
// one object or of one claim.
type ClaimLinkQuery struct {
	Object string
	Claim  string
	Type   string
	Limit  int
}

// ListClaimLinks lists the links between claims the caller may see, from
// GET /api/v1/claims/links. An unknown or hidden object or claim is a
// NOT_FOUND error.
func (c *Client) ListClaimLinks(ctx context.Context, q ClaimLinkQuery) ([]claimlink.LinkView, error) {
	v := url.Values{}
	for k, s := range map[string]string{"object": q.Object, "claim": q.Claim, "type": q.Type} {
		if s != "" {
			v.Set(k, s)
		}
	}
	if q.Limit > 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	var out struct {
		Data []claimlink.LinkView `json:"data"`
	}
	if err := c.Get(ctx, "/api/v1/claims/links", v, &out); err != nil {
		return nil, err
	}
	return out.Data, nil
}
