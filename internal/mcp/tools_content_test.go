package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func contentContext(got *ContentRequest) ToolContext {
	return ToolContext{ContentHandler: func(_ context.Context, req ContentRequest) (any, error) {
		*got = req
		return map[string]any{"body": "text [ref:a]", "format": req.Format}, nil
	}}
}

func callContent(t *testing.T, srv *Server, args string) *JSONRPCResponse {
	t.Helper()
	return post(t, srv, `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"content","arguments":`+args+`}}`)
}

// The content tool is listed only on a server wired for generation, and
// it can generate, never save.
func TestContentTool_ListedOnlyWhenWired(t *testing.T) {
	names := func(srv *Server) []string {
		resp := post(t, srv, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
		var out []string
		for _, tool := range resp.Result.(map[string]any)["tools"].([]any) {
			out = append(out, tool.(map[string]any)["name"].(string))
		}
		return out
	}
	if got := strings.Join(names(New(ToolContext{})), ","); strings.Contains(got, "content") {
		t.Errorf("content listed without a handler: %s", got)
	}
	var req ContentRequest
	srv := New(contentContext(&req))
	if got := strings.Join(names(srv), ","); !strings.Contains(got, "content") {
		t.Errorf("content missing: %s", got)
	}
	var schema map[string]any
	for _, tool := range post(t, srv, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`).Result.(map[string]any)["tools"].([]any) {
		if tool.(map[string]any)["name"] == "content" {
			schema = tool.(map[string]any)["inputSchema"].(map[string]any)
		}
	}
	props := schema["properties"].(map[string]any)
	for _, banned := range []string{"save", "tags", "new", "include_generated"} {
		if _, ok := props[banned]; ok {
			t.Errorf("the generate-only tool exposes %q", banned)
		}
	}
}

func TestContentTool_PassesScopeThrough(t *testing.T) {
	var got ContentRequest
	srv := New(contentContext(&got))
	resp := callContent(t, srv, `{"instruction":"into slides","tagged":["+a","b"],"since":"2026-03-01","until":"2026-04-01",
		"source":"/notes/","session":"s1","ids":["x","y"],"query":"auth","mention":"@ui.best-practice","format":"slides","titled":true,"no_citations":true}`)
	if resp.Error != nil {
		t.Fatalf("error: %+v", resp.Error)
	}
	want := ContentRequest{
		Instruction: "into slides", Tagged: "+a,b", Since: "2026-03-01", Until: "2026-04-01",
		Source: "/notes/", Session: "s1", IDs: []string{"x", "y"}, Query: "auth", Mention: "@ui.best-practice",
		Format: "slides", Titled: true, NoCitations: true,
	}
	b1, _ := json.Marshal(got)
	b2, _ := json.Marshal(want)
	if string(b1) != string(b2) {
		t.Errorf("request =\n%s\nwant\n%s", b1, b2)
	}

	got = ContentRequest{}
	if resp := callContent(t, srv, `{"type":"brief","tagged":"ux"}`); resp.Error != nil || got.Type != "brief" {
		t.Errorf("type: %+v %+v", resp.Error, got)
	}

	// Inline template text, no registry.
	got = ContentRequest{}
	if resp := callContent(t, srv, `{"template":"Hi {{name}}","tagged":"ux","strict":true}`); resp.Error != nil || got.Template != "Hi {{name}}" || !got.Strict {
		t.Errorf("template: %+v %+v", resp.Error, got)
	}
}

func TestContentTool_BadArgumentsAreInvalidParams(t *testing.T) {
	var got ContentRequest
	srv := New(contentContext(&got))
	for name, args := range map[string]string{
		"neither":                  `{"tagged":"ux"}`,
		"both":                     `{"instruction":"x","type":"brief","tagged":"ux"}`,
		"template and instruction": `{"instruction":"x","template":"{{a}}","tagged":"ux"}`,
		"strict type":              `{"type":"brief","tagged":"ux","strict":"yes"}`,
		"save":                     `{"instruction":"x","tagged":"ux","save":true}`,
		"bad type":                 `{"type":"memo","tagged":"ux"}`,
		"bad format":               `{"instruction":"x","tagged":"ux","format":"pdf"}`,
		"bad tagged":               `{"instruction":"x","tagged":"+"}`,
		"bad since":                `{"instruction":"x","since":"April 1"}`,
		"bad ids":                  `{"instruction":"x","ids":[1]}`,
		"titled type":              `{"instruction":"x","tagged":"ux","titled":"yes"}`,
	} {
		t.Run(name, func(t *testing.T) {
			resp := callContent(t, srv, args)
			if resp.Error == nil || resp.Error.Code != ErrInvalidParams {
				t.Errorf("want invalid params, got %+v", resp)
			}
		})
	}
	if got.Instruction != "" || got.Type != "" {
		t.Error("a refused call reached the handler")
	}
}
