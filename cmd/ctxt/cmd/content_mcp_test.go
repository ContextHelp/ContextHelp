package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
)

func mcpCall(t *testing.T, db *testDB, role, body string) map[string]any {
	t.Helper()
	resp := db.Server.Request(t, http.MethodPost, "/api/v1/mcp", role, strings.NewReader(body))
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("mcp %s: status %d body %s", role, resp.StatusCode, raw)
	}
	return out
}

// The MCP content tool generates through the same engine and never
// stores; a key without content:generate cannot use it even though it
// reads the MCP mount.
func TestContentMCPTool(t *testing.T) {
	m := &cliModel{}
	db := contentDB(t, m, false)
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"content","arguments":{"instruction":"summarise","tagged":"design"}}}`

	out := mcpCall(t, db, dpkmstest.RoleAdmin, call)
	if out["error"] != nil {
		t.Fatalf("admin: %v", out["error"])
	}
	text := out["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var res struct {
		Body    string `json:"body"`
		Sources []struct {
			ID    string `json:"id"`
			Cited bool   `json:"cited"`
		} `json:"sources"`
	}
	if err := json.Unmarshal([]byte(text), &res); err != nil || !strings.Contains(res.Body, "[ref:r-idea]") || len(res.Sources) != 1 || !res.Sources[0].Cited {
		t.Errorf("result = %s (%v)", text, err)
	}
	if got, _, _ := db.Driver.Objects().List(t.Context(), storageGenerated()); len(got) != 0 {
		t.Errorf("the MCP tool stored %d objects", len(got))
	}

	m.prompts = nil
	for _, role := range []string{dpkmstest.RoleReader, dpkmstest.RoleWriter} {
		out := mcpCall(t, db, role, call)
		if out["error"] == nil {
			t.Errorf("%s: a key without content:generate generated: %v", role, out)
		}
	}
	if len(m.prompts) != 0 {
		t.Error("a key without content:generate reached the model")
	}

	save := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"content","arguments":{"instruction":"x","tagged":"design","save":true}}}`
	if out := mcpCall(t, db, dpkmstest.RoleAdmin, save); out["error"] == nil {
		t.Error("the tool accepted save")
	}
}
