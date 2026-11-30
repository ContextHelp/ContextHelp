package cmd

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"hop.top/kit/go/console/output"
	"hop.top/kit/go/core/netpolicy"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/upgrade"
)

// budgetLLM is one step's LLM calls in a reanalysis: where they go.
type budgetLLM struct {
	Pipeline, Step string
	providers.LLMTarget
}

// budgetLLMs lists, for each pipeline family in families (bare or
// versioned), the steps a reanalysis on stored content runs that call the
// LLM role and where those calls go, resolved from c alone: providers.llm
// with each pipeline's override, as the registry build resolves them. No
// provider is built or probed, so a dry run can ask and a broken provider
// config does not change the answer. A family that is not a built-in or
// is not re-run on stored content is left out (each of its objects is
// refused as it runs), and so is the stub, which makes no call.
func budgetLLMs(c *config.Config, families []string) []budgetLLM {
	if c == nil {
		c = &config.Config{}
	}
	var out []budgetLLM
	var seen []string
	for _, name := range families {
		family := name
		if parsed, _, ok := pipeline.ParseVersionedName(name); ok && parsed != "" {
			family = parsed
		}
		if slices.Contains(seen, family) {
			continue
		}
		seen = append(seen, family)
		use, ok := builtins.PipelineLLM(family, c.Providers, c.Pipelines, c.Duplicates, c.Server.EffectiveAccess())
		if !ok {
			continue
		}
		// The steps a reanalysis on stored content runs, by its own rules:
		// a pipeline it would not re-run makes no call.
		run, ok := service.StoredContentSteps(use.Steps)
		if !ok {
			continue
		}
		target := providers.ResolveLLM(use.Config)
		if target.IsStub() {
			continue
		}
		for _, step := range run {
			if slices.Contains(use.LLMSteps, step) {
				out = append(out, budgetLLM{Pipeline: family, Step: step, LLMTarget: target})
			}
		}
	}
	return out
}

// refuseUnpricedModels refuses, before anything runs, a budgeted run whose
// selected objects' pipelines would call an LLM the budget cannot charge:
// a hosted model the catalog has no price for, or an operator's own
// server (openai-compatible, Ollama) off this machine and network. Where
// the calls go is read from config (budgetLLMs).
//
// Only when one of them is hosted is the model catalog refreshed, once,
// when missing or stale; a selection that stays local fetches nothing.
// --offline fetches nothing, and a catalog left missing or stale (offline,
// or the fetch failed) is warned about: the check then runs on the cached
// catalog. When a hosted model is still unpriced and that refresh had
// nothing to fetch (the cache was fresh), the catalog is fetched once more,
// forced, in case the model is newer than the cache.
//
// A refusal because the catalog could not be fetched is PREREQUISITE (the
// same run can succeed once it can be); one the config causes (a model no
// catalog prices, a remote server) is a usage error.
func refuseUnpricedModels(ctx context.Context, warn io.Writer, db *sql.DB, sel *upgrade.Selector) error {
	stamps, err := sel.MatchingPipelines(ctx, db)
	if err != nil {
		return fmt.Errorf("upgrade run: %w", err)
	}
	llms := budgetLLMs(cfg, stamps)
	needsCatalog := func(u budgetLLM) bool { return u.NeedsCatalogPrice() }
	if !slices.ContainsFunc(llms, needsCatalog) {
		return unpricedRefusal(unpricedLLMs(ctx, llms), nil)
	}
	fetched, catalogErr := providers.RefreshCatalog(ctx, false)
	if catalogErr != nil {
		fmt.Fprintf(warn, "Warning: upgrade run --budget: %v; checking prices against the cached catalog\n", catalogErr)
	}
	unpriced := unpricedLLMs(ctx, llms)
	if catalogErr == nil && !fetched && slices.ContainsFunc(unpriced, needsCatalog) {
		// The cache was fresh, so nothing was fetched: the model may be
		// newer than it. Fetch once, whatever the cache's age.
		if _, catalogErr = providers.RefreshCatalog(ctx, true); catalogErr == nil {
			unpriced = unpricedLLMs(ctx, llms)
		}
	}
	return unpricedRefusal(unpriced, catalogErr)
}

// unpricedLLMs are the calls of llms no price is known for.
func unpricedLLMs(ctx context.Context, llms []budgetLLM) []budgetLLM {
	var out []budgetLLM
	for _, u := range llms {
		if !u.Priced(ctx) {
			out = append(out, u)
		}
	}
	return out
}

// unpricedRefusal is the refusal of a budgeted run whose calls unpriced
// the budget cannot charge, nil when there are none. catalogErr is why the
// catalog could not be brought up to date, nil when it was: when every
// unpriced call is a hosted model, it is the cause.
func unpricedRefusal(unpriced []budgetLLM, catalogErr error) error {
	if len(unpriced) == 0 {
		return nil
	}
	msg := "upgrade run: --budget cannot charge calls to " + describeUnpriced(unpriced) + ": no price is known for them"
	if catalogErr != nil && !slices.ContainsFunc(unpriced, func(u budgetLLM) bool { return !u.NeedsCatalogPrice() }) {
		e := output.PrerequisiteError(fmt.Sprintf("%s (%v)", msg, catalogErr))
		if errors.Is(catalogErr, netpolicy.ErrOffline) {
			e.SuggestedFix = "run again without --offline so the model catalog can be fetched, or drop --budget"
		} else {
			e.SuggestedFix = "run again once the model catalog can be fetched, drop --budget, or configure a local LLM backend for these pipelines"
		}
		return e
	}
	e := output.UsageError(msg)
	e.SuggestedFix = "configure a model the catalog prices (these are not in it, or are servers off this network) or a local LLM backend for these pipelines, or drop --budget"
	return e
}

// describeUnpriced names each backend/model and pipeline once, with the
// steps that call it: "openai/gpt-x (pipeline text.long, steps a, b)".
func describeUnpriced(unpriced []budgetLLM) string {
	type group struct{ what, pipeline string }
	var order []group
	steps := map[group][]string{}
	for _, u := range unpriced {
		what := u.Backend + "/" + u.Model
		if u.Model == "" {
			what = u.Backend
		}
		g := group{what, u.Pipeline}
		if _, ok := steps[g]; !ok {
			order = append(order, g)
		}
		if !slices.Contains(steps[g], u.Step) {
			steps[g] = append(steps[g], u.Step)
		}
	}
	parts := make([]string, 0, len(order))
	for _, g := range order {
		label := "steps"
		if len(steps[g]) == 1 {
			label = "step"
		}
		parts = append(parts, fmt.Sprintf("%s (pipeline %s, %s %s)", g.what, g.pipeline, label, strings.Join(steps[g], ", ")))
	}
	return strings.Join(parts, "; ")
}
