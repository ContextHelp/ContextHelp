package cmd

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func seedExportObject(t *testing.T, db *testDB) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	obj := &storage.KnowledgeObject{
		ID:        "obj_exp001",
		Type:      "url",
		Source:    "https://example.com/post",
		Summaries: []string{"An exportable knowledge object."},
		Tags:      []storage.Tag{{Label: "export"}, {Label: "test"}},
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := db.Driver.Objects().Create(ctx, obj); err != nil {
		t.Fatalf("seed export object: %v", err)
	}
}

// TestExport_JSONFallback verifies ctxt export with no --format returns JSON.
func TestExport_JSONFallback(t *testing.T) {
	db := setupTestDB(t)
	seedExportObject(t, db)

	// No --format requested: kit v0.5 defaults --format to "table", and
	// export prints JSON for every format but yaml.
	out, err := db.exec("export", "obj_exp001")
	if err != nil {
		t.Fatalf("export JSON should succeed: %v", err)
	}
	if !strings.Contains(out, `"id"`) {
		t.Error("JSON output should contain id field")
	}
}

// TestExport_UnknownFormat verifies ctxt export --format <unknown> returns an error.
func TestExport_UnknownFormat(t *testing.T) {
	db := setupTestDB(t)
	seedExportObject(t, db)

	_, err := db.exec("export", "obj_exp001", "--format", "no-such-format")
	if err == nil {
		t.Error("unknown format should produce an error")
	}
}

// TestExport_Help verifies the export command lists --format and no
// longer offers --dest.
func TestExport_Help(t *testing.T) {
	out, err := executeCommand("export", "--help")
	if err != nil {
		t.Fatalf("export --help should succeed: %v", err)
	}
	if !strings.Contains(out, "--format") {
		t.Error("export help should list --format flag")
	}
	if strings.Contains(out, "--dest") {
		t.Error("export help lists --dest; the flag is removed")
	}
}

// An element capture's parts are object metadata and go where metadata
// goes: ctxt export carries them, in order.
func TestExport_ElementCaptureCarriesElements(t *testing.T) {
	db := setupTestDB(t)
	now := time.Now().Truncate(time.Second)
	meta := map[string]any{"title": "Report"}
	storage.ElementRefs{{Selector: "#summary", Heading: "Q3"}, {Selector: "table.results"}}.SetOn(&meta)
	if err := db.Driver.Objects().Create(context.Background(), &storage.KnowledgeObject{
		ID: "obj_exp_el", Type: "text", RawContent: "Revenue up.\n\n| a |", Source: "https://example.com/report",
		Metadata: meta, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	out, err := db.exec("export", "obj_exp_el", "--format", "json")
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	compact := strings.Join(strings.Fields(out), "")
	if !strings.Contains(compact, `"elements":[{"heading":"Q3","selector":"#summary"},{"selector":"table.results"}]`) {
		t.Errorf("export lacks the element parts in order: %s", out)
	}
}
