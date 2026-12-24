package redact

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	kitredact "hop.top/kit/go/core/redact"
)

// The browser extension's Strict redaction preset adds personal-data rules
// taken from the redaction library's Presidio pack. This fixture is shared:
// the extension's tests run the same cases through its own port.
var piiFixture = filepath.Join("..", "..", "..", "extensions", "packages", "redact", "src", "testdata", "pii.json")

type piiFile struct {
	Rules []struct {
		ID          string `json:"id"`
		Pattern     string `json:"pattern"`
		Replacement string `json:"replacement"`
	} `json:"rules"`
	Cases []parityCase `json:"cases"`
}

func loadPII(t *testing.T) piiFile {
	t.Helper()
	raw, err := os.ReadFile(piiFixture)
	if err != nil {
		t.Fatalf("read shared fixture: %v", err)
	}
	var f piiFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("parse shared fixture: %v", err)
	}
	return f
}

// Each rule the extension ports is the library's rule, pattern and label.
func TestPIIFixtureRulesAreTheLibrarys(t *testing.T) {
	t.Parallel()
	p, err := kitredact.EmbeddedPolicy()
	if err != nil {
		t.Fatalf("embedded policy: %v", err)
	}
	byID := map[string]kitredact.RuleSpec{}
	for _, r := range p.Rules {
		byID[r.ID] = r
	}
	for _, r := range loadPII(t).Rules {
		lib, ok := byID[r.ID]
		if !ok {
			t.Errorf("%s: not a rule of the library", r.ID)
			continue
		}
		if lib.Regex != r.Pattern || lib.Replacement != r.Replacement {
			t.Errorf("%s: fixture %q %q, library %q %q", r.ID, r.Pattern, r.Replacement, lib.Regex, lib.Replacement)
		}
	}
}

// The library, given only the fixture's rules, finds the fixture's spans.
func TestPIIFixtureCasesMatchTheLibrary(t *testing.T) {
	t.Parallel()
	f := loadPII(t)
	seen := map[string]bool{}
	for _, c := range f.Cases {
		for _, s := range c.Spans {
			seen[s.Rule] = true
		}
	}
	for _, r := range f.Rules {
		if !seen[r.ID] {
			t.Errorf("no fixture case fires %s", r.ID)
		}
	}
	for _, c := range f.Cases {
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			r := kitredact.New()
			if _, err := r.SetReplacement(kitredact.Tag); err != nil {
				t.Fatalf("replacement: %v", err)
			}
			for _, rule := range f.Rules {
				if _, err := r.AddRule(rule.ID, rule.Pattern, rule.Replacement); err != nil {
					t.Fatalf("add %s: %v", rule.ID, err)
				}
			}
			got := []paritySpan{}
			for _, s := range r.Spans(c.Input) {
				got = append(got, paritySpan{Rule: s.RuleID, Text: c.Input[s.Start:s.End]})
			}
			want := c.Spans
			if want == nil {
				want = []paritySpan{}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("spans\n got %q\nwant %q", got, want)
			}
			if out := r.Apply(c.Input); out != c.Output {
				t.Errorf("output\n got %q\nwant %q", out, c.Output)
			}
		})
	}
}
