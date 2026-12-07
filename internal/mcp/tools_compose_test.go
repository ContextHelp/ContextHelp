package mcp

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
)

func callCompose(t *testing.T, srv *Server, args string) *JSONRPCResponse {
	t.Helper()
	return post(t, srv, `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"compose","arguments":`+args+`}}`)
}

func TestComposeTool_ListedAndPassesArguments(t *testing.T) {
	var got ComposeRequest
	srv := New(ToolContext{ComposeHandler: func(_ context.Context, req ComposeRequest) (any, error) {
		got = req
		return map[string]any{"text": "# x", "calls": 1}, nil
	}})
	list := post(t, srv, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	found := false
	for _, tl := range list.Result.(map[string]any)["tools"].([]any) {
		if tl.(map[string]any)["name"] == "compose" {
			found = true
		}
	}
	if !found {
		t.Fatal("compose is not listed")
	}
	resp := callCompose(t, srv, `{"about":"Zorblax","structure":"timeline","language":"fr","tagged":["+a,b"],"since":"2026-09-01","dry_run":true}`)
	if resp.Error != nil {
		t.Fatalf("unexpected error: %+v", resp.Error)
	}
	if got.About != "Zorblax" || got.Structure != "timeline" || got.Language != "fr" || got.Tagged != "+a,b" || got.Since != "2026-09-01" || !got.DryRun {
		t.Errorf("request = %+v", got)
	}
	text := resp.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var inner map[string]any
	if err := json.Unmarshal([]byte(text), &inner); err != nil || inner["text"] == nil {
		t.Errorf("result text = %q, %v", text, err)
	}
}

func TestComposeTool_RejectsBadArguments(t *testing.T) {
	srv := New(ToolContext{ComposeHandler: func(context.Context, ComposeRequest) (any, error) { return nil, nil }})
	for _, args := range []string{`{}`, `{"about":""}`, `{"about":"x","structure":"essay"}`, `{"about":"x","dry_run":"yes"}`, `{"about":"x","since":"yesterday"}`, `{"about":"x","language":3}`} {
		resp := callCompose(t, srv, args)
		if resp.Error == nil || resp.Error.Code != ErrInvalidParams {
			t.Errorf("%s: error = %+v, want invalid params", args, resp.Error)
		}
	}
}

func TestComposeTool_NoHandlerIsAnError(t *testing.T) {
	resp := callCompose(t, New(ToolContext{}), `{"about":"x"}`)
	if resp.Error == nil {
		t.Fatal("expected an error without a handler")
	}
}

func TestComposeTool_ScopeArguments(t *testing.T) {
	var got ComposeRequest
	srv := New(ToolContext{ComposeHandler: func(_ context.Context, req ComposeRequest) (any, error) {
		got = req
		return map[string]any{"text": "# x"}, nil
	}})

	resp := callCompose(t, srv, `{"about":"sleep","collection":["show-a","show-b"],"object":"ep-1","objects":["ep-1","ep-2"]}`)
	if resp.Error != nil {
		t.Fatalf("unexpected error: %+v", resp.Error)
	}
	if !slices.Equal(got.Collections, []string{"show-a", "show-b"}) {
		t.Errorf("collections = %v, want [show-a show-b]", got.Collections)
	}
	if !slices.Equal(got.Objects, []string{"ep-1", "ep-2"}) {
		t.Errorf("objects = %v, want [ep-1 ep-2]", got.Objects)
	}

	for _, bad := range []string{
		`{"about":"x","collection":""}`,
		`{"about":"x","collections":[123]}`,
		`{"about":"x","object":false}`,
		`{"about":"x","objects":["  "]}`,
	} {
		resp := callCompose(t, srv, bad)
		if resp.Error == nil || resp.Error.Code != ErrInvalidParams {
			t.Errorf("%s: error = %+v, want invalid params", bad, resp.Error)
		}
	}
}
