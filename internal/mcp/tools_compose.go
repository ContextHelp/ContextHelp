package mcp

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// ComposeStructures are the structures the compose tool takes, as
// internal/compose names them. The mcp package does not import it, so a
// test in the server package holds the two in step.
var ComposeStructures = []string{"answer", "brief", "timeline", "changes", "comparison", "faq", "decisions", "conflicts"}

// ComposeTool writes a topic as a structured document: the consolidated
// statements of every related object, in every language, written in the
// instance's language by its language model, each credited to its original
// passage quoted in the language it was written in. It reads and writes
// nothing in the knowledge graph; it calls the instance's language model.
type ComposeTool struct {
	tc *ToolContext
}

// ComposeRequest is the compose tool's validated arguments.
type ComposeRequest struct {
	About string
	// Structure is one of ComposeStructures; empty lets the instance
	// choose by rule.
	Structure string
	// Language is the output language; empty takes the instance's.
	Language string
	// Tagged, Since and Until narrow the seed search as search's do.
	Tagged       string
	Since, Until string
	// Collections and Objects strictly restrict composition scope.
	Collections []string
	Objects     []string
	// DryRun plans and prices the request without a model call.
	DryRun bool
}

func (t *ComposeTool) Name() string { return "compose" }

func (t *ComposeTool) Description() string {
	return "Write what the knowledge graph says about a topic or question as a structured document in the instance's language: " +
		"an answer, a brief, a timeline, what changed, a comparison, a FAQ, a decision log or the conflicts. Every statement is credited to its original " +
		"passage, quoted verbatim in the language it was written in, with [ref:object#claim] markers; sources that disagree are shown with " +
		"both sides, never resolved. Use it for \"write me a brief on X\", \"what changed\" or \"where do sources disagree\" when you want prose " +
		"rather than the raw statements of consolidate. It calls the instance's language model (slower than consolidate); structure is chosen " +
		"from the question when omitted. It writes nothing to the knowledge graph."
}

func (t *ComposeTool) InputSchema() map[string]any {
	str := func(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
	structures := make([]any, len(ComposeStructures))
	for i, s := range ComposeStructures {
		structures[i] = s
	}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"about": str("The topic or question, in any supported language."),
			"structure": map[string]any{
				"type": "string", "enum": structures,
				"description": "answer (fact lookup), brief (overview), timeline (dated entries), changes (what changed), comparison, faq, decisions, conflicts. Default: chosen from the question.",
			},
			"language": str("Output language (ISO 639-1: en fr es de it ar pt). Default: the instance's language."),
			"tagged": map[string]any{
				"description": "Narrow the seed search to these tags, as in search.",
				"oneOf": []any{
					map[string]any{"type": "string"},
					map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
			},
			"since": str("Only objects created at or after this; RFC 3339 timestamp or YYYY-MM-DD."),
			"until": str("Only objects created before this; RFC 3339 timestamp or YYYY-MM-DD."),
			"collection": map[string]any{
				"description": "Scope composition strictly to one or more collections (by name or ID).",
				"oneOf": []any{
					map[string]any{"type": "string"},
					map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
			},
			"collections": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "Scope composition strictly to these collections (by name or ID).",
			},
			"object": map[string]any{
				"description": "Scope composition strictly to one or more object IDs.",
				"oneOf": []any{
					map[string]any{"type": "string"},
					map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
			},
			"objects": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "Scope composition strictly to these object IDs.",
			},
			"dry_run": map[string]any{"type": "boolean", "description": "Plan and price the request (structure, entities, counts, estimated calls and cost) without calling a model."},
		},
		"required": []string{"about"},
	}
}

func (t *ComposeTool) Invoke(ctx context.Context, args map[string]any) (any, error) {
	req, err := parseComposeArgs(args)
	if err != nil {
		return nil, InvalidParams(err)
	}
	if t.tc == nil || t.tc.ComposeHandler == nil {
		return nil, errors.New("compose handler not configured")
	}
	return t.tc.ComposeHandler(ctx, req)
}

func parseComposeArgs(args map[string]any) (ComposeRequest, error) {
	var req ComposeRequest
	about, ok := args["about"].(string)
	if !ok || about == "" {
		return req, errors.New("missing or empty 'about'")
	}
	req.About = about
	var err error
	if req.Structure, err = stringArg(args, "structure", ""); err != nil {
		return req, err
	}
	if req.Structure != "" && !slices.Contains(ComposeStructures, req.Structure) {
		return req, fmt.Errorf("'structure' must be one of %v, got %q", ComposeStructures, req.Structure)
	}
	if req.Language, err = stringArg(args, "language", ""); err != nil {
		return req, err
	}
	if v, ok := args["dry_run"]; ok && v != nil {
		b, isBool := v.(bool)
		if !isBool {
			return req, errors.New("'dry_run' must be a boolean")
		}
		req.DryRun = b
	}
	if req.Tagged, err = taggedArg(args); err != nil {
		return req, err
	}
	if req.Since, err = instantArg(args, "since"); err != nil {
		return req, err
	}
	if req.Until, err = instantArg(args, "until"); err != nil {
		return req, err
	}
	if req.Collections, err = scopeListArg(args, "collection", "collections"); err != nil {
		return req, err
	}
	if req.Objects, err = scopeListArg(args, "object", "objects"); err != nil {
		return req, err
	}
	return req, nil
}
