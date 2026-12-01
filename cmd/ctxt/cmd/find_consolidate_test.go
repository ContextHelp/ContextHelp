package cmd

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

const consolidateFixtureText = "The Zorblax Station was commissioned in 2031 by the orbital council."

func setupConsolidateAPI(t *testing.T) *testDB {
	t.Helper()
	db := setupTestDB(t)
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

// find --consolidate prints the knowledge set: text with the verbatim
// quote and its object, or the set itself as JSON.
func TestFindConsolidate_TextAndJSON(t *testing.T) {
	db := setupConsolidateAPI(t)

	stdout, stderr, err := execFind(t, db, "find", "When was the Zorblax Station commissioned?", "--consolidate", "--language", "fr")
	if err != nil {
		t.Fatalf("find --consolidate: %v\n%s", err, stderr)
	}
	for _, want := range []string{"When was the Zorblax", consolidateFixtureText, "[ref:note-z]", "objects_only"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("text output lacks %q:\n%s", want, stdout)
		}
	}

	stdout, stderr, err = execFind(t, db, "find", "Zorblax Station commissioned", "--consolidate", "--format", "json")
	if err != nil {
		t.Fatalf("find --consolidate --format json: %v\n%s", err, stderr)
	}
	var set struct {
		Language   string `json:"language"`
		Statements []struct {
			Evidence []struct {
				Quote string `json:"quote"`
			} `json:"evidence"`
		} `json:"statements"`
		Coverage struct {
			LinkCoverage string `json:"link_coverage"`
		} `json:"coverage"`
	}
	if err := json.Unmarshal([]byte(stdout), &set); err != nil {
		t.Fatalf("json: %v\n%s", err, stdout)
	}
	if set.Language != "en" || len(set.Statements) != 1 || set.Statements[0].Evidence[0].Quote != consolidateFixtureText || set.Coverage.LinkCoverage != "none" {
		t.Errorf("set = %+v", set)
	}

	_, stderr, err = execFind(t, db, "find", "Zorblax", "--consolidate", "--translate")
	if err != nil || !strings.Contains(stderr, "not translated") {
		t.Errorf("translate: err %v, stderr %q: a skipped translation must be said", err, stderr)
	}
}

func TestFindConsolidate_UsageErrors(t *testing.T) {
	db := setupConsolidateAPI(t)
	for _, args := range [][]string{
		{"--language", "fr"},
		{"--cursor", "p1"},
		{"--consolidate", "--explain"},
		{"--consolidate", "--fts"},
		{"--consolidate", "--language", "xx"},
	} {
		_, _, err := execFind(t, db, append([]string{"find", "Zorblax"}, args...)...)
		if err == nil {
			t.Errorf("%v: want a usage error", args)
		}
	}
}
