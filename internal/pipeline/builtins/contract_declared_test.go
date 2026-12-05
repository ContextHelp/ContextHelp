package builtins

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// contractLLM answers each prompt kind with a reply the step can use.
type contractLLM struct{}

func (contractLLM) Name() string { return "fake" }
func (contractLLM) Generate(_ context.Context, prompt string) (string, error) {
	switch {
	case strings.Contains(prompt, "knowledge extraction assistant"):
		return `{"summary":"S.","topics":["topic"],"decisions":["Use SQLite"],"open_questions":["Why?"],"artifacts":["pkg"]}`, nil
	case strings.Contains(prompt, "Extract the factual claims"):
		return `[{"proposition":"The text mentions storage.","quote":"Some text with a ` + "`code`" + ` mention and more words about storage, storage and tests.","kind":"fact"}]`, nil
	case strings.Contains(prompt, "Identify named entities"):
		return "@person.ada", nil
	case strings.Contains(prompt, "concise tags"):
		return "llmtagone, llmtagtwo", nil
	case strings.Contains(prompt, "one-sentence summary"):
		return "A summary.", nil
	}
	return "{}", nil
}

const contractMarkdown = "# Title\n\nIntro paragraph by @person.bob about the storage layer and its tests, long enough for the tagger.\n\n## Part one\n\nSome text with a `code` mention and more words about storage, storage and tests.\n\n```go\n// comment\nfunc Foo() {}\n```\n\n## Part two\n\nMore text, a decision to use SQLite, and a link https://example.com/x.\n"

func contractDraft() *storage.KnowledgeObject {
	return &storage.KnowledgeObject{
		ID: "obj1", Type: "text", RawContent: contractMarkdown, Source: "note.md",
		ContentType: "text/markdown", Metadata: map[string]any{"k": "v"},
	}
}

func contractStep(t *testing.T, name string) (pipeline.PipelineStep, bool) {
	t.Helper()
	llm := contractLLM{}
	switch name {
	case "tagger":
		return steps.NewTaggerWithLLM(llm), true
	case "sectioner":
		return steps.NewSectionerWithLLM(llm), true
	case "entity_extractor":
		return steps.NewEntityExtractorWithLLM(llm), true
	case "graph_extractor":
		return steps.NewGraphExtractorWithLLM(llm), true
	case "claim_extractor":
		return steps.NewClaimExtractorWithLLM(llm), true
	}
	st, err := resolveStep(name, BuildOpts{})
	return st, err == nil
}

// fieldSnapshot is each exported field of o as JSON, by Go field name.
func fieldSnapshot(o *storage.KnowledgeObject) map[string]string {
	out := map[string]string{}
	v := reflect.ValueOf(o).Elem()
	for i := 0; i < v.NumField(); i++ {
		f := v.Type().Field(i)
		if !f.IsExported() || transientFields[f.Name] {
			continue
		}
		b, err := json.Marshal(v.Field(i).Interface())
		if err != nil {
			b = []byte(fmt.Sprintf("%+v", v.Field(i).Interface()))
		}
		out[f.Name] = string(b)
	}
	return out
}

func declares(produces []string, field string) bool {
	return slices.ContainsFunc(produces, func(p string) bool {
		c := pipeline.Canonicalize(p)
		return c == field || strings.HasPrefix(c, field+".")
	})
}

// builtinStepNames is every built-in step name: the constructor tables and
// the steps the pipeline definitions use.
func builtinStepNames() map[string]bool {
	names := map[string]bool{}
	add := func(ks ...string) {
		for _, k := range ks {
			names[k] = true
		}
	}
	for k := range stepConstructors {
		add(k)
	}
	for k := range fetchStepConstructors {
		add(k)
	}
	for k := range githubStepConstructors {
		add(k)
	}
	for k := range browserStepConstructors {
		add(k)
	}
	for k := range blobStepConstructors {
		add(k)
	}
	for k := range embeddingStepConstructors {
		add(k)
	}
	for k := range providerStepConstructors {
		add(k)
	}
	for _, d := range Defs() {
		add(d.Steps...)
	}
	return names
}

// notExercised names the built-in steps no scenario runs, each with the
// reason. Their Produces are not checked here.
var notExercised = map[string]string{
	"slack_parser":           "parses a Slack export directory; writes only Metadata",
	"discord_parser":         "parses a Discord export file; writes only Metadata",
	"twitter_archive_parser": "parses a Twitter archive; writes only Metadata",
}

// transientFields are draft fields that are write buffers, never stored
// and never cleared by a reanalysis, so no Produces names them.
var transientFields = map[string]bool{"BlobContent": true}

// writesNothingHere names the steps that run here but change no draft
// field on any scenario, each with the reason: a scenario that writes
// nothing compares nothing. A step that starts writing, or one that is
// not a step, fails as a stale entry.
var writesNothingHere = map[string]string{
	"noop": "changes nothing by design",
}

// Every built-in step declares in Produces each draft field it changes,
// graph nodes and edges included ("Graph"): a reanalysis clears what a
// step produces, keyed on its declaration. A step is either exercised
// (it runs without panic, changes at least one field, and its writes are
// compared) or named in notExercised or writesNothingHere with the
// reason; a step in none fails. A step with scenarios runs each one and
// fails when one does not run.
func TestBuiltinStepsDeclareWhatTheyWrite(t *testing.T) {
	names := builtinStepNames()
	for name := range names {
		if reason, skip := notExercised[name]; skip {
			if reason == "" {
				t.Errorf("step %s is in notExercised without a reason", name)
			}
			continue
		}
		ran, wrote := exerciseStep(t, name)
		if !ran {
			continue
		}
		reason, quiet := writesNothingHere[name]
		switch {
		case quiet && reason == "":
			t.Errorf("step %s is in writesNothingHere without a reason", name)
		case quiet && wrote:
			t.Errorf("step %s is in writesNothingHere but changes a field: remove the entry", name)
		case !quiet && !wrote:
			t.Errorf("step %s changed no field on any scenario: give it one that writes or add it to writesNothingHere with the reason", name)
		}
	}
	for _, list := range []map[string]string{notExercised, writesNothingHere} {
		for name := range list {
			if !names[name] {
				t.Errorf("%s is listed as a skipped step but is no built-in step", name)
			}
		}
	}
}

// exerciseStep runs name on its scenarios, or on the generic fixtures,
// and reports whether it ran and whether any run changed a field.
func exerciseStep(t *testing.T, name string) (ran, wrote bool) {
	t.Helper()
	if scs := contractScenarios(t, name); scs != nil {
		ran = true
		for i, sc := range scs {
			r, w := runAndCompare(t, name, sc.step, sc.draft, sc.store)
			if !r {
				t.Errorf("step %s scenario %d did not run", name, i)
			}
			wrote = wrote || w
		}
		return ran, wrote
	}
	st, ok := contractStep(t, name)
	if !ok {
		t.Errorf("step %s cannot be built here: exercise it or add it to notExercised with the reason", name)
		return false, false
	}
	for _, draft := range []*storage.KnowledgeObject{contractDraft(), contractCodeDraft()} {
		r, w := runAndCompare(t, name, st, draft, nil)
		ran = ran || r
		wrote = wrote || w
	}
	if !ran {
		t.Errorf("step %s did not run on any fixture: exercise it or add it to notExercised with the reason", name)
	}
	return ran, wrote
}

// runAndCompare runs st on draft and reports whether it ran (no error, no
// panic) and whether it changed a field, failing the test on a panic or
// an undeclared write.
func runAndCompare(t *testing.T, name string, st pipeline.PipelineStep, draft *storage.KnowledgeObject, blobs storage.BlobStore) (ran, wrote bool) {
	t.Helper()
	ctx, scratch := pipeline.WithScratch(pipeline.WithBlobs(context.Background(), blobs))
	before := fieldSnapshot(draft)
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("step %s panicked: %v", name, r)
			ran, wrote = false, false
		}
	}()
	out, err := st.Run(ctx, draft)
	scratch.Cleanup(out)
	if err != nil || out == nil {
		return false, false
	}
	after := fieldSnapshot(out)
	for field, b := range before {
		if after[field] == b {
			continue
		}
		wrote = true
		if !declares(st.Contract().Produces, field) {
			t.Errorf("step %s changes %s but its Produces %v does not declare it", name, field, st.Contract().Produces)
		}
	}
	return true, wrote
}

func contractCodeDraft() *storage.KnowledgeObject {
	d := contractDraft()
	d.Source, d.RawContent, d.ContentType = "main.go", "package main\n\n// Foo does a thing.\nfunc Foo() {}\n", "text/x-go"
	return d
}
