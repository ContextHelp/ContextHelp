// Package content is the generation engine behind `ctxt content`
// (ADR-090): the request and result shapes shared by the CLI, the HTTP
// endpoint and the MCP tool, the scope model, the egress rule, context
// packing, prompts, format handling and citation checking. It holds no
// storage or transport: the service resolves a scope to objects and hands
// them to Engine with a model.
package content

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/citation"
)

// Modes: what the generator is asked to do. They differ only in the
// instruction; scope, citations, output and storage are shared.
const (
	// ModeType is a named type: brief, plan, summary or draft.
	ModeType = "type"
	// ModePrompt is a free instruction.
	ModePrompt = "prompt"
	// ModeTemplate fills the slots of a template from the scope.
	ModeTemplate = "template"
)

// Types are the named content types.
var Types = []string{"brief", "plan", "summary", "draft"}

// IsType reports whether s is one of the four type words.
func IsType(s string) bool { return slices.Contains(Types, s) }

// Output formats.
const (
	FormatMarkdown = "markdown"
	FormatSlides   = "slides"
	FormatEmail    = "email"
	FormatJSON     = "json"
)

// Formats are the values of --format.
var Formats = []string{FormatMarkdown, FormatSlides, FormatEmail, FormatJSON}

// Scope selects the knowledge a generation reads. The CLI flags, the API
// body and the MCP arguments carry this one object. Fields AND together.
type Scope struct {
	// Tagged is a tag selection in the internal/tagfilter grammar.
	Tagged string `json:"tagged,omitempty"`
	// Mention is one mention (@ns.slug or a ctxt:// URI).
	Mention string `json:"mention,omitempty"`
	// Since and Until bound created_at, half-open: an RFC 3339 timestamp
	// or YYYY-MM-DD (a date Until is the start of the next day).
	Since string `json:"since,omitempty"`
	Until string `json:"until,omitempty"`
	// Collection is reserved for ADR-088 collections.
	Collection string `json:"collection,omitempty"`
	// Source is a watched-folder path prefix, an adapter name or a
	// source-key prefix.
	Source string `json:"source,omitempty"`
	// Session is one ADR-067 session.
	Session string `json:"session,omitempty"`
	// IDs are explicit objects, for callers that already chose their input.
	IDs []string `json:"ids,omitempty"`
	// Query narrows the other fields to full-text hits.
	Query string `json:"query,omitempty"`
}

// IsEmpty reports whether the scope selects nothing in particular. An
// empty scope is refused: there is no silent "everything".
func (s Scope) IsEmpty() bool {
	return s.Tagged == "" && s.Mention == "" && s.Since == "" && s.Until == "" &&
		s.Collection == "" && s.Source == "" && s.Session == "" && len(s.IDs) == 0 && s.Query == ""
}

// Options are the per-call switches.
type Options struct {
	// Format is the output format; "" infers it (see InferFormat).
	Format string `json:"format,omitempty"`
	// Titled asks the generator for a title and at most two topics.
	// Format json implies it.
	Titled bool `json:"titled,omitempty"`
	// NoLLM keeps the deterministic listing for a named type.
	NoLLM bool `json:"no_llm,omitempty"`
	// NoCitations leaves the [ref:ID] markers and the reference table out
	// of the printed body; the citations are still checked and listed.
	NoCitations bool `json:"no_citations,omitempty"`
	// IncludeGenerated lets objects the command itself saved back in.
	IncludeGenerated bool `json:"include_generated,omitempty"`
	// Save stores the result as a private generated object.
	Save bool `json:"save,omitempty"`
	// New forces a new object on save where an identical earlier run exists.
	New bool `json:"new,omitempty"`
	// Tags are added to a saved object, as the caller gave them.
	Tags []string `json:"tags,omitempty"`
	// Strict fails a template run that leaves a required slot unfilled.
	Strict bool `json:"strict,omitempty"`
}

// Request is the body of POST /api/v1/content.
type Request struct {
	Mode string `json:"mode"`
	// Type is the type word of ModeType.
	Type string `json:"type,omitempty"`
	// Instruction is the free instruction of ModePrompt.
	Instruction string `json:"instruction,omitempty"`
	// Template is the text of ModeTemplate: slots {{name}}, {{name?}},
	// {{name: hint}}, {{?name}}.
	Template string  `json:"template,omitempty"`
	Scope    Scope   `json:"scope"`
	Options  Options `json:"options,omitzero"`
}

// Topic is one justified topic of a titled result.
type Topic struct {
	Name          string   `json:"name"`
	Justification string   `json:"justification"`
	Refs          []string `json:"refs"`
}

// Slot statuses.
const (
	SlotFilled   = "filled"
	SlotUnfilled = "unfilled"
)

// SlotResult is the provenance of one template slot: what filled it, from
// which object, on the strength of which quote.
type SlotResult struct {
	Slot     string `json:"slot"`
	Value    string `json:"value,omitempty"`
	SourceID string `json:"source_id,omitempty"`
	Quote    string `json:"quote,omitempty"`
	Status   string `json:"status"`
	Required bool   `json:"required"`
}

// Source is an object a generation read.
type Source struct {
	ID    string `json:"id"`
	Cited bool   `json:"cited"`
}

// Result is the answer, and the JSON envelope of --format json.
type Result struct {
	Mode   string  `json:"mode"`
	Type   string  `json:"type,omitempty"`
	Title  string  `json:"title,omitempty"`
	Topics []Topic `json:"topics"`
	Body   string  `json:"body"`
	// Format is the requested format; the body of a json envelope is markdown.
	Format    string              `json:"format"`
	Citations []citation.Citation `json:"citations"`
	Sources   []Source            `json:"sources"`
	// StrippedRefs are ids the model cited that were outside the objects it
	// was given; they are gone from Body.
	StrippedRefs []string `json:"stripped_refs,omitempty"`
	Unfilled     []string `json:"unfilled"`
	// Slots is the provenance of every slot of a template run.
	Slots []SlotResult `json:"slots,omitempty"`
	// Degraded marks a named type answered by the deterministic listing
	// because no model was usable.
	Degraded bool `json:"degraded"`
	// DegradedReason says why: no usable model, or what the call failed with.
	DegradedReason string `json:"degraded_reason,omitempty"`
	// Used and Dropped count the objects packed into the call and the
	// ones left out (over the context budget, or kept from a hosted model).
	Used    int `json:"used"`
	Dropped int `json:"dropped"`
	// Model names the model that wrote the body.
	Model       string    `json:"model,omitempty"`
	GeneratedAt time.Time `json:"generated_at"`
	ObjectID    string    `json:"object_id,omitempty"`
}

// Errors the transports map to statuses.
var (
	// ErrInvalid marks a request refused as malformed.
	ErrInvalid = errors.New("invalid content request")
	// ErrProviderUnavailable means no usable model: prompt and template
	// modes fail rather than emit invented text.
	ErrProviderUnavailable = errors.New("no usable content provider")
	// ErrNoObjects means the scope selected nothing the caller can read.
	ErrNoObjects = errors.New("the scope selected no object")
	// ErrUnfilled means a strict template run left a required slot
	// unfilled; the error is an *UnfilledError naming them.
	ErrUnfilled = errors.New("a required template slot is unfilled")
	// ErrUncited means the model's text cites nothing in scope.
	ErrUncited = errors.New("generated text cites no source in scope")
)

// UnfilledError is the error of a strict template run.
type UnfilledError struct{ Slots []string }

func (e *UnfilledError) Error() string {
	return fmt.Sprintf("%v: %s", ErrUnfilled, strings.Join(e.Slots, ", "))
}

// Is makes errors.Is(err, ErrUnfilled) true.
func (e *UnfilledError) Is(target error) bool { return target == ErrUnfilled }

func invalidf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// Validate checks the request's shape: a mode with its input, a known
// format, and a non-empty scope.
func (r Request) Validate() error {
	if err := r.validateMode(); err != nil {
		return err
	}
	if f := r.Options.Format; f != "" && !slices.Contains(Formats, f) {
		return invalidf("format must be one of %s", strings.Join(Formats, ", "))
	}
	if r.Options.Strict && r.Mode != ModeTemplate {
		return invalidf("strict applies to a template")
	}
	if r.Scope.Collection != "" {
		return invalidf("scope.collection is reserved until collections ship")
	}
	if r.Scope.IsEmpty() {
		return invalidf("an empty scope selects nothing: give tags, a mention, a time range, a source, a session, ids or a query")
	}
	return nil
}

// validateMode checks the input each mode takes, and only that.
func (r Request) validateMode() error {
	switch r.Mode {
	case ModeType:
		if !IsType(r.Type) {
			return invalidf("type must be one of %s", strings.Join(Types, ", "))
		}
	case ModePrompt:
		if strings.TrimSpace(r.Instruction) == "" {
			return invalidf("an instruction is required")
		}
	case ModeTemplate:
		if r.Instruction != "" || r.Type != "" {
			return invalidf("a template run takes a template, not a type or an instruction")
		}
		if r.Options.Titled {
			return invalidf("a template has no title and topics")
		}
		if _, err := ParseTemplate(r.Template); err != nil {
			return err
		}
	default:
		return invalidf("mode must be %q, %q or %q", ModeType, ModePrompt, ModeTemplate)
	}
	return nil
}
