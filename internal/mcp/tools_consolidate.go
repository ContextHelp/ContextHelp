package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ConsolidateTool returns the knowledge set of a topic: the statements
// every related object makes, in every language, duplicates merged,
// conflicts kept whole, each with its quote in the language it was
// written in. It reads only; it runs no model but the query embedding.
type ConsolidateTool struct {
	tc *ToolContext
}

// ConsolidateRequest is the consolidate tool's validated arguments.
type ConsolidateRequest struct {
	Query string
	// Language is the output language; empty takes the instance's.
	Language string
	// Limit caps the statements of a page (1..500); 0 takes the default.
	Limit  int
	Cursor string
	// Tagged, Since and Until narrow the seed search as search's do.
	Tagged       string
	Since, Until string
	// Collections and Objects strictly restrict consolidation scope.
	Collections []string
	Objects     []string
}

func (t *ConsolidateTool) Name() string { return "consolidate" }

func (t *ConsolidateTool) Description() string {
	return "Gather what the knowledge graph says about a topic or question across every language: " +
		"statements deduplicated across sources, each with its verbatim quote, its object, language and date, " +
		"conflicting or superseded statements kept together as threads with both sides, grouped by entity. " +
		"Use it for \"what do we know about X\", \"what changed\" or \"where do sources disagree\" instead of reading " +
		"search hits one by one. coverage reports how much it reached (claims or objects_only, link_coverage, " +
		"truncation); next continues a long set. Read-only; it writes nothing and calls no language model."
}

func (t *ConsolidateTool) InputSchema() map[string]any {
	str := func(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"query":    str("The topic or question, in any supported language."),
			"language": str("Output language (ISO 639-1: en fr es de it ar pt) for entity labels and fixed words. Default: the instance's language."),
			"limit": map[string]any{
				"type": "integer", "minimum": 1, "maximum": 500,
				"description": "Statements per page. Default: the instance's bound (60).",
			},
			"cursor": str("The next value of an earlier answer to the same query: its following page."),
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
				"description": "Scope consolidation strictly to one or more collections (by name or ID).",
				"oneOf": []any{
					map[string]any{"type": "string"},
					map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
			},
			"collections": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "Scope consolidation strictly to these collections (by name or ID).",
			},
			"object": map[string]any{
				"description": "Scope consolidation strictly to one or more object IDs.",
				"oneOf": []any{
					map[string]any{"type": "string"},
					map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
			},
			"objects": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "Scope consolidation strictly to these object IDs.",
			},
		},
		"required": []string{"query"},
	}
}

func (t *ConsolidateTool) Invoke(ctx context.Context, args map[string]any) (any, error) {
	req, err := parseConsolidateArgs(args)
	if err != nil {
		return nil, InvalidParams(err)
	}
	if t.tc == nil || t.tc.ConsolidateHandler == nil {
		return nil, errors.New("consolidate handler not configured")
	}
	return t.tc.ConsolidateHandler(ctx, req)
}

func parseConsolidateArgs(args map[string]any) (ConsolidateRequest, error) {
	var req ConsolidateRequest
	query, ok := args["query"].(string)
	if !ok || query == "" {
		return req, errors.New("missing or empty 'query'")
	}
	req.Query = query
	var err error
	if req.Language, err = stringArg(args, "language", ""); err != nil {
		return req, err
	}
	if req.Cursor, err = stringArg(args, "cursor", ""); err != nil {
		return req, err
	}
	if v, ok := args["limit"]; ok {
		n, isNum := v.(float64)
		if !isNum || n != float64(int(n)) {
			return req, errors.New("'limit' must be an integer")
		}
		req.Limit = min(max(int(n), 1), 500)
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

// scopeListArg parses singular and/or plural scope parameters (string or
// array of strings), trims whitespace, rejects empty or non-string entries,
// and returns a deduplicated slice preserving order.
func scopeListArg(args map[string]any, singular, plural string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, key := range []string{singular, plural} {
		raw, ok := args[key]
		if !ok || raw == nil {
			continue
		}
		vals, err := stringOrSliceArg(key, raw)
		if err != nil {
			return nil, err
		}
		for _, v := range vals {
			trimmed := strings.TrimSpace(v)
			if trimmed == "" {
				return nil, fmt.Errorf("'%s' must not contain empty values", key)
			}
			if !seen[trimmed] {
				seen[trimmed] = true
				out = append(out, trimmed)
			}
		}
	}
	return out, nil
}

func stringOrSliceArg(key string, raw any) ([]string, error) {
	switch v := raw.(type) {
	case string:
		return []string{v}, nil
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("'%s' items must be strings, got %T", key, item)
			}
			out = append(out, s)
		}
		return out, nil
	case []string:
		return v, nil
	default:
		return nil, fmt.Errorf("'%s' must be a string or an array of strings, got %T", key, raw)
	}
}
