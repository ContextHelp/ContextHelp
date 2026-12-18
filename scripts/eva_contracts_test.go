package scripts

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"gopkg.in/yaml.v3"
)

// Paths of the eva contract tree and its recorded fixtures, relative to
// this package (scripts/).
var (
	evaContractsDir = filepath.Join("..", "contracts")
	evaFixturesDir  = filepath.Join("..", "test", "integration", "testdata", "eva-fixtures")
)

// evaContract is the part of a contracts/<name>.eva.yaml file the
// json_schema_valid evaluator reads.
type evaContract struct {
	Name       string `yaml:"name"`
	Evaluators []struct {
		Name   string `yaml:"name"`
		Schema any    `yaml:"schema"`
	} `yaml:"evaluators"`
}

// loadEvaSchemas compiles the json_schema_valid schema of every
// contracts/*.eva.yaml, keyed by contract basename (sans .eva.yaml).
func loadEvaSchemas(t *testing.T) map[string]*jsonschema.Schema {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(evaContractsDir, "*.eva.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatalf("no contracts under %s", evaContractsDir)
	}
	out := make(map[string]*jsonschema.Schema, len(paths))
	for _, p := range paths {
		base := strings.TrimSuffix(filepath.Base(p), ".eva.yaml")
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		var c evaContract
		if err := yaml.Unmarshal(raw, &c); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		var schema any
		for _, ev := range c.Evaluators {
			if ev.Name == "json_schema_valid" {
				schema = ev.Schema
			}
		}
		if schema == nil {
			t.Fatalf("%s: no json_schema_valid evaluator with a schema", p)
		}
		// Round-trip through JSON so the compiler sees JSON value types
		// (json.Number, map[string]any), not YAML-decoded ints.
		js, err := json.Marshal(schema)
		if err != nil {
			t.Fatalf("%s: schema to JSON: %v", p, err)
		}
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(js))
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		comp := jsonschema.NewCompiler()
		url := base + ".schema.json"
		if err := comp.AddResource(url, doc); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		s, err := comp.Compile(url)
		if err != nil {
			t.Fatalf("%s: compile schema: %v", p, err)
		}
		out[base] = s
	}
	return out
}

// evaContractFor returns the contract a fixture belongs to under the
// scripts/run-eva-contracts.sh rule: the fixture filename starts with
// the contract basename. ok is false unless exactly one contract claims it.
func evaContractFor(fixture string, schemas map[string]*jsonschema.Schema) (string, bool) {
	var hits []string
	for base := range schemas {
		if strings.HasPrefix(fixture, base) {
			hits = append(hits, base)
		}
	}
	if len(hits) != 1 {
		return strings.Join(hits, ","), false
	}
	return hits[0], true
}

func readJSONFile(t *testing.T, path string) any {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	v, err := jsonschema.UnmarshalJSON(f)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return v
}

// TestEvaContractFixtures validates every recorded fixture under
// test/integration/testdata/eva-fixtures against the json_schema_valid
// schema of its contract, the check `make eva` runs through the eva CLI,
// without needing eva installed. Every contract must have a fixture and
// every fixture exactly one contract.
func TestEvaContractFixtures(t *testing.T) {
	schemas := loadEvaSchemas(t)
	fixtures, err := filepath.Glob(filepath.Join(evaFixturesDir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(fixtures) == 0 {
		t.Fatalf("no fixtures under %s", evaFixturesDir)
	}
	covered := map[string]int{}
	for _, path := range fixtures {
		name := filepath.Base(path)
		base, ok := evaContractFor(name, schemas)
		if !ok {
			t.Errorf("%s: want exactly one contract by filename prefix, got %q", name, base)
			continue
		}
		covered[base]++
		t.Run(base+"/"+name, func(t *testing.T) {
			if err := schemas[base].Validate(readJSONFile(t, path)); err != nil {
				t.Errorf("fixture does not satisfy %s.eva.yaml:\n%v", base, err)
			}
		})
	}
	var bare []string
	for base := range schemas {
		if covered[base] == 0 {
			bare = append(bare, base)
		}
	}
	sort.Strings(bare)
	if len(bare) > 0 {
		t.Errorf("contracts with no fixture: %v", bare)
	}
}

// TestEvaContractRejects feeds each capture and profiles contract bodies
// that break its floor, most derived from a recorded fixture, and wants
// every one refused: proof the schemas bite, not just that the fixtures
// pass.
func TestEvaContractRejects(t *testing.T) {
	schemas := loadEvaSchemas(t)
	fixture := func(name string) any {
		return readJSONFile(t, filepath.Join(evaFixturesDir, name))
	}
	// recentWith returns capture-recent.json with mutate applied to its
	// first item.
	recentWith := func(mutate func(item map[string]any)) any {
		doc := fixture("capture-recent.json").(map[string]any)
		mutate(doc["items"].([]any)[0].(map[string]any))
		return doc
	}
	recentEnvelope := func(mutate func(doc map[string]any)) any {
		doc := fixture("capture-recent.json").(map[string]any)
		mutate(doc)
		return doc
	}
	profilesWith := func(mutate func(row map[string]any)) any {
		rows := fixture("profiles-configured.json").([]any)
		mutate(rows[1].(map[string]any))
		return rows
	}

	type reject struct {
		name string
		body any
	}
	jobID := []reject{
		{"missing job_id", map[string]any{}},
		{"empty job_id", map[string]any{"job_id": ""}},
		{"numeric job_id", map[string]any{"job_id": json.Number("42")}},
		{"null job_id", map[string]any{"job_id": nil}},
		{"array body", []any{map[string]any{"job_id": "x"}}},
	}
	// dedupAndResubmit is an answer claiming both the dedup answer and a
	// merge: never served.
	dedupAndResubmit := reject{"deduplicated and resubmit", map[string]any{
		"job_id": "x", "deduplicated": "content", "resubmit": "updated", "updated": []any{"tags"},
	}}
	updatedWith := func(mutate func(doc map[string]any)) any {
		doc := map[string]any{"job_id": "x", "resubmit": "updated", "updated": []any{"inbox_note"}}
		mutate(doc)
		return doc
	}
	resubmitAnswer := []reject{
		dedupAndResubmit,
		{"missing resubmit", updatedWith(func(d map[string]any) { delete(d, "resubmit") })},
		{"missing job_id", updatedWith(func(d map[string]any) { delete(d, "job_id") })},
		{"other resubmit", updatedWith(func(d map[string]any) { d["resubmit"] = "merged" })},
		{"unknown updated field", updatedWith(func(d map[string]any) { d["updated"] = []any{"title"} })},
		{"empty updated", updatedWith(func(d map[string]any) { d["updated"] = []any{} })},
		{"repeated updated field", updatedWith(func(d map[string]any) { d["updated"] = []any{"tags", "tags"} })},
		{"updated string", updatedWith(func(d map[string]any) { d["updated"] = "tags" })},
		{"zero age", updatedWith(func(d map[string]any) { d["duplicate_age_s"] = json.Number("0") })},
	}
	captureResubmit := append(append([]reject{}, resubmitAnswer...),
		reject{"object_id", updatedWith(func(d map[string]any) { d["object_id"] = "o" })})
	withDedup := func(rs []reject) []reject {
		return append(append([]reject{}, rs...), dedupAndResubmit,
			reject{"other deduplicated", map[string]any{"job_id": "x", "deduplicated": "exact"}},
			reject{"unknown updated field", map[string]any{"job_id": "x", "resubmit": "updated", "updated": []any{"title"}}})
	}
	cases := map[string][]reject{
		"capture-page":      withDedup(jobID),
		"capture-selection": withDedup(jobID),
		"capture-element":   withDedup(jobID),
		"capture-item":      withDedup(nil),
		"analyze": {
			dedupAndResubmit,
			{"neither job_id nor object_id", map[string]any{"deduplicated": "content"}},
			{"empty job_id", map[string]any{"job_id": ""}},
			{"other status", map[string]any{"job_id": "x", "status": "pending"}},
			{"array body", []any{map[string]any{"job_id": "x"}}},
		},
		"resubmit-analyze":           resubmitAnswer,
		"resubmit-capture-page":      captureResubmit,
		"resubmit-capture-selection": captureResubmit,
		"resubmit-capture-element":   captureResubmit,
		"resubmit-capture-item":      captureResubmit,
		"capture-recent": {
			{"items null", map[string]any{"items": nil, "total": json.Number("0")}},
			{"missing items", map[string]any{"total": json.Number("0")}},
			{"missing total", recentEnvelope(func(d map[string]any) { delete(d, "total") })},
			{"total string", recentEnvelope(func(d map[string]any) { d["total"] = "6" })},
			{"total over ten", recentEnvelope(func(d map[string]any) { d["total"] = json.Number("11") })},
			{"eleven items", recentEnvelope(func(d map[string]any) {
				items := d["items"].([]any)
				for len(items) < 11 {
					items = append(items, items[0])
				}
				d["items"] = items
			})},
			{"item missing id", recentWith(func(i map[string]any) { delete(i, "id") })},
			{"item missing source", recentWith(func(i map[string]any) { delete(i, "source") })},
			{"item missing updated_at", recentWith(func(i map[string]any) { delete(i, "updated_at") })},
			{"item empty type", recentWith(func(i map[string]any) { i["type"] = "" })},
			{"item unknown status", recentWith(func(i map[string]any) { i["status"] = "done" })},
			{"item non-http source", recentWith(func(i map[string]any) { i["source"] = "file:///tmp/x" })},
			{"item negative retry_count", recentWith(func(i map[string]any) { i["retry_count"] = json.Number("-1") })},
			{"item fractional max_retries", recentWith(func(i map[string]any) { i["max_retries"] = json.Number("1.5") })},
			{"item result_id null", recentWith(func(i map[string]any) { i["result_id"] = nil })},
			{"item payload_encoding hex", recentWith(func(i map[string]any) { i["payload_encoding"] = "hex" })},
			{"item user_hints string", recentWith(func(i map[string]any) { i["user_hints"] = "a,b" })},
			{"item user_encrypt string", recentWith(func(i map[string]any) { i["user_encrypt"] = "yes" })},
			{"item user_data array", recentWith(func(i map[string]any) { i["user_data"] = []any{} })},
			{"item user_part_of number", recentWith(func(i map[string]any) { i["user_part_of"] = json.Number("7") })},
			{"item user_sitting_id null", recentWith(func(i map[string]any) { i["user_sitting_id"] = nil })},
			// items[0] is the element capture: its parts, in order.
			{"item user_elements string", recentWith(func(i map[string]any) { i["user_elements"] = "table.tools" })},
			{"item user_elements empty", recentWith(func(i map[string]any) { i["user_elements"] = []any{} })},
			{"item element without selector", recentWith(func(i map[string]any) {
				delete(i["user_elements"].([]any)[0].(map[string]any), "selector")
			})},
			{"item element empty selector", recentWith(func(i map[string]any) { i["user_elements"].([]any)[1].(map[string]any)["selector"] = "" })},
			{"item element numeric heading", recentWith(func(i map[string]any) {
				i["user_elements"].([]any)[0].(map[string]any)["heading"] = json.Number("1")
			})},
		},
		"profiles": {
			{"object body", map[string]any{"profiles": []any{}}},
			{"null body", nil},
			{"row missing slug", profilesWith(func(r map[string]any) { delete(r, "slug") })},
			{"row missing default", profilesWith(func(r map[string]any) { delete(r, "default") })},
			{"row empty slug", profilesWith(func(r map[string]any) { r["slug"] = "" })},
			{"row null description", profilesWith(func(r map[string]any) { r["description"] = nil })},
			{"row null tags", profilesWith(func(r map[string]any) { r["tags"] = nil })},
			{"row numeric tag", profilesWith(func(r map[string]any) { r["tags"] = []any{json.Number("1")} })},
			{"row string default", profilesWith(func(r map[string]any) { r["default"] = "true" })},
		},
	}
	for base, rejects := range cases {
		s, ok := schemas[base]
		if !ok {
			t.Fatalf("contract %s.eva.yaml not found", base)
		}
		for _, r := range rejects {
			t.Run(base+"/"+r.name, func(t *testing.T) {
				if err := s.Validate(r.body); err == nil {
					t.Errorf("%s.eva.yaml accepted a body it must refuse", base)
				}
			})
		}
	}
}
