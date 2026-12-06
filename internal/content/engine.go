package content

import (
	"context"
	"errors"
	"fmt"
	"net"
	"syscall"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/citation"
	"github.com/ideacrafterslabs/ctxt/internal/composition"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Generator is the model: a prompt in, text out. providers.LLMProvider is
// one.
type Generator interface {
	Generate(ctx context.Context, prompt string) (string, error)
	Name() string
}

// DeterministicCap is how many objects the deterministic listing
// renders, as the renderer it keeps always did.
const DeterministicCap = 100

// Engine runs one generation over objects the caller already selected.
type Engine struct {
	// Gen is the model. Unused when Usable is false.
	Gen Generator
	// Usable reports a model that can answer: not the stub, not a backend
	// that cannot run.
	Usable bool
	// Budget is the source text one call packs, in characters.
	Budget int
}

// Input is what one run reads.
type Input struct {
	Request Request
	// Candidates are the objects the scope selected, in rank order, and
	// already filtered by the egress rule.
	Candidates []*storage.KnowledgeObject
	// Dropped counts objects the caller already kept out of Candidates
	// (egress); they add to the result's Dropped.
	Dropped int
	// Load resolves an object's full content, and decrypts it, before it
	// is packed. nil uses the candidate as it is.
	Load func(ctx context.Context, id string) (*storage.KnowledgeObject, error)
}

// Run generates the result. Named types fall back to the deterministic
// listing when no model is usable (Degraded); prompt mode then fails with
// ErrProviderUnavailable.
func (e Engine) Run(ctx context.Context, in Input) (*Result, error) {
	req := in.Request
	opts := req.Options
	format := InferFormat(opts.Format, req.Instruction)
	res := &Result{
		Mode: req.Mode, Type: req.Type, Format: format,
		Topics: []Topic{}, Citations: []citation.Citation{}, Sources: []Source{}, Unfilled: []string{},
		GeneratedAt: time.Now().UTC(),
	}

	deterministic := req.Mode == ModeType && (opts.NoLLM || !e.Usable)
	if deterministic {
		res.Degraded = !opts.NoLLM
		if res.Degraded {
			res.DegradedReason = "no usable model (providers.content, providers.llm)"
		}
		return e.listing(res, in), nil
	}
	if !e.Usable || e.Gen == nil {
		return nil, fmt.Errorf("%w: set providers.content (or providers.llm) to a model that can run", ErrProviderUnavailable)
	}

	used, over := pack(ctx, in.Candidates, in.Load, e.Budget)
	res.Used, res.Dropped = len(used), over+in.Dropped
	if len(used) == 0 {
		return nil, ErrNoObjects
	}
	if req.Mode == ModeTemplate {
		return e.fill(ctx, req, res, used)
	}
	titled := opts.Titled || format == FormatJSON
	// The body of a json envelope is markdown.
	bodyFormat := format
	if format == FormatJSON {
		bodyFormat = FormatMarkdown
	}
	reply, err := e.Gen.Generate(ctx, buildPrompt(req, bodyFormat, titled, used))
	if err != nil {
		return e.failed(res, in, err)
	}
	res.Model = e.Gen.Name()

	scope := make(map[string]*storage.KnowledgeObject, len(used))
	for _, u := range used {
		scope[u.obj.ID] = u.obj
		res.Sources = append(res.Sources, Source{ID: u.obj.ID})
	}
	body := reply
	var env envelope
	if titled {
		if env, err = parseEnvelope(reply); err != nil {
			return nil, err
		}
		body = env.Body
		res.Title = cleanTitle(env.Title)
		res.Topics = enforceTopics(env, func(id string) bool { return scope[id] != nil })
	}
	return e.finish(res, body, scope, bodyFormat, opts.NoCitations)
}

// failed answers a model call that returned an error. A named type falls
// back to the listing, marked degraded with the cause: the model may be a
// default no one has started. An instruction or a template has no such
// answer: a model that cannot be reached is a missing prerequisite, any
// other failure the model's.
func (e Engine) failed(res *Result, in Input, err error) (*Result, error) {
	if in.Request.Mode == ModeType {
		res.Degraded, res.DegradedReason = true, "the model failed: "+err.Error()
		return e.listing(res, in), nil
	}
	if unreachable(err) {
		return nil, fmt.Errorf("%w: %w", ErrProviderUnavailable, err)
	}
	return nil, fmt.Errorf("generate: %w", err)
}

// unreachable reports a call that never connected: refused, unroutable or
// an unknown host.
func unreachable(err error) bool {
	var op *net.OpError
	var dns *net.DNSError
	return errors.Is(err, syscall.ECONNREFUSED) || (errors.As(err, &op) && op.Op == "dial") || errors.As(err, &dns)
}

// finish checks the body's citations against the objects the model was
// given, strips what is out of scope, and shapes the printed body.
func (e Engine) finish(res *Result, body string, scope map[string]*storage.KnowledgeObject, bodyFormat string, noCitations bool) (*Result, error) {
	cites := citation.ParseCitations(body)
	if errs := citation.ValidateCitations(cites, scope); len(errs) > 0 {
		body, res.StrippedRefs = citation.Rewrite(body, func(id string) bool { return scope[id] != nil })
		cites = citation.ParseCitations(body)
	}
	if len(cites) == 0 {
		return nil, fmt.Errorf("%w: the model cited no object it was given", ErrUncited)
	}
	cited := map[string]bool{}
	for _, id := range citation.ExtractCitationIDs(cites) {
		cited[id] = true
	}
	for i := range res.Sources {
		res.Sources[i].Cited = cited[res.Sources[i].ID]
	}
	citation.EnrichCitationsWithEntities(cites, scope)
	res.Citations = cites

	switch {
	case noCitations:
		body, _ = citation.Rewrite(body, func(string) bool { return false })
	case bodyFormat == FormatMarkdown && res.Format != FormatJSON:
		// a json envelope lists its citations; the body keeps its markers
		body += citation.BuildReferenceTable(cites, scope)
	}
	res.Body = body
	return res, nil
}

// listing is the deterministic path: the renderer ctxt content always had,
// one section per object with its snippet and a [ref:ID] marker.
func (e Engine) listing(res *Result, in Input) *Result {
	cands := in.Candidates
	over := 0
	if len(cands) > DeterministicCap {
		over = len(cands) - DeterministicCap
		cands = cands[:DeterministicCap]
	}
	res.Used, res.Dropped = len(cands), over+in.Dropped
	for _, c := range cands {
		res.Sources = append(res.Sources, Source{ID: c.ID, Cited: !in.Request.Options.NoCitations})
	}
	if in.Request.Options.NoCitations {
		res.Body = composition.Compose(cands, in.Request.Type)
		return res
	}
	r := composition.WithCitations(cands, in.Request.Type)
	res.Body = r.Content
	res.Citations = r.Citations
	return res
}
