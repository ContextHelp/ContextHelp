package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/content"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

const researchText = "Jane Doe is the CTO of Acme Corp.\nAcme raised a Series B in March."

func templateDB(t *testing.T, m *cliModel) *testDB {
	t.Helper()
	db := setupTestDB(t, dpkmstest.WithKeys(), dpkmstest.WithContentProvider(providers.ContentProvider{LLM: m, ContextChars: 20000}))
	seedObj(t, db, &storage.KnowledgeObject{ID: "res-1", Type: "note", Status: "active", RawContent: researchText, TextContent: researchText, Tags: []storage.Tag{{Label: "research"}}})
	seedObj(t, db, &storage.KnowledgeObject{ID: "res-2", Type: "note", Status: "active", RawContent: "Unrelated note about lunch.", TextContent: "Unrelated note about lunch.", Tags: []storage.Tag{{Label: "research"}}})
	return db
}

func writeTemplate(t *testing.T, text string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "cold.md")
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func slotReply(body string) func(string) string {
	return func(string) string { return `{"slots":[` + body + `]}` }
}

// A template is filled from the scope; what no quote supports stays
// marked, and the command still succeeds.
func TestContentTemplateOverAPI(t *testing.T) {
	m := &cliModel{reply: slotReply(`
		{"name":"first_name","value":"Jane","source_id":"res-1","quote":"jane doe is the cto"},
		{"name":"company","value":"Acme Corp","source_id":"res-1","quote":"CTO of Acme Corp"},
		{"name":"hook","value":"a Series C","source_id":"res-1","quote":"Acme raised a Series C"}`)}
	db := templateDB(t, m)
	tpl := writeTemplate(t, "Hi {{first_name}} at {{company}},\nSaw {{hook: their funding}}.\n{{?mutual}}\nBye\n")

	out, err := db.exec("content", "--template", tpl, "--tagged", "research")
	if err != nil {
		t.Fatalf("template: %v\n%s", err, out)
	}
	want := "Hi Jane at Acme Corp,\nSaw [[UNFILLED: hook]].\nBye\n"
	if !strings.Contains(out, want) {
		t.Errorf("output lacks %q:\n%s", want, out)
	}
	if !strings.Contains(out, "2 slots unfilled: hook, mutual") {
		t.Errorf("the unfilled count is not reported:\n%s", out)
	}
	if !m.seen("their funding") || !m.seen("Unrelated note about lunch") {
		t.Errorf("the model was not given the hint and the scope")
	}

	out, err = db.exec("content", "--template", tpl, "--tagged", "research", "--format", "json")
	if err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	var res content.Result
	decodeFirstJSON(t, out, &res)
	if res.Mode != "template" || len(res.Slots) != 4 || res.Slots[0].Slot != "first_name" ||
		res.Slots[0].SourceID != "res-1" || res.Slots[0].Quote != "jane doe is the cto" || res.Slots[0].Status != "filled" {
		t.Errorf("provenance = %+v", res.Slots)
	}
	if res.Slots[2].Status != "unfilled" || res.Slots[2].Value != "" {
		t.Errorf("unfilled slot = %+v", res.Slots[2])
	}
}

func TestContentTemplateStrict(t *testing.T) {
	m := &cliModel{reply: slotReply(`{"name":"a","value":"Jane","source_id":"res-1","quote":"Jane Doe"}`)}
	db := templateDB(t, m)
	tpl := writeTemplate(t, "{{a}} {{b}} {{c?}}")

	out, err := db.exec("content", "--template", tpl, "--tagged", "research", "--strict", "--save")
	if exitOf(err) != output.ExitUsage {
		t.Errorf("strict with a required slot unfilled: exit %d (%v), want 2\n%s", exitOf(err), err, out)
	}
	if strings.Contains(out, "[[UNFILLED") {
		t.Errorf("a failed strict run printed a draft:\n%s", out)
	}
	if got, _, _ := db.Driver.Objects().List(context.Background(), storageGenerated()); len(got) != 0 {
		t.Errorf("a failed strict run saved %d objects", len(got))
	}
	// Only the optional slot unfilled: strict passes.
	ok := writeTemplate(t, "{{a}} {{c?}}")
	if out, err := db.exec("content", "--template", ok, "--tagged", "research", "--strict"); err != nil {
		t.Errorf("strict with only an optional slot unfilled: %v\n%s", err, out)
	}
	// --strict is for templates.
	if _, err := db.exec("content", "brief", "--tagged", "research", "--strict"); exitOf(err) != output.ExitUsage {
		t.Errorf("--strict on a type: exit %d, want 2", exitOf(err))
	}
}

func TestContentTemplateWithoutProviderExits70(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedReadCorpus(t, db)
	tpl := writeTemplate(t, "{{a}}")
	out, err := db.exec("content", "--template", tpl, "--tagged", "ux")
	if exitOf(err) != output.ExitPrerequisite {
		t.Errorf("exit %d (%v), want 70\n%s", exitOf(err), err, out)
	}
}

func TestContentTemplateArgumentErrors(t *testing.T) {
	m := &cliModel{reply: slotReply(``)}
	db := templateDB(t, m)
	good := writeTemplate(t, "{{a}}")
	for name, args := range map[string][]string{
		"template and type":    {"content", "brief", "--template", good, "--tagged", "research"},
		"no template, no type": {"content", "--tagged", "research"},
		"missing file":         {"content", "--template", filepath.Join(t.TempDir(), "nope.md"), "--tagged", "research"},
		"no slots":             {"content", "--template", writeTemplate(t, "just text"), "--tagged", "research"},
		"bad slot":             {"content", "--template", writeTemplate(t, "{{Bad Name}}"), "--tagged", "research"},
		"no scope":             {"content", "--template", good},
	} {
		t.Run(name, func(t *testing.T) {
			if out, err := db.exec(args...); exitOf(err) != output.ExitUsage {
				t.Errorf("exit %d (%v), want 2\n%s", exitOf(err), err, out)
			}
		})
	}
	if len(m.prompts) != 0 {
		t.Error("a refused request reached the model")
	}
}

// A saved template run links only the sources that filled a slot.
func TestContentTemplateSave(t *testing.T) {
	m := &cliModel{reply: slotReply(`{"name":"a","value":"Jane","source_id":"res-1","quote":"Jane Doe"}`)}
	db := templateDB(t, m)
	tpl := writeTemplate(t, "Hello {{a}}")
	if out, err := db.exec("content", "--template", tpl, "--tagged", "research", "--save"); err != nil {
		t.Fatalf("save: %v\n%s", err, out)
	}
	gen, _, err := db.Driver.Objects().List(context.Background(), storageGenerated())
	if err != nil || len(gen) != 1 || gen[0].Subtype != "template" || gen[0].TextContent != "Hello Jane" || len(gen[0].Tags) != 0 {
		t.Fatalf("saved = %+v, %v", gen, err)
	}
	edges, err := db.Driver.Edges().ListFrom(context.Background(), "object", gen[0].ID)
	if err != nil || len(edges) != 1 || edges[0].ToID != "res-1" {
		t.Errorf("edges = %+v, %v", edges, err)
	}
}
