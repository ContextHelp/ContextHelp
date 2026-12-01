package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
	kitcli "hop.top/kit/go/console/cli"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/doclang"
	"github.com/ideacrafterslabs/ctxt/internal/rederive"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/upgrade"
)

var upgradeRederiveCmd = &cobra.Command{
	Use:   "rederive",
	Short: "Re-derive stale summaries, tags and graph, by document language",
	Long: `rederive brings the stored derived data of this instance (section
summaries, tags, graph extraction) up to the current pipeline signature, for
the documents that are stale. It is the explicit form of the daemon's
automatic re-derive, with the counts first: the stale documents by changed
step and by detected language, then the run, limited to the languages asked
for. Originals (raw content) are never touched; only derived data is
rewritten, and the object keeps its id and ownership.

  --dry-run   count what is stale, by step and by language; changes nothing
  --yes       apply (required, unless --dry-run)
  --language  only documents in these languages (comma list of ISO 639-1
              codes such as fr,es; "unknown" names documents whose language
              is not detected). Others stay as stored for a later run
  --budget    ceiling in USD on model cost; also lets groups whose models
              are hosted run (they are deferred without it), charges every
              call and stops at the ceiling; a model with no known price
              is refused first, as with 'upgrade run --budget'
  --rate-limit  re-derives per second (0 = unbounded)

The run also does what follows a re-derive: it links the claims of each
object it re-derived to the claims of the others (the claim_link job, run
here with the local models; a missing or hosted model makes it do nothing
and say why), runs the entity merge pass once when the batch is finished,
and lists the entities the re-derive left with no mention (an old
namespace, reported and never merged across). --dry-run previews all of
it. Nothing here is priced: --budget only governs the pipelines' own steps.

A run is resumable: a re-derived document is stamped current and leaves the
stale set, so running the same command again does the rest. Progress shows
in 'ctxt upgrade status'. The command opens the store directly: stop the
daemon first (it holds the database lock), or run it on a copy.

Exit codes:
  0   done (or counts printed)
  1   a document failed, or the run stopped (budget, interruption)
  2   usage error (--yes missing, unknown language, unpriced model)
  70  prerequisite missing (model catalog unreachable under --budget)`,
	RunE: runUpgradeRederive,
}

func init() {
	upgradeCmd.AddCommand(upgradeRederiveCmd)
	upgradeRederiveCmd.Flags().String("language", "", "only documents in these languages (comma list: fr,es,unknown)")
	upgradeRederiveCmd.Flags().Float64("budget", 0, "model cost ceiling in USD; lets hosted-model groups run (0 = local models only)")
	upgradeRederiveCmd.Flags().Int("rate-limit", 0, "max re-derives per second (0 = unbounded)")
	upgradeRederiveCmd.Flags().Bool("yes", false, "apply the re-derive (required unless --dry-run)")

	cliconv.WithSideEffect(upgradeRederiveCmd, cliconv.SideEffectWrite)
	cliconv.WithIdempotency(upgradeRederiveCmd, cliconv.IdempotencyConditional)
	cliconv.WithExamples(upgradeRederiveCmd, []cliconv.Example{
		{Title: "Count the stale documents by step and language", Command: "ctxt upgrade rederive --dry-run"},
		{Title: "Re-derive the French documents", Command: "ctxt upgrade rederive --language fr --yes"},
		{Title: "Same, as JSON, capped at 2 USD", Command: "ctxt upgrade rederive --language fr --budget 2 --yes --format json"},
	})
	cliconv.WithNextSteps(upgradeRederiveCmd, []cliconv.NextStep{
		{Suggest: "ctxt upgrade status", Reason: "track progress while the run goes"},
		{Suggest: "ctxt upgrade rederive --dry-run", Reason: "confirm what is left"},
	})
}

// rederiveLanguages parses --language into codes; each must be one
// detection can answer with, or "unknown".
func rederiveLanguages(raw string) ([]string, error) {
	var out []string
	for _, c := range strings.Split(raw, ",") {
		c = strings.ToLower(strings.TrimSpace(c))
		if c == "" {
			continue
		}
		if c != rederive.UnknownLanguage && !slices.Contains(doclang.Codes(), c) {
			e := output.UsageError(fmt.Sprintf("upgrade rederive: unknown language %q", c))
			e.SuggestedFix = "use ISO 639-1 codes from " + strings.Join(doclang.Codes(), ", ") + ", or unknown"
			return nil, e
		}
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out, nil
}

// rederiveReport is the JSON document of a run.
type rederiveReport struct {
	Plan rederive.Plan `json:"plan"`
	// Result is absent on a dry run.
	Result *rederive.Result `json:"result,omitempty"`
}

func runUpgradeRederive(cmd *cobra.Command, _ []string) error {
	dryRun := kitcli.IsDryRun(cmd)
	yes, _ := cmd.Flags().GetBool("yes")
	langFlag, _ := cmd.Flags().GetString("language")
	budget, _ := cmd.Flags().GetFloat64("budget")
	rate, _ := cmd.Flags().GetInt("rate-limit")

	if !dryRun && !yes {
		e := output.UsageError("upgrade rederive: --yes is required to apply")
		e.SuggestedFix = "run with --dry-run to see the counts, then with --yes to apply"
		return e
	}
	langs, err := rederiveLanguages(langFlag)
	if err != nil {
		return err
	}
	if budget < 0 || rate < 0 {
		return output.UsageError("upgrade rederive: --budget and --rate-limit cannot be negative")
	}

	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	// The store opens read-only on a dry run; the registry always gets its
	// providers, which the locality of each group is judged from.
	models := &rederiveModels{}
	svc, cleanup, err := openServiceWithOpts(cmd, readOnlyFor(cmd), false, os.Stderr, true, models.serviceOptions(os.Stderr))
	if err != nil {
		return fmt.Errorf("upgrade rederive: %w", err)
	}
	defer cleanup()

	store, ok := svc.Store(asOwner(ctx)).Objects().(rederive.Store)
	if !ok {
		return errors.New("upgrade rederive: this storage backend cannot hold the re-derive tables")
	}
	shadowPath := ""
	if runDir, runErr := config.RunDir(dataDir()); runErr == nil {
		shadowPath = filepath.Join(runDir, "upgrade-state.json")
	}
	job := &rederive.Job{
		Store: store, Svc: svc, Registry: svc.Pipes,
		Enabled: true, Languages: langs, Budget: budget,
		Scope: asOwner,
		Text:  objectText(svc),
	}
	job.Knowledge = models.knowledge(ctx, svc)
	if rate > 0 {
		job.Pause = time.Second / time.Duration(rate)
	}
	ctx = asOwner(ctx)
	out := cmd.OutOrStdout()

	plan, err := job.Plan(ctx)
	if err != nil {
		return fmt.Errorf("upgrade rederive: %w", err)
	}
	if dryRun {
		if isJSONOutput() {
			return outputJSON(out, rederiveReport{Plan: plan})
		}
		renderRederivePlan(out, plan, langs)
		return nil
	}
	if budget > 0 && len(plan.Pipelines) > 0 {
		db, err := upgradeServiceDB(svc)
		if err != nil {
			return err
		}
		if err := refuseUnpricedStamps(ctx, cmd.ErrOrStderr(), db, plan.Pipelines); err != nil {
			return err
		}
	}
	if _, err := rederive.RecordSignatures(ctx, store, svc.Pipes); err != nil {
		return fmt.Errorf("upgrade rederive: %w", err)
	}
	job.Progress = upgrade.NewManager(shadowPath)

	res, runErr := job.Run(ctx, "cli")
	if isJSONOutput() {
		if err := outputJSON(out, rederiveReport{Plan: plan, Result: &res}); err != nil {
			return err
		}
	} else {
		renderRederiveResult(out, res)
	}
	if runErr != nil {
		return fmt.Errorf("upgrade rederive: %w", runErr)
	}
	if res.Failed > 0 || len(res.Stopped) > 0 {
		return fmt.Errorf("upgrade rederive: %d objects failed, %d groups stopped (left as stored)", res.Failed, len(res.Stopped))
	}
	return nil
}

// objectText is the text a document's language is detected from.
func objectText(svc *service.Service) func(ctx context.Context, id string) (string, error) {
	return func(ctx context.Context, id string) (string, error) {
		o, err := svc.Store(ctx).Objects().Get(ctx, id)
		if errors.Is(err, storage.ErrNotFound) {
			return "", fmt.Errorf("%w: %s", upgrade.ErrObjectGone, id)
		}
		if err != nil {
			return "", err
		}
		if o.TextContent != "" {
			return o.TextContent, nil
		}
		return o.RawContent, nil
	}
}

func rederiveKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func langCounts(m map[string]int) string {
	parts := make([]string, 0, len(m))
	for _, k := range rederiveKeys(m) {
		parts = append(parts, fmt.Sprintf("%s %d", k, m[k]))
	}
	return strings.Join(parts, ", ")
}

func renderRederivePlan(w io.Writer, p rederive.Plan, langs []string) {
	fmt.Fprintf(w, "Re-derive plan (target %s):\n", p.Target)
	fmt.Fprintf(w, "  stale documents: %d\n", p.Stale)
	if p.Stale > 0 {
		fmt.Fprintf(w, "  by language: %s\n", langCounts(p.ByLanguage))
		fmt.Fprintln(w, "  by step:")
		for _, st := range rederiveKeys(p.ByStep) {
			fmt.Fprintf(w, "    %s: %s\n", st, langCounts(p.ByStep[st]))
		}
	}
	if p.Stamped > 0 {
		fmt.Fprintf(w, "  stamped only (nothing to re-derive): %d\n", p.Stamped)
	}
	if len(langs) > 0 {
		fmt.Fprintf(w, "  selected by --language %s: %d\n", strings.Join(langs, ","), p.Selected)
	}
	for _, d := range p.Deferred {
		fmt.Fprintf(w, "  deferred %s: %d objects (%s)\n", d.Pipeline, d.Objects, d.Reason)
	}
	if p.Links != nil {
		renderLinkPlan(w, p.Links)
	}
	fmt.Fprintln(w, "(no changes made; add --yes without --dry-run to apply)")
}

// renderLinkPlan prints the preview of the knowledge steps.
func renderLinkPlan(w io.Writer, l *rederive.LinkPlan) {
	fmt.Fprintln(w, "  knowledge steps (claim links, entity merge):")
	fmt.Fprintf(w, "    objects that gain claims: %d (up to %d model calls to extract claims and entities)\n", l.ObjectsWithoutClaims, l.ExtractionCalls)
	fmt.Fprintf(w, "    objects holding claims not yet linked: %d\n", l.Backlog)
	fmt.Fprintf(w, "    claim links: at most %d pairs judged in at most %d model calls\n", l.ClaimPairs, l.ClaimLinkCalls)
	fmt.Fprintf(w, "    entities: %d, %d with no name from a document yet\n", l.Entities, l.EntitiesWithoutNames)
	fmt.Fprintf(w, "    entity merge now: %d candidate pairs, %d labels to embed, %d model calls (planned again after the re-derive)\n",
		l.EntityPairs, l.EntityEmbeddings, l.EntityModelCalls)
	for _, n := range l.Notes {
		fmt.Fprintf(w, "    note: %s\n", n)
	}
}

func renderRederiveResult(w io.Writer, r rederive.Result) {
	fmt.Fprintf(w, "Re-derive done: %d re-derived, %d stamped, %d left (language), %d skipped, %d failed, %d retry later, cost %.4f USD.\n",
		r.Processed, r.Stamped, r.Filtered, r.SkippedTotal(), r.Failed, r.Transient, r.CostUSD)
	renderKnowledgeResult(w, r.Knowledge)
	if r.Interrupted {
		fmt.Fprintln(w, "The run stopped early; run the same command again to resume.")
	}
}

// renderKnowledgeResult prints what the claim-link, entity-merge and
// stale-entity steps did.
func renderKnowledgeResult(w io.Writer, k *rederive.KnowledgeResult) {
	if k == nil {
		return
	}
	fmt.Fprintf(w, "Claims: %d objects hold claims; %d linked now (%d from earlier runs), %d queued for the daemon, %d failed.\n",
		k.WithClaims, k.Linked, k.Backlog, k.Queued, k.Failed)
	if m := k.Merge; m != nil {
		fmt.Fprintf(w, "Entity merge: %d merged, %d waiting in the review queue, %d ruled out, %d model calls.\n", m.Merged, m.Pending, m.Distinct, m.ModelCalls)
		for _, n := range m.Notes {
			fmt.Fprintf(w, "  note: %s\n", n)
		}
	}
	for _, n := range k.Notes {
		fmt.Fprintf(w, "  note: %s\n", n)
	}
	if k.StaleEntities > 0 {
		fmt.Fprintf(w, "Entities no document mentions any more: %d (left in their old namespace, never merged across namespaces):\n", k.StaleEntities)
		for _, s := range k.Stale {
			if len(s.ReplacedBy) > 0 {
				fmt.Fprintf(w, "  %s (now %s)\n", s.Slug, strings.Join(s.ReplacedBy, ", "))
			} else {
				fmt.Fprintf(w, "  %s\n", s.Slug)
			}
		}
	}
}
