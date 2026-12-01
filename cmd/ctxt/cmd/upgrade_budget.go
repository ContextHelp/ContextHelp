package cmd

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"hop.top/kit/go/console/output"
	"hop.top/kit/go/core/netpolicy"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings"
	embregistry "github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/providers/netloc"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/upgrade"
)

// budgetCall is one step's calls of one provider role in a reanalysis:
// where they go.
type budgetCall struct {
	Pipeline, Step, Role string
	providers.Target
}

// installedStep is an installed step a reanalysis would run: it runs out
// of process and reports no provider, so its cost cannot be known.
type installedStep struct{ Pipeline, Step string }

// budgetCalls lists, for each pipeline family in families (bare or
// versioned), the steps a reanalysis on stored content runs that call a
// provider role (llm, vision, summarization, embedding) and where those
// calls go, resolved from c alone: providers.<role> with each pipeline's
// override, as the registry build resolves them. The embedding role is
// not per pipeline: each embedding step calls every target embedding
// returns, asked once and only when a step that runs embeds (its error is
// budgetCalls'). No provider is built or probed, so a dry run can ask and
// a broken provider config does not change the answer. installed are the
// installed steps among the ones it runs. A family that is not a built-in
// or is not re-run on stored content is left out (each of its objects is
// refused as it runs), and so is a stub, which makes no call.
func budgetCalls(c *config.Config, families []string, embedding func() ([]providers.Target, error)) (calls []budgetCall, installed []installedStep, err error) {
	if c == nil {
		c = &config.Config{}
	}
	var (
		embTargets  []providers.Target
		embResolved bool
	)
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
		use, ok := builtins.PipelineProviders(family, c.Providers, c.Pipelines, c.Duplicates, c.Server.EffectiveAccess())
		if !ok {
			continue
		}
		// The steps a reanalysis on stored content runs, by its own rules:
		// a pipeline it would not re-run makes no call.
		run, ok := service.StoredContentSteps(use.Steps)
		if !ok {
			continue
		}
		for _, step := range run {
			if slices.Contains(use.Installed, step) {
				installed = append(installed, installedStep{Pipeline: family, Step: step})
			}
		}
		for _, r := range use.Roles {
			target := resolveRole(r)
			if target.IsStub() {
				continue
			}
			for _, step := range run {
				if slices.Contains(r.Steps, step) {
					calls = append(calls, budgetCall{Pipeline: family, Step: step, Role: r.Role, Target: target})
				}
			}
		}
		for _, step := range run {
			if !slices.Contains(use.EmbeddingSteps, step) {
				continue
			}
			if !embResolved {
				if embTargets, err = embedding(); err != nil {
					return nil, nil, err
				}
				embResolved = true
			}
			for _, target := range embTargets {
				calls = append(calls, budgetCall{Pipeline: family, Step: step, Role: "embedding", Target: target})
			}
		}
	}
	return calls, installed, nil
}

// resolveRole is where the calls of role r go, from its config alone.
func resolveRole(r builtins.RoleUse) providers.Target {
	switch r.Role {
	case builtins.RoleVision:
		return providers.ResolveVision(r.Config)
	case builtins.RoleSummarization:
		return providers.ResolveSummarization(r.Config)
	}
	return providers.ResolveLLM(r.Config)
}

// embeddingTargets are where the embedding step's calls go: each embedding
// model it populates (the registry's populate set), resolved as the step
// resolves it (config, -c and env over the model's registry entry). No
// provider is built. A model whose provider cannot be resolved, or that
// resolves to the stub, makes no call and is left out.
func embeddingTargets(ctx context.Context, db *sql.DB) ([]providers.Target, error) {
	store := embregistry.New(db)
	models, err := store.Populating(ctx, time.Now())
	if err != nil {
		return nil, fmt.Errorf("embedding models: %w", err)
	}
	r := newEmbeddingResolver()
	r.Registry = store
	var out []providers.Target
	for _, m := range models {
		res, err := r.Resolve(ctx, embeddings.Request{ModelID: m.ModelID})
		if err != nil {
			continue
		}
		if t := providers.EmbeddingTarget(res.Backend, res.Model, res.Endpoint); !t.IsStub() && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out, nil
}

// refuseUnpricedModels refuses, before anything runs, a budgeted run whose
// selected objects' pipelines would make a call the budget cannot charge:
// an installed step (out of process, its calls unknown), or a call of the
// llm, vision, summarization or embedding role to a hosted model the
// catalog has no price for, or to an operator's own server
// (openai-compatible, Ollama) off this machine and network. Where the
// calls go is read from config and, when a selected step embeds, the
// embedding registry (budgetCalls).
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
	return refuseUnpricedStamps(ctx, warn, db, stamps)
}

// refuseUnpricedStamps is refuseUnpricedModels for the objects of the
// stored pipeline stamps.
func refuseUnpricedStamps(ctx context.Context, warn io.Writer, db *sql.DB, stamps []string) error {
	calls, installed, err := budgetCalls(cfg, stamps, func() ([]providers.Target, error) { return embeddingTargets(ctx, db) })
	if err != nil {
		return fmt.Errorf("upgrade run: %w", err)
	}
	if len(installed) > 0 {
		return installedRefusal(installed)
	}
	hosts := localHosts(cfg)
	needsCatalog := func(u budgetCall) bool { return u.NeedsCatalogPrice(hosts) }
	if !slices.ContainsFunc(calls, needsCatalog) {
		return unpricedRefusal(unpricedCalls(ctx, calls, hosts), nil, hosts)
	}
	fetched, catalogErr := providers.RefreshCatalog(ctx, false)
	if catalogErr != nil {
		fmt.Fprintf(warn, "Warning: upgrade run --budget: %v; checking prices against the cached catalog\n", catalogErr)
	}
	unpriced := unpricedCalls(ctx, calls, hosts)
	if catalogErr == nil && !fetched && slices.ContainsFunc(unpriced, needsCatalog) {
		// The cache was fresh, so nothing was fetched: the model may be
		// newer than it. Fetch once, whatever the cache's age.
		if _, catalogErr = providers.RefreshCatalog(ctx, true); catalogErr == nil {
			unpriced = unpricedCalls(ctx, calls, hosts)
		}
	}
	return unpricedRefusal(unpriced, catalogErr, hosts)
}

// localHosts are the host names c declares local (providers.local_hosts);
// none when there is no config.
func localHosts(c *config.Config) netloc.Hosts {
	if c == nil {
		return nil
	}
	return c.Providers.LocalHosts
}

// installedRefusal is the refusal of a budgeted run whose pipelines run
// installed steps: they run out of process and report no provider, so
// what they cost cannot be known.
func installedRefusal(installed []installedStep) error {
	parts := make([]string, len(installed))
	for i, s := range installed {
		parts[i] = fmt.Sprintf("%s (pipeline %s)", s.Step, s.Pipeline)
	}
	label := "installed step"
	if len(installed) > 1 {
		label = "installed steps"
	}
	e := output.UsageError(fmt.Sprintf("upgrade run: --budget cannot charge %s %s: installed steps run out of process and report no cost",
		label, strings.Join(parts, ", ")))
	e.SuggestedFix = "drop --budget to run them uncharged, or remove them from these pipelines' insert_steps"
	return e
}

// unpricedCalls are the ones of calls no price is known for, with hosts
// counted local.
func unpricedCalls(ctx context.Context, calls []budgetCall, hosts netloc.Hosts) []budgetCall {
	var out []budgetCall
	for _, u := range calls {
		if !u.Priced(ctx, hosts) {
			out = append(out, u)
		}
	}
	return out
}

// unpricedRefusal is the refusal of a budgeted run whose calls unpriced
// the budget cannot charge, nil when there are none. catalogErr is why the
// catalog could not be brought up to date, nil when it was: when every
// unpriced call is a hosted model, it is the cause. hosts count local.
func unpricedRefusal(unpriced []budgetCall, catalogErr error, hosts netloc.Hosts) error {
	if len(unpriced) == 0 {
		return nil
	}
	msg := "upgrade run: --budget cannot charge calls to " + describeUnpriced(unpriced) + ": no price is known for them"
	if catalogErr != nil && !slices.ContainsFunc(unpriced, func(u budgetCall) bool { return !u.NeedsCatalogPrice(hosts) }) {
		e := output.PrerequisiteError(fmt.Sprintf("%s (%v)", msg, catalogErr))
		if errors.Is(catalogErr, netpolicy.ErrOffline) {
			e.SuggestedFix = "run again without --offline so the model catalog can be fetched, or drop --budget"
		} else {
			e.SuggestedFix = "run again once the model catalog can be fetched, drop --budget, or configure a local backend for these roles"
		}
		return e
	}
	e := output.UsageError(msg)
	e.SuggestedFix = "configure a model the catalog prices (these are not in it, or are servers off this network) or a local backend for these roles, or drop --budget"
	return e
}

// describeUnpriced names each role, backend/model and pipeline once, with
// the steps that call it: "llm openai/gpt-x (pipeline text.long, steps a,
// b)".
func describeUnpriced(unpriced []budgetCall) string {
	type group struct{ what, pipeline string }
	var order []group
	steps := map[group][]string{}
	for _, u := range unpriced {
		g := group{providers.CallName(u.Role, u.Backend, u.Model), u.Pipeline}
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
