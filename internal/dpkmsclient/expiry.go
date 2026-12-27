package dpkmsclient

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// SetObjectExpiry schedules automatic expiration for an existing object.
// When scope is empty the entire object is erased at expiresAt; when non-empty
// only the described data is redacted in place. warning, when not empty, is
// what the instance says the expiry will delete for good.
func (c *Client) SetObjectExpiry(ctx context.Context, objectID string, expiresAt time.Time, scope string) (warning string, err error) {
	body := map[string]any{
		"expires_at": expiresAt.UTC().Format(time.RFC3339),
	}
	if scope != "" {
		body["expiry_scope"] = scope
	}
	var answer struct {
		Warning string `json:"warning"`
	}
	err = c.Do(ctx, Request{
		Method: http.MethodPut,
		Path:   "/api/v1/objects/" + url.PathEscape(objectID) + "/expiry",
		Body:   body,
	}, &answer)
	return answer.Warning, err
}

// ClearObjectExpiry removes any scheduled expiration from an existing object.
func (c *Client) ClearObjectExpiry(ctx context.Context, objectID string) error {
	return c.Do(ctx, Request{
		Method: http.MethodDelete,
		Path:   "/api/v1/objects/" + url.PathEscape(objectID) + "/expiry",
	}, nil)
}
