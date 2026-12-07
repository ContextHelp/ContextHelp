package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// composeWriter is a language model that cites the first numbered
// statement it is given, and counts its calls.
type composeWriter struct {
	mu    sync.Mutex
	calls int
}

func (w *composeWriter) Generate(context.Context, string) (string, error) {
	w.mu.Lock()
	w.calls++
	w.mu.Unlock()
	return `[{"section":"answer","statement":"The station was commissioned in 2031.","ids":[1]}]`, nil
}

type composeModels struct{ w *composeWriter }

func (m composeModels) ComposeModel(context.Context) service.ComposeModel {
	if m.w == nil {
		return service.ComposeModel{Why: "no language model is configured"}
	}
	return service.ComposeModel{LLM: m.w, Name: "ollama/test", Local: true, Scheme: "ollama", Model: "test"}
}

func setupComposeAPI(t *testing.T, w *composeWriter) *testDB {
	t.Helper()
	db := setupTestDB(t, dpkmstest.WithServiceOptions(service.WithComposeModels(composeModels{w})))
	at := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	if err := db.Driver.Objects().Create(context.Background(), &storage.KnowledgeObject{
		ID: "note-z", Type: "note", RawContent: consolidateFixtureText, TextContent: consolidateFixtureText,
		CreatedAt: at, UpdatedAt: at,
	}); err != nil {
		t.Fatal(err)
	}
	rebuildFTSForTest(t, db)
	return db
}

func TestComposeAbout_TextHasTheWritersStatementAndTheStoredQuote(t *testing.T) {
	w := &composeWriter{}
	db := setupComposeAPI(t, w)
	stdout, stderr, err := execFind(t, db, "compose", "--about", "When was the Zorblax Station commissioned?")
	if err != nil {
		t.Fatalf("compose --about: %v\n%s", err, stderr)
	}
	for _, want := range []string{"## Answer", "The station was commissioned in 2031.", "> " + consolidateFixtureText, "[ref:note-z]", "## Sources"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, stdout)
		}
	}
	if w.calls != 1 {
		t.Errorf("%d model calls, want 1", w.calls)
	}
}

func TestComposeAbout_JSONCarriesTheEvidence(t *testing.T) {
	db := setupComposeAPI(t, &composeWriter{})
	stdout, stderr, err := execFind(t, db, "compose", "answer", "--about", "Zorblax Station commissioned", "--format", "json", "--language", "fr")
	if err != nil {
		t.Fatalf("compose --about --format json: %v\n%s", err, stderr)
	}
	var res struct {
		Language   string `json:"language"`
		Selection  struct{ Structure, Basis string }
		Statements []struct {
			Evidence []struct {
				Quote      string `json:"quote"`
				QuoteStart int    `json:"quote_start"`
				QuoteEnd   int    `json:"quote_end"`
			} `json:"evidence"`
		} `json:"statements"`
		Model struct {
			Local bool `json:"local"`
		} `json:"model"`
	}
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatalf("json: %v\n%s", err, stdout)
	}
	if res.Language != "fr" || res.Selection.Structure != "answer" || res.Selection.Basis != "explicit" || !res.Model.Local {
		t.Errorf("result = %+v", res)
	}
	if len(res.Statements) != 1 || len(res.Statements[0].Evidence) != 1 || res.Statements[0].Evidence[0].Quote != consolidateFixtureText {
		t.Errorf("statements = %+v", res.Statements)
	}
	if e := res.Statements[0].Evidence[0]; e.QuoteEnd-e.QuoteStart != len([]rune(consolidateFixtureText)) {
		t.Errorf("offsets %d..%d do not span the quote", e.QuoteStart, e.QuoteEnd)
	}
}

func TestComposeAbout_DryRunPrintsThePlanWithoutACall(t *testing.T) {
	w := &composeWriter{}
	db := setupComposeAPI(t, w)
	stdout, stderr, err := execFind(t, db, "compose", "timeline", "--about", "Zorblax Station", "--dry-run")
	if err != nil {
		t.Fatalf("compose --dry-run: %v\n%s", err, stderr)
	}
	for _, want := range []string{"Dry run: no model was called.", "Structure:   timeline (explicit)", "Statements:", "Calls:       1", "Model:       ollama/test (local)", "Cost:        $0.0000 estimated"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("plan lacks %q:\n%s", want, stdout)
		}
	}
	if w.calls != 0 {
		t.Errorf("a dry run called the model %d times", w.calls)
	}
}

// With no language model the command exits 70 (PREREQUISITE) and says how
// to fix it; the dry run still plans and says why a real run is refused.
func TestComposeAbout_NoWriterExitsPrerequisite(t *testing.T) {
	db := setupComposeAPI(t, nil)
	_, _, err := execFind(t, db, "compose", "--about", "Zorblax Station")
	var oe *output.Error
	if !errors.As(err, &oe) || oe.ExitCode != 70 {
		t.Fatalf("err = %v, want exit 70", err)
	}
	stdout, _, err := execFind(t, db, "compose", "--about", "Zorblax Station", "--dry-run")
	if err != nil || !strings.Contains(stdout, "Refused:") || !strings.Contains(stdout, "Model:       none") {
		t.Errorf("dry run: err %v\n%s", err, stdout)
	}
}

func TestComposeAbout_UsageErrors(t *testing.T) {
	db := setupComposeAPI(t, &composeWriter{})
	for _, args := range [][]string{
		{"compose", "answer"},                                  // a structure needs --about
		{"compose"},                                            // nothing to do
		{"compose", "essay", "--about", "x"},                   // unknown structure
		{"compose", "--about", "x", "--language", "xx"},        // unsupported language
		{"compose", "--about", "x", "--budget", "-1"},          // negative budget
		{"compose", "brief", "--language", "fr"},               // --language needs --about
		{"compose", "brief", "--collection", "show-a"},         // --collection needs --about
		{"compose", "brief", "--object", "note-z"},             // --object needs --about
		{"compose", "brief", "--about", "x", "--mention", "y"}, // legacy-only flag
	} {
		_, _, err := execFind(t, db, args...)
		var oe *output.Error
		if !errors.As(err, &oe) || oe.ExitCode != 2 {
			t.Errorf("%v: err = %v, want a usage error (exit 2)", args, err)
		}
	}
}

func TestComposeAbout_CollectionScopeAndExportJSONTimestamps(t *testing.T) {
	db := setupComposeAPI(t, &composeWriter{})
	ctx := context.Background()
	at := time.Date(2026, 3, 4, 5, 6, 9, 0, time.UTC)
	timed := &storage.KnowledgeObject{
		ID: "ep-timed", Type: "url", RawContent: consolidateFixtureText, TextContent: consolidateFixtureText,
		Metadata: map[string]any{
			"title": "Orbital Episode 1",
			"transcript_segments": []map[string]any{
				{
					"start_rune": 0,
					"end_rune":   len([]rune(consolidateFixtureText)),
					"start_ms":   int64(252_000),
					"end_ms":     int64(268_000),
				},
			},
		},
		CreatedAt: at, UpdatedAt: at,
	}
	if err := db.Driver.Objects().Create(ctx, timed); err != nil {
		t.Fatal(err)
	}
	col := &storage.Collection{ID: "col_ep", Kind: storage.CollectionKindSelection, Name: "Orbital Podcast", Medium: storage.MediumPodcast}
	if err := db.Driver.Collections().Create(ctx, col); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Driver.Collections().AddItem(ctx, &storage.CollectionItem{
		CollectionID: col.ID, ObjectID: timed.ID, ItemKey: timed.ID, Home: true,
	}); err != nil {
		t.Fatal(err)
	}
	rebuildFTSForTest(t, db)

	stdout, stderr, err := execFind(t, db, "compose", "answer", "--about", "When was the Zorblax Station commissioned?",
		"--collection", "orbital-podcast", "--export", "json")
	if err != nil {
		t.Fatalf("compose --collection --export json: %v\n%s", err, stderr)
	}
	var res struct {
		Text       string `json:"text"`
		Statements []struct {
			Evidence []struct {
				ObjectID   string `json:"object_id"`
				Quote      string `json:"quote"`
				QuoteStart int    `json:"quote_start"`
				QuoteEnd   int    `json:"quote_end"`
				StartMS    *int64 `json:"start_ms"`
				EndMS      *int64 `json:"end_ms"`
				Timestamp  string `json:"timestamp"`
			} `json:"evidence"`
		} `json:"statements"`
	}
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatalf("json: %v\n%s", err, stdout)
	}
	if len(res.Statements) != 1 || len(res.Statements[0].Evidence) != 1 {
		t.Fatalf("statements = %+v", res.Statements)
	}
	ev := res.Statements[0].Evidence[0]
	if ev.ObjectID != "ep-timed" || ev.StartMS == nil || *ev.StartMS != 252_000 || ev.Timestamp != "[04:12]" {
		t.Errorf("evidence = %+v, want ep-timed at 252000ms [04:12]", ev)
	}
	if !strings.Contains(res.Text, "[ref:ep-timed] [04:12]") {
		t.Errorf("rendered text lacks timestamp anchor:\n%s", res.Text)
	}
	if strings.Contains(stdout, "note-z") {
		t.Errorf("out-of-collection object leaked into compose output:\n%s", stdout)
	}
}
