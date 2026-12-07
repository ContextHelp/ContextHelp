package http

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/compose"
	"github.com/ideacrafterslabs/ctxt/internal/mcp"
)

// POST /compose over an instance with no language model says so as 503
// NO_WRITER, plans a dry run without one, and refuses a malformed request
// as 400 INVALID_REQUEST.
func TestCompose_Handler(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	post := func(payload string) (*http.Response, []byte) {
		resp, err := http.Post(ts.URL+"/api/v1/compose", "application/json", strings.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var raw json.RawMessage
		_ = json.NewDecoder(resp.Body).Decode(&raw)
		return resp, raw
	}

	resp, raw := post(`{"query":"anything","dry_run":true,"language":"fr","structure":"timeline"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dry run: status %d %s", resp.StatusCode, raw)
	}
	var plan struct {
		DryRun  bool `json:"dry_run"`
		Refusal string
		Plan    struct {
			Selection struct{ Structure, Basis string }
			Language  string
		} `json:"plan"`
	}
	if err := json.Unmarshal(raw, &plan); err != nil {
		t.Fatal(err)
	}
	if !plan.DryRun || plan.Plan.Selection.Structure != "timeline" || plan.Plan.Selection.Basis != "explicit" || plan.Plan.Language != "fr" {
		t.Errorf("plan = %s", raw)
	}

	for payload, want := range map[string]struct {
		status int
		code   string
	}{
		`{"query":"x"}`:                            {http.StatusServiceUnavailable, "NO_WRITER"},
		`{"query":""}`:                             {http.StatusBadRequest, "INVALID_REQUEST"},
		`{"query":"x","structure":"essay"}`:        {http.StatusBadRequest, "INVALID_REQUEST"},
		`{"query":"x","language":"xx"}`:            {http.StatusBadRequest, "INVALID_REQUEST"},
		`{"query":"x","budget_usd":-1}`:            {http.StatusBadRequest, "INVALID_REQUEST"},
		`{"query":"x","bogus":true}`:               {http.StatusBadRequest, "INVALID_REQUEST"},
		`{"query":"x","collection":"no-such-col"}`: {http.StatusNotFound, CodeNotFound},
		`{"query":"x","object":"no-such-obj"}`:     {http.StatusNotFound, CodeNotFound},
	} {
		resp, raw := post(payload)
		var env ErrorEnvelope
		_ = json.Unmarshal(raw, &env)
		if resp.StatusCode != want.status || env.Error.Code != want.code {
			t.Errorf("%s: status %d code %s, want %d %s (%s)", payload, resp.StatusCode, env.Error.Code, want.status, want.code, raw)
		}
	}
}

// The MCP tool's structure list and the compose package's name the same
// structures.
func TestMCPComposeStructuresMatchTheComposePackage(t *testing.T) {
	if !slices.Equal(mcp.ComposeStructures, compose.Structures) {
		t.Fatalf("mcp %v != compose %v", mcp.ComposeStructures, compose.Structures)
	}
}
