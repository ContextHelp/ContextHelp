package redact

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// parityFixture is shared with the browser extension, whose TypeScript
// port of defaultRules must produce the same spans and output. Path is
// relative to the repo root; tests run from this package's directory.
var parityFixture = filepath.Join("..", "..", "..", "extensions", "packages", "redact", "src", "testdata", "parity.json")

type paritySpan struct {
	Rule string `json:"rule"`
	Text string `json:"text"`
}

type parityCase struct {
	Name   string       `json:"name"`
	Input  string       `json:"input"`
	Output string       `json:"output"`
	Spans  []paritySpan `json:"spans"`
}

type parityFile struct {
	Rules []struct {
		ID          string `json:"id"`
		Replacement string `json:"replacement"`
	} `json:"rules"`
	Cases []parityCase `json:"cases"`
}

func loadParity(t *testing.T) parityFile {
	t.Helper()
	raw, err := os.ReadFile(parityFixture)
	if err != nil {
		t.Fatalf("read shared fixture: %v", err)
	}
	var f parityFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("parse shared fixture: %v", err)
	}
	return f
}

func TestParityFixtureListsDefaultRules(t *testing.T) {
	t.Parallel()
	f := loadParity(t)
	if len(f.Rules) != len(defaultRules) {
		t.Fatalf("fixture lists %d rules, defaultRules has %d", len(f.Rules), len(defaultRules))
	}
	for i, r := range defaultRules {
		if f.Rules[i].ID != r.id || f.Rules[i].Replacement != r.replacement {
			t.Errorf("rule %d: fixture %s %q, defaultRules %s %q",
				i, f.Rules[i].ID, f.Rules[i].Replacement, r.id, r.replacement)
		}
	}
}

func TestParityFixtureCoversEveryRule(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, c := range loadParity(t).Cases {
		for _, s := range c.Spans {
			seen[s.Rule] = true
		}
	}
	for _, r := range defaultRules {
		if !seen[r.id] {
			t.Errorf("no fixture case fires %s", r.id)
		}
	}
}

func TestDefaultRulesMatchParityFixture(t *testing.T) {
	t.Parallel()
	for _, c := range loadParity(t).Cases {
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			r := New()
			got := []paritySpan{}
			for _, s := range r.inner.Spans(c.Input) {
				got = append(got, paritySpan{Rule: s.RuleID, Text: c.Input[s.Start:s.End]})
			}
			want := c.Spans
			if want == nil {
				want = []paritySpan{}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("spans\n got %q\nwant %q", got, want)
			}
			if out := r.inner.Apply(c.Input); out != c.Output {
				t.Errorf("output\n got %q\nwant %q", out, c.Output)
			}
			wantHits := map[string]uint64{}
			for _, s := range c.Spans {
				wantHits[s.Rule]++
			}
			if hits := r.Stats().ByRule; !reflect.DeepEqual(hits, wantHits) {
				t.Errorf("hits got %v want %v", hits, wantHits)
			}
		})
	}
}
