package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	kitllm "hop.top/kit/go/ai/llm"

	"github.com/ideacrafterslabs/ctxt/internal/compose"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/retrieval"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Errors of composition. The HTTP handler maps each to a status and a
// code; the client maps the code to an exit code (ADR-087 section 6).
var (
	// ErrInvalidCompose marks a request dpkms refuses as malformed: an
	// empty query, an unsupported language or structure, a negative budget.
	ErrInvalidCompose = errors.New("invalid compose request")
	// ErrComposeNoWriter: no language model is configured, or it is
	// unavailable.
	ErrComposeNoWriter = errors.New("compose: no language model")
	// ErrComposeLocalOnly: knowledge.compose.local_only is set and the
	// configured model is not local.
	ErrComposeLocalOnly = errors.New("compose: local_only is set and the language model is not local")
	// ErrComposeHostedDenied: a hosted writer for a viewer who is not the
	// owner, without knowledge.compose.allow_hosted_for_shared.
	ErrComposeHostedDenied = errors.New("compose: a hosted language model may not write for this viewer")
	// ErrComposeUnpriced: a hosted model the catalog has no price for.
	ErrComposeUnpriced = errors.New("compose: the hosted language model has no known price")
	// ErrComposeBudget: the estimate or the spend is over the budget.
	ErrComposeBudget = errors.New("compose: over budget")
)

// ComposeModel is the language model that writes. A nil LLM says there is
// none; Why names the reason.
type ComposeModel struct {
	LLM compose.Generator
	// Name is the provider and model as a person reads them
	// ("ollama/qwen3:4b-instruct-2507-q4_K_M").
	Name string
	// Local is true for a server on this machine or its private network:
	// free, and where passages may go whatever their class.
	Local bool
	// Scheme and Model price a hosted call.
	Scheme, Model string
	Why           string
}

// ComposeModels supplies the writer of composition and of translation.
type ComposeModels interface {
	ComposeModel(ctx context.Context) ComposeModel
}

// WithComposeModels gives the service its writer. Without one, compose and
// translation answer that no language model is available.
func WithComposeModels(m ComposeModels) Option {
	return func(s *Service) { s.composeModels = m }
}

// ComposeRequest is the body of POST /api/v1/compose.
type ComposeRequest struct {
	// Query is the question or topic. Required.
	Query string `json:"query"`
	// Structure is one of compose.Structures; empty lets the rules choose.
	Structure string `json:"structure,omitempty"`
	// Language is the output language; empty takes the instance's.
	Language string `json:"language,omitempty"`
	// Filter narrows the seed search, as in find.
	Filter FindFilter `json:"filter,omitzero"`
	// Search holds find's retrieval knobs for the seed search.
	Search FindSearch `json:"search,omitzero"`
	// Collections scopes composition strictly to objects in these
	// collections (by name or ID).
	Collections []string `json:"collections,omitempty"`
	// Objects scopes composition strictly to these object IDs.
	Objects []string `json:"objects,omitempty"`
	// BudgetUSD caps the spend at a hosted provider for this request;
	// zero takes knowledge.compose.budget_usd.
	BudgetUSD float64 `json:"budget_usd,omitempty"`
	// DryRun returns the plan and its cost without calling a model.
	DryRun bool `json:"dry_run,omitempty"`
}

// ComposeModelInfo says which model writes and where it runs.
type ComposeModelInfo struct {
	Name  string `json:"name"`
	Local bool   `json:"local"`
}

// ComposeResult is the response of POST /api/v1/compose.
type ComposeResult struct {
	// Result is the document; nil on a dry run.
	*compose.Result
	// Plan is what the request does: structure and why, entities, counts,
	// calls and input tokens.
	Plan  compose.Plan      `json:"plan"`
	Model *ComposeModelInfo `json:"model,omitempty"`
	// CostUSD is what the calls cost at the model's catalog price (0 for a
	// local model); on a dry run, the estimate. CostKnown is false when no
	// price is known.
	CostUSD   float64 `json:"cost_usd"`
	CostKnown bool    `json:"cost_known"`
	DryRun    bool    `json:"dry_run,omitempty"`
	// Refusal is, on a dry run, why a real run would be refused.
	Refusal string `json:"refusal,omitempty"`
	// Withheld counts statements left out because their passages are
	// classed and the writer is hosted.
	Withheld int `json:"withheld,omitempty"`
	// Semantic reports whether the seed search's vector leg ran.
	Semantic *retrieval.SemanticReport `json:"semantic,omitempty"`
}

// writerChoice is the writer a request may use, or why it may not.
type writerChoice struct {
	model   ComposeModel
	hosted  bool
	budget  float64
	refusal error
}

// chooseWriter applies the local and hosted rules of ADR-087 section 5:
// a local model always; a hosted one only for the owner (or when
// allow_hosted_for_shared), with a known price and a budget; never when
// local_only is set.
func chooseWriter(m ComposeModel, c config.KnowledgeComposeConfig, owner bool, override float64, priced func() bool) writerChoice {
	ch := writerChoice{model: m, budget: c.BudgetUSD}
	if ch.budget <= 0 {
		ch.budget = config.DefaultComposeBudgetUSD
	}
	if override > 0 {
		ch.budget = override
	}
	if m.LLM == nil {
		why := m.Why
		if why == "" {
			why = "no language model is configured"
		}
		ch.refusal = fmt.Errorf("%w: %s", ErrComposeNoWriter, why)
		return ch
	}
	if m.Local {
		return ch
	}
	ch.hosted = true
	switch {
	case c.LocalOnly:
		ch.refusal = fmt.Errorf("%w (%s)", ErrComposeLocalOnly, m.Name)
	case !owner && !c.AllowHostedForShared:
		ch.refusal = fmt.Errorf("%w: set knowledge.compose.allow_hosted_for_shared to allow it (%s)", ErrComposeHostedDenied, m.Name)
	case !priced():
		ch.refusal = fmt.Errorf("%w: %s", ErrComposeUnpriced, m.Name)
	}
	return ch
}

// writer resolves the writer of a request.
func (s *Service) writer(ctx context.Context, override float64) writerChoice {
	var m ComposeModel
	if s.composeModels != nil {
		m = s.composeModels.ComposeModel(ctx)
	} else {
		m.Why = "no writer is wired to this service"
	}
	priced := func() bool {
		_, ok := providers.CallUsage{Scheme: m.Scheme, Model: m.Model, Local: m.Local}.Cost(ctx)
		return ok
	}
	return chooseWriter(m, s.Cfg.Knowledge.Compose, viewerUnrestricted(ctx), override, priced)
}

func composeLimits(c config.KnowledgeComposeConfig) compose.Limits {
	return compose.Limits{
		MaxCalls: c.MaxCalls, MaxGroups: c.MaxGroups, Parallel: c.Parallel,
		InputTokens: c.InputTokens, CallTimeout: c.CallTimeout,
	}.WithDefaults()
}

// ComposeAbout writes the knowledge set of a query as one of the seven
// structures: consolidate, choose the structure by rule, write the
// statements with the instance's language model, and attach every quote and
// credit from the stored claims. A dry run plans it without a model call.
func (s *Service) ComposeAbout(ctx context.Context, req ComposeRequest, sem retrieval.SemanticSource) (*ComposeResult, error) {
	if strings.TrimSpace(req.Query) == "" {
		return nil, fmt.Errorf("%w: query is required", ErrInvalidCompose)
	}
	if req.Structure != "" && !compose.IsStructure(req.Structure) {
		return nil, fmt.Errorf("%w: structure %q (expected %s)", ErrInvalidCompose, req.Structure, strings.Join(compose.Structures, "|"))
	}
	if req.BudgetUSD < 0 {
		return nil, fmt.Errorf("%w: budget must not be negative", ErrInvalidCompose)
	}
	lang, err := s.Cfg.ResolveLanguage(req.Language)
	if err != nil {
		return nil, fmt.Errorf("%w: language: %w", ErrInvalidCompose, err)
	}
	set, semantic, err := s.composeSet(ctx, req, lang, sem)
	if err != nil {
		return nil, err
	}
	choice := s.writer(ctx, req.BudgetUSD)
	withheld := 0
	if choice.hosted {
		set, withheld = s.withholdClassed(ctx, set)
	}
	sel := compose.Select(req.Query, req.Structure, set)
	lim := composeLimits(s.Cfg.Knowledge.Compose)
	in := compose.Input{Query: req.Query, Language: lang, Selection: sel, Set: set, Limits: lim}
	plan := compose.Describe(in)
	res := &ComposeResult{Plan: plan, Semantic: semantic, Withheld: withheld, DryRun: req.DryRun}
	if choice.model.LLM != nil {
		res.Model = &ComposeModelInfo{Name: choice.model.Name, Local: choice.model.Local}
	}
	est, known := estimateCost(ctx, choice, plan)
	res.CostUSD, res.CostKnown = est, known
	if choice.refusal == nil && choice.hosted && est > choice.budget {
		choice.refusal = fmt.Errorf("%w: the estimate is $%.4f, the budget $%.2f", ErrComposeBudget, est, choice.budget)
	}
	if req.DryRun {
		if choice.refusal != nil {
			res.Refusal = choice.refusal.Error()
		}
		return res, nil
	}
	if choice.refusal != nil {
		return nil, choice.refusal
	}
	rctx, rec := providers.WithCallRecorder(ctx)
	gen := choice.model.LLM
	if choice.hosted {
		gen = &budgetGenerator{inner: gen, rec: rec, budget: choice.budget}
	}
	out, err := compose.Run(rctx, gen, in)
	if err != nil {
		if errors.Is(err, ErrComposeBudget) {
			return nil, err
		}
		return nil, err
	}
	res.Result = out
	res.CostUSD, res.CostKnown = spent(rctx, rec)
	return res, nil
}

// composeSet builds the knowledge set of the request: the pages of the
// consolidation, up to knowledge.compose.pages, merged.
func (s *Service) composeSet(ctx context.Context, req ComposeRequest, lang string, sem retrieval.SemanticSource) (*consolidate.KnowledgeSet, *retrieval.SemanticReport, error) {
	pages := s.Cfg.Knowledge.Compose.Pages
	if pages <= 0 {
		pages = config.DefaultComposePages
	}
	var got []*consolidate.KnowledgeSet
	var semantic *retrieval.SemanticReport
	cursor := ""
	for len(got) < pages {
		cr, err := s.Consolidate(ctx, ConsolidateRequest{
			Query: req.Query, Language: lang, Filter: req.Filter, Search: req.Search,
			Collections: req.Collections, Objects: req.Objects, Cursor: cursor,
		}, sem)
		if err != nil {
			if errors.Is(err, ErrInvalidConsolidate) {
				return nil, nil, fmt.Errorf("%w: %s", ErrInvalidCompose, strings.TrimPrefix(err.Error(), ErrInvalidConsolidate.Error()+": "))
			}
			return nil, nil, err
		}
		if semantic == nil {
			semantic = cr.Semantic
		}
		got = append(got, cr.KnowledgeSet)
		if cr.Next == "" {
			break
		}
		cursor = cr.Next
	}
	return consolidate.Merge(got), semantic, nil
}

// withholdClassed leaves out the statements whose passages are classed
// (ADR-080): they are never sent to a hosted provider. A thread with a
// member left out is left out whole, so none is shown with one side.
func (s *Service) withholdClassed(ctx context.Context, set *consolidate.KnowledgeSet) (*consolidate.KnowledgeSet, int) {
	store := s.Store(ctx)
	classed := map[string]bool{}
	checked := map[string]bool{}
	check := func(e consolidate.Evidence) bool {
		if !checked[e.ObjectID] {
			checked[e.ObjectID] = true
			if o, err := store.Objects().Get(ctx, e.ObjectID); err == nil {
				classed[e.ObjectID] = len(o.Classes) > 0
				if o.Graph != nil {
					for _, n := range o.Graph.Nodes {
						if len(storage.NodeClasses(n)) > 0 {
							classed[e.ObjectID+"|"+n.ID] = true
						}
					}
				}
			} else {
				classed[e.ObjectID] = true // unreadable: never sent
			}
		}
		return classed[e.ObjectID] || (e.ClaimID != "" && classed[e.ObjectID+"|"+e.ClaimID])
	}
	drop := map[string]bool{}
	for _, st := range set.Statements {
		for _, e := range st.Evidence {
			if check(e) {
				drop[st.ID] = true
				break
			}
		}
	}
	for _, th := range set.Threads {
		for _, id := range th.Statements {
			if drop[id] {
				for _, other := range th.Statements {
					drop[other] = true
				}
				break
			}
		}
	}
	if len(drop) == 0 {
		return set, 0
	}
	out := *set
	out.Statements = nil
	for _, st := range set.Statements {
		if !drop[st.ID] {
			out.Statements = append(out.Statements, st)
		}
	}
	out.Threads = nil
	for _, th := range set.Threads {
		if !drop[th.Statements[0]] {
			out.Threads = append(out.Threads, th)
		}
	}
	return &out, len(drop)
}

// estimatedReplyTokens is the output a call is assumed to write, for the
// estimate only.
const estimatedReplyTokens = 1500

// estimateCost prices the plan at the model's catalog rate: nothing for a
// local model, the rate times the plan's tokens for a hosted one, unknown
// when no price exists.
func estimateCost(ctx context.Context, ch writerChoice, plan compose.Plan) (float64, bool) {
	if ch.model.LLM == nil {
		return 0, false
	}
	if ch.model.Local {
		return 0, true
	}
	price, ok := kitllm.PriceOf(ctx, ch.model.Scheme, ch.model.Model)
	if !ok {
		return 0, false
	}
	u := kitllm.Usage{PromptTokens: plan.InputTokens, CompletionTokens: plan.Calls * estimatedReplyTokens}
	return u.Cost(price), true
}

// spent is what the recorded calls cost.
func spent(ctx context.Context, rec *providers.CallRecorder) (float64, bool) {
	usd, unpriced := rec.Cost(ctx)
	return usd, len(unpriced) == 0
}

// budgetGenerator refuses a call once the recorded spend has reached the
// budget, or cannot be told.
type budgetGenerator struct {
	inner  compose.Generator
	rec    *providers.CallRecorder
	budget float64
}

func (g *budgetGenerator) Generate(ctx context.Context, prompt string) (string, error) {
	usd, unpriced := g.rec.Cost(ctx)
	if len(unpriced) > 0 {
		return "", fmt.Errorf("%w: a call reported no usage, its cost is not known", ErrComposeBudget)
	}
	if usd >= g.budget {
		return "", fmt.Errorf("%w: spent $%.4f of $%.2f", ErrComposeBudget, usd, g.budget)
	}
	return g.inner.Generate(ctx, prompt)
}

// translateSet gives each statement of the set that is not in the output
// language a text in it, through the writer, and says in the set's
// Translation what was and was not done: nothing is skipped silently.
func (s *Service) translateSet(ctx context.Context, set *consolidate.KnowledgeSet, lang string) {
	choice := s.writer(ctx, 0)
	if choice.refusal != nil {
		set.Translation = &consolidate.Translation{
			Status: consolidate.TranslationUnavailable,
			Notice: "statements are not translated: " + choice.refusal.Error() + "; each statement is shown in the language of its passage",
		}
		return
	}
	work, withheld := set, 0
	if choice.hosted {
		work, withheld = s.withholdClassed(ctx, set)
	}
	rctx, rec := providers.WithCallRecorder(ctx)
	gen := choice.model.LLM
	if choice.hosted {
		gen = &budgetGenerator{inner: gen, rec: rec, budget: choice.budget}
	}
	lim := composeLimits(s.Cfg.Knowledge.Compose)
	todo := work.Statements
	got, rep, err := compose.Translate(rctx, gen, lang, todo, lim)
	if err != nil {
		set.Translation = &consolidate.Translation{
			Status: consolidate.TranslationUnavailable,
			Notice: "statements are not translated: " + err.Error() + "; each statement is shown in the language of its passage",
		}
		return
	}
	for i := range set.Statements {
		if t, ok := got[set.Statements[i].ID]; ok {
			set.Statements[i].TextMain = t
		}
	}
	notice := ""
	if rep.Failed > 0 {
		notice += fmt.Sprintf("%d statements are not translated (a call failed or the call cap was reached); ", rep.Failed)
	}
	if withheld > 0 {
		notice += fmt.Sprintf("%d statements are not translated (their passages are classed and the writer is hosted); ", withheld)
	}
	set.Translation = &consolidate.Translation{Status: consolidate.TranslationOK, Notice: strings.TrimSuffix(notice, "; ")}
	if rep.Failed > 0 || withheld > 0 {
		set.Translation.Status = consolidate.TranslationPartial
	}
}
