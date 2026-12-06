package http

import (
	"context"
	"errors"
	"fmt"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/content"
	"github.com/ideacrafterslabs/ctxt/internal/mcp"
	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// mcpContentHandler runs the MCP content tool through service.Content,
// the engine behind POST /api/v1/content. It generates and never stores:
// the request it builds carries no save. The mount's read:mcp scope is
// not generation's: the caller must hold content:generate as well.
func mcpContentHandler(svc *service.Service) func(context.Context, mcp.ContentRequest) (any, error) {
	return func(ctx context.Context, r mcp.ContentRequest) (any, error) {
		// A private instance attaches no principal: every caller is the owner.
		if p, ok := authn.FromContext(ctx); ok && !p.HasScope(authn.ScopeContentGenerate) {
			return nil, fmt.Errorf("missing scope %s", authn.ScopeContentGenerate)
		}
		req := content.Request{
			Scope: content.Scope{
				Tagged: r.Tagged, Mention: r.Mention, Since: r.Since, Until: r.Until,
				Source: r.Source, Session: r.Session, IDs: r.IDs, Query: r.Query,
			},
			Options: content.Options{Format: r.Format, Titled: r.Titled, NoCitations: r.NoCitations, Strict: r.Strict},
		}
		switch {
		case r.Type != "":
			req.Mode, req.Type = content.ModeType, r.Type
		case r.Template != "":
			req.Mode, req.Template = content.ModeTemplate, r.Template
		default:
			req.Mode, req.Instruction = content.ModePrompt, r.Instruction
		}
		res, err := svc.Content(ctx, req)
		if errors.Is(err, content.ErrInvalid) {
			return nil, mcp.InvalidParams(errors.New(trimInvalid(err)))
		}
		if err != nil {
			return nil, err
		}
		return res, nil
	}
}
