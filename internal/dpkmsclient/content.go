package dpkmsclient

import (
	"context"

	"github.com/ideacrafterslabs/ctxt/internal/content"
)

// Content runs one generation (POST /api/v1/content, ADR-090). The
// request and the result are the engine's own types: the CLI, the HTTP
// endpoint and the MCP tool share them.
func (c *Client) Content(ctx context.Context, req content.Request) (*content.Result, error) {
	var out content.Result
	if err := c.Post(ctx, "/api/v1/content", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
