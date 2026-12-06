package mcp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ContentTool generates text from the user's knowledge: a named type or a
// free instruction over a scope. It never saves (ADR-090 §11): the
// result is returned, nothing is stored, which keeps this surface
// read-only. Storing a result goes through the CLI or the HTTP API,
// under content:save.
type ContentTool struct {
	tc *ToolContext
}

// ContentTypes and ContentFormats are the tool's enumerations; the engine
// owns the meanings.
var (
	ContentTypes   = []string{"brief", "plan", "summary", "draft"}
	ContentFormats = []string{"markdown", "slides", "email", "json"}
)

// ContentRequest is the content tool's validated arguments: exactly one
// of Type and Instruction, a scope, and the output options.
type ContentRequest struct {
	Type        string   `json:"type,omitempty"`
	Instruction string   `json:"instruction,omitempty"`
	Template    string   `json:"template,omitempty"`
	Tagged      string   `json:"tagged,omitempty"`
	Mention     string   `json:"mention,omitempty"`
	Since       string   `json:"since,omitempty"`
	Until       string   `json:"until,omitempty"`
	Source      string   `json:"source,omitempty"`
	Session     string   `json:"session,omitempty"`
	IDs         []string `json:"ids,omitempty"`
	Query       string   `json:"query,omitempty"`
	Format      string   `json:"format,omitempty"`
	Titled      bool     `json:"titled,omitempty"`
	NoCitations bool     `json:"no_citations,omitempty"`
	Strict      bool     `json:"strict,omitempty"`
}

func (t *ContentTool) Name() string { return "content" }

func (t *ContentTool) Description() string {
	return "Write text from the user's own knowledge: give a named type (brief, plan, summary, draft) or a free " +
		"\"instruction\" (for example \"into a 10 slide presentation\", \"a cold email to the CTO\"), and a scope " +
		"(tags, a time range, a source folder, a session, explicit ids, or a query; an empty scope is refused). " +
		"The text cites its sources as [ref:ID]; citations outside the scope are removed and uncited text is refused. " +
		"Returns the text, the sources read with whether each was cited, and how many objects fit the model's budget. " +
		"Generates only: nothing is stored. Use search first when you need to find objects, content when you need prose."
}

func (t *ContentTool) InputSchema() map[string]any {
	str := func(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"type":        map[string]any{"type": "string", "enum": ContentTypes, "description": "A named type. Give this or instruction."},
			"instruction": str("A free instruction. Give this, type or template."),
			"template": str("Template text to fill from the scope: slots {{name}} (required), {{name?}} (optional), " +
				"{{name: hint}}, {{?name}} (optional, its line dropped when unfilled), \\{{ for a literal. A slot is " +
				"filled only from a source with a quote that occurs in it; otherwise it stays [[UNFILLED: name]]. " +
				"Give this, type or instruction."),
			"tagged": map[string]any{
				"description": "Scope: objects with these tags; a comma-separated string or an array. A leading + requires a tag.",
				"oneOf": []any{
					map[string]any{"type": "string"},
					map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
			},
			"mention": str("Scope: objects mentioning this entity (@ns.slug)."),
			"since":   str("Scope: created at or after this. RFC 3339 timestamp or YYYY-MM-DD."),
			"until":   str("Scope: created before this. RFC 3339 timestamp or YYYY-MM-DD."),
			"source":  str("Scope: a watched folder path prefix, an adapter name or a source-key prefix."),
			"session": str("Scope: one session id."),
			"ids": map[string]any{
				"type": "array", "items": map[string]any{"type": "string"},
				"description": "Scope: these objects.",
			},
			"query":        str("Scope: narrow the rest to full-text hits for this query."),
			"format":       map[string]any{"type": "string", "enum": ContentFormats, "description": "Output format. Default: inferred from the instruction, else markdown. json returns title, topics and body."},
			"titled":       map[string]any{"type": "boolean", "description": "Ask for a title and at most two justified topics."},
			"no_citations": map[string]any{"type": "boolean", "description": "Leave the [ref:ID] markers out of the text."},
			"strict":       map[string]any{"type": "boolean", "description": "Template only: fail when a required slot stays unfilled."},
		},
		"required": []string{},
	}
}

func (t *ContentTool) Invoke(ctx context.Context, args map[string]any) (any, error) {
	req, err := parseContentArgs(args)
	if err != nil {
		return nil, InvalidParams(err)
	}
	if t.tc == nil || t.tc.ContentHandler == nil {
		return nil, errors.New("content handler not configured")
	}
	return t.tc.ContentHandler(ctx, req)
}

// contentArgNames are the arguments the tool takes; anything else, save
// above all, is refused.
var contentArgNames = []string{
	"type", "instruction", "template", "tagged", "mention", "since", "until", "source", "session",
	"ids", "query", "format", "titled", "no_citations", "strict",
}

func parseContentArgs(args map[string]any) (ContentRequest, error) {
	var req ContentRequest
	for name := range args {
		if !slices.Contains(contentArgNames, name) {
			return req, fmt.Errorf("unknown argument %q: this tool generates and never stores (known: %s)", name, strings.Join(contentArgNames, ", "))
		}
	}
	var err error
	for name, dst := range map[string]*string{
		"type": &req.Type, "instruction": &req.Instruction, "template": &req.Template, "mention": &req.Mention,
		"source": &req.Source, "session": &req.Session, "query": &req.Query, "format": &req.Format,
	} {
		if *dst, err = stringArg(args, name, ""); err != nil {
			return req, err
		}
	}
	if err := checkContentChoice(req); err != nil {
		return req, err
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
	if req.IDs, err = idsArg(args); err != nil {
		return req, err
	}
	for name, dst := range map[string]*bool{"titled": &req.Titled, "no_citations": &req.NoCitations, "strict": &req.Strict} {
		if v, ok := args[name]; ok && v != nil {
			b, isBool := v.(bool)
			if !isBool {
				return req, fmt.Errorf("'%s' must be a boolean, got %T", name, v)
			}
			*dst = b
		}
	}
	return req, nil
}

// checkContentChoice checks the type or instruction and the format.
func checkContentChoice(req ContentRequest) error {
	given := 0
	for _, v := range []string{req.Type, req.Instruction, req.Template} {
		if v != "" {
			given++
		}
	}
	if given != 1 {
		return errors.New("give exactly one of 'type', 'instruction' and 'template'")
	}
	if req.Type != "" && !slices.Contains(ContentTypes, req.Type) {
		return fmt.Errorf("'type' must be one of %v, got %q", ContentTypes, req.Type)
	}
	if req.Format != "" && !slices.Contains(ContentFormats, req.Format) {
		return fmt.Errorf("'format' must be one of %v, got %q", ContentFormats, req.Format)
	}
	return nil
}

// idsArg reads the ids argument, an array of non-empty strings.
func idsArg(args map[string]any) ([]string, error) {
	v, ok := args["ids"]
	if !ok || v == nil {
		return nil, nil
	}
	list, isList := v.([]any)
	if !isList {
		return nil, fmt.Errorf("'ids' must be an array of strings, got %T", v)
	}
	var ids []string
	for _, e := range list {
		s, ok := e.(string)
		if !ok || s == "" {
			return nil, fmt.Errorf("'ids' items must be non-empty strings, got %v", e)
		}
		ids = append(ids, s)
	}
	return ids, nil
}
