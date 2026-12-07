package mcp

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
)

func callConsolidate(t *testing.T, srv *Server, args string) *JSONRPCResponse {
	t.Helper()
	return post(t, srv, `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"consolidate","arguments":`+args+`}}`)
}

func TestConsolidateTool_ListedAndPassesArguments(t *testing.T) {
	var got ConsolidateRequest
	srv := New(ToolContext{ConsolidateHandler: func(_ context.Context, req ConsolidateRequest) (any, error) {
		got = req
		return map[string]any{"statements": []any{}, "coverage": map[string]any{"basis": "objects_only"}}, nil
	}})

	list := post(t, srv, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	found := false
	for _, tl := range list.Result.(map[string]any)["tools"].([]any) {
		if tl.(map[string]any)["name"] == "consolidate" {
			found = true
		}
	}
	if !found {
		t.Fatal("consolidate is not listed")
	}

	resp := callConsolidate(t, srv, `{"query":"Zorblax","language":"fr","limit":9999,"cursor":"p1","tagged":["+a,b"],"since":"2026-09-01"}`)
	if resp.Error != nil {
		t.Fatalf("unexpected error: %+v", resp.Error)
	}
	if got.Query != "Zorblax" || got.Language != "fr" || got.Limit != 500 || got.Cursor != "p1" || got.Tagged != "+a,b" || got.Since != "2026-09-01" {
		t.Errorf("request = %+v", got)
	}
	text := resp.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var inner map[string]any
	if err := json.Unmarshal([]byte(text), &inner); err != nil || inner["coverage"] == nil {
		t.Errorf("result text = %q, %v", text, err)
	}
}

func TestConsolidateTool_RejectsBadArguments(t *testing.T) {
	srv := New(ToolContext{ConsolidateHandler: func(context.Context, ConsolidateRequest) (any, error) { return nil, nil }})
	for _, args := range []string{`{}`, `{"query":""}`, `{"query":"x","limit":"many"}`, `{"query":"x","limit":1.5}`, `{"query":"x","since":"yesterday"}`, `{"query":"x","language":3}`} {
		resp := callConsolidate(t, srv, args)
		if resp.Error == nil || resp.Error.Code != ErrInvalidParams {
			t.Errorf("%s: error = %+v, want invalid params", args, resp.Error)
		}
	}
}

func TestConsolidateTool_NoHandlerIsAnError(t *testing.T) {
	resp := callConsolidate(t, New(ToolContext{}), `{"query":"x"}`)
	if resp.Error == nil {
		t.Fatal("expected an error without a handler")
	}
}

func TestConsolidateTool_ScopeArguments(t *testing.T) {
	var got ConsolidateRequest
	srv := New(ToolContext{ConsolidateHandler: func(_ context.Context, req ConsolidateRequest) (any, error) {
		got = req
		return map[string]any{"statements": []any{}}, nil
	}})

	resp := callConsolidate(t, srv, `{"query":"light","collection":"huberman-lab","collections":["sleep-research","huberman-lab"],"object":"ep-1","objects":["ep-2","ep-1"]}`)
	if resp.Error != nil {
		t.Fatalf("unexpected error: %+v", resp.Error)
	}
	if !slices.Equal(got.Collections, []string{"huberman-lab", "sleep-research"}) {
		t.Errorf("collections = %v, want [huberman-lab sleep-research]", got.Collections)
	}
	if !slices.Equal(got.Objects, []string{"ep-1", "ep-2"}) {
		t.Errorf("objects = %v, want [ep-1 ep-2]", got.Objects)
	}

	for _, bad := range []string{
		`{"query":"x","collection":""}`,
		`{"query":"x","collection":123}`,
		`{"query":"x","collections":["ok",42]}`,
		`{"query":"x","object":"  "}`,
		`{"query":"x","objects":[""]}`,
	} {
		resp := callConsolidate(t, srv, bad)
		if resp.Error == nil || resp.Error.Code != ErrInvalidParams {
			t.Errorf("%s: error = %+v, want invalid params", bad, resp.Error)
		}
	}
}
