package cmd

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	kitcli "hop.top/kit/go/console/cli"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/entitymerge"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

var entitiesLabelsCmd = &cobra.Command{
	Use:   "labels <slug>",
	Short: "Show the names an entity goes by, per language",
	Long: `Print the labels of one entity: every name it goes by, with its language
(und when the language is not known, mul for a name that is the same in
every language), its kind (pref, alt, former), the entity row that owns the
label and the object whose text carried it.

An entity that other entities were merged into shows their labels too; the
Owner column names the row each label belongs to. Labels of an object the
caller cannot read are not shown.

Exit codes:
  0   printed
  3   the entity does not exist`,
	Args: cobra.ExactArgs(1),
	RunE: runEntitiesLabels,
}

var entitiesCandidatesCmd = &cobra.Command{
	Use:   "candidates",
	Short: "List the merges the label keys call for",
	Long: `List the pairs of entities of one namespace that carry a label with the
same match key (case, accents and punctuation folded), each with the
entity that would win (the oldest) and whether the two labels are equal
as written (exact) or only once folded (fold). Entities in different
namespaces are never paired. Nothing is written; 'ctxt entity merge --auto'
applies the list.

With --status the command lists the review queue of the semantic merge
instead: pairs whose names look alike in another language or spelling
(a shared name the homonym guard held back, the same consonant skeleton,
a close spelling, or label vectors at or above the review threshold),
each with its cosine, its corroboration signals, the model's verdict and
why it is not merged yet. A pending pair waits for a verdict, a second
signal or your decision: merge it with 'ctxt entity merge <a> <b>' or
rule it out with 'ctxt entity distinct <a> <b>'. Statuses: pending,
merged, distinct, all.`,
	Args: cobra.NoArgs,
	RunE: runEntitiesCandidates,
}

var entitiesDistinctCmd = &cobra.Command{
	Use:   "distinct <a> <b>",
	Short: "Rule out a merge: the two entities are different things",
	Long: `Record that entities <a> and <b> are different things that share or
resemble a name. The pair leaves the review queue as distinct and neither
the deterministic merge nor the semantic one proposes it again. Nothing is
merged or changed on either entity but a distinct_from note.

  --dry-run   say what would be recorded; nothing is written
  --yes       apply (required, unless --dry-run)

Exit codes:
  0   recorded (or planned with --dry-run)
  2   usage error (--yes missing)
  3   an entity does not exist
  5   the token lacks admin:entities`,
	Args: cobra.ExactArgs(2),
	RunE: runEntitiesDistinct,
}

var entitiesMergeCmd = &cobra.Command{
	Use:   "merge <a> <b> | --auto",
	Short: "Merge entity a into entity b (a redirect, reversible)",
	Long: `Merge entity <a> into entity <b>: <a> becomes a redirect to <b>. Its row,
its slug and every edge that names it stay; its labels show on <b> and <b>
takes its names as aliases. 'ctxt entity unmerge <a>' undoes it.

The two entities must be in the same namespace, <b> must not itself be
merged, and <a> must not be merged already.

With --auto, no arguments: merge every pair the label keys call for (see
'ctxt entity candidates'), optionally in one --namespace.

With --auto --semantic the semantic stages run after that: pairs whose
names look alike across languages are found by name and by label vectors
(knowledge.entities.merge thresholds), counted for corroboration (a
shared co-mentioned entity, a shared external ID, shared dates or
numbers, a shared thread), and put to the local language model in batches.
A pair merges only when its score is high enough (or its names match), a
corroboration signal exists (two for people named in different
languages) and the model answers "same". "Different" closes the pair; any
other pair waits in the review queue ('ctxt entity candidates --status
pending'). Without a local model nothing merges and every pair waits.
--dry-run plans the run and calls no model.

  --dry-run   say what would merge; nothing is written
  --yes       apply (required, unless --dry-run)

Exit codes:
  0   merged (or planned with --dry-run)
  2   usage error (--yes missing, wrong arguments)
  3   an entity does not exist
  4   the merge is refused (another namespace, already merged)
  5   the token lacks admin:entities`,
	Args: cobra.MaximumNArgs(2),
	RunE: runEntitiesMerge,
}

var entitiesUnmergeCmd = &cobra.Command{
	Use:   "unmerge <slug>",
	Short: "Undo a merge: the entity is its own again",
	Long: `Clear the redirect of <slug>: its labels leave the entity it was merged
into, which drops the aliases only <slug> carried. Whatever had been
merged into <slug> before is merged into it again. The pair is
remembered as split, so a later mention of the same name does not join
them again.

  --dry-run   say which entity <slug> would leave; nothing is written
  --yes       apply (required, unless --dry-run)

Exit codes:
  0   unmerged (or planned with --dry-run)
  2   usage error (--yes missing)
  3   the entity does not exist
  4   the entity is not merged
  5   the token lacks admin:entities`,
	Args: cobra.ExactArgs(1),
	RunE: runEntitiesUnmerge,
}

func init() {
	entitiesCmd.AddCommand(entitiesLabelsCmd, entitiesCandidatesCmd, entitiesMergeCmd, entitiesUnmergeCmd, entitiesDistinctCmd)

	entitiesCandidatesCmd.Flags().String("namespace", "", "only entities of this namespace")
	entitiesCandidatesCmd.Flags().String("status", "", "list the semantic review queue instead: pending, merged, distinct or all")
	entitiesMergeCmd.Flags().Bool("semantic", false, "with --auto, also run the semantic stages (name and vector candidates, corroboration, a local model's verdict)")
	entitiesDistinctCmd.Flags().Bool("yes", false, "apply (required unless --dry-run)")
	entitiesMergeCmd.Flags().Bool("yes", false, "apply the merge (required unless --dry-run)")
	entitiesMergeCmd.Flags().Bool("auto", false, "merge every pair the label keys call for")
	entitiesMergeCmd.Flags().String("namespace", "", "with --auto, only entities of this namespace")
	entitiesUnmergeCmd.Flags().Bool("yes", false, "apply the unmerge (required unless --dry-run)")

	cliconv.WithSideEffect(entitiesLabelsCmd, cliconv.SideEffectRead)
	cliconv.WithSideEffect(entitiesCandidatesCmd, cliconv.SideEffectRead)
	cliconv.WithSideEffect(entitiesMergeCmd, cliconv.SideEffectWrite)
	cliconv.WithSideEffect(entitiesUnmergeCmd, cliconv.SideEffectWrite)
	cliconv.WithSideEffect(entitiesDistinctCmd, cliconv.SideEffectWrite)
	cliconv.WithIdempotency(entitiesDistinctCmd, cliconv.IdempotencyYes)
	cliconv.WithIdempotency(entitiesLabelsCmd, cliconv.IdempotencyYes)
	cliconv.WithIdempotency(entitiesCandidatesCmd, cliconv.IdempotencyYes)
	cliconv.WithIdempotency(entitiesMergeCmd, cliconv.IdempotencyConditional)
	cliconv.WithIdempotency(entitiesUnmergeCmd, cliconv.IdempotencyConditional)

	cliconv.WithExamples(entitiesLabelsCmd, []cliconv.Example{
		{Title: "Names of an entity, per language", Command: "ctxt entity labels concept/germany"},
		{Title: "JSON for scripting", Command: "ctxt entity labels concept/germany --format json"},
	})
	cliconv.WithExamples(entitiesCandidatesCmd, []cliconv.Example{
		{Title: "Pairs the label keys call for", Command: "ctxt entity candidates"},
		{Title: "One namespace", Command: "ctxt entity candidates --namespace concept --format json"},
	})
	cliconv.WithExamples(entitiesMergeCmd, []cliconv.Example{
		{Title: "Preview a merge", Command: "ctxt entity merge concept/allemagne concept/germany --dry-run"},
		{Title: "Merge the French placeholder into the entity", Command: "ctxt entity merge concept/allemagne concept/germany --yes"},
		{Title: "Merge every pair the label keys call for", Command: "ctxt entity merge --auto --yes"},
		{Title: "Plan the semantic stages (no model is called)", Command: "ctxt entity merge --auto --semantic --dry-run"},
		{Title: "Run the semantic stages", Command: "ctxt entity merge --auto --semantic --yes"},
	})
	cliconv.WithNextSteps(entitiesMergeCmd, []cliconv.NextStep{
		{Suggest: "ctxt entity labels <winner>", Reason: "see the labels now shown on the winner"},
		{Suggest: "ctxt entity unmerge <loser>", Reason: "undo the merge"},
	})
	cliconv.WithExamples(entitiesUnmergeCmd, []cliconv.Example{
		{Title: "Preview", Command: "ctxt entity unmerge concept/allemagne --dry-run"},
		{Title: "Undo a merge", Command: "ctxt entity unmerge concept/allemagne --yes"},
	})
	cliconv.WithNextSteps(entitiesUnmergeCmd, []cliconv.NextStep{
		{Suggest: "ctxt entity labels <winner>", Reason: "confirm the labels left the winner"},
	})
	cliconv.WithNextSteps(entitiesCandidatesCmd, []cliconv.NextStep{
		{Suggest: "ctxt entity merge --auto --dry-run", Reason: "plan the merges before applying them"},
		{Suggest: "ctxt entity candidates --status pending", Reason: "pairs the semantic merge left for review"},
	})
	cliconv.WithNextSteps(entitiesDistinctCmd, []cliconv.NextStep{
		{Suggest: "ctxt entity candidates --status distinct", Reason: "see the pairs ruled out"},
		{Suggest: "ctxt entity merge <a> <b>", Reason: "merge them after all, if the ruling was wrong"},
	})
	cliconv.WithExamples(entitiesDistinctCmd, []cliconv.Example{
		{Title: "Preview", Command: "ctxt entity distinct place/paris place/paris-texas --dry-run"},
		{Title: "Rule a pair out for good", Command: "ctxt entity distinct place/paris place/paris-texas --yes"},
	})
	cliconv.WithExamples(entitiesCandidatesCmd, []cliconv.Example{
		{Title: "Pairs waiting for a decision", Command: "ctxt entity candidates --status pending"},
		{Title: "Everything the semantic merge decided", Command: "ctxt entity candidates --status all --format json"},
	})
}

// entitySemanticTimeout bounds one semantic merge request.
const entitySemanticTimeout = 30 * time.Minute

func semanticFlag(cmd *cobra.Command) bool {
	v, _ := cmd.Flags().GetBool("semantic")
	return v
}

// requireYes refuses a mutation without --yes, unless it is a dry run.
func requireYes(cmd *cobra.Command, what string) error {
	yes, _ := cmd.Flags().GetBool("yes")
	if yes || kitcli.IsDryRun(cmd) {
		return nil
	}
	e := output.UsageError(what + ": --yes is required to apply")
	e.SuggestedFix = "run with --dry-run to see what would change, then with --yes to apply"
	return e
}

func runEntitiesLabels(cmd *cobra.Command, args []string) error {
	client, err := newEntityClient(cmd)
	if err != nil {
		return err
	}
	labels, err := client.EntityLabels(cmd.Context(), args[0])
	if err != nil {
		return fmt.Errorf("entity labels: %w", err)
	}
	if labels == nil {
		labels = []storage.EntityLabel{}
	}
	if isJSONOutput() {
		return outputJSON(cmd.OutOrStdout(), labels)
	}
	rows := make([][]string, 0, len(labels))
	for _, l := range labels {
		rows = append(rows, []string{l.Lang, l.Label, l.Kind, l.EntitySlug, l.SourceObjectID})
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Labels of %s (%d)\n\n", args[0], len(labels))
	printTable(cmd.OutOrStdout(), []string{"Lang", "Label", "Kind", "Owner", "Source"}, rows)
	return nil
}

func runEntitiesCandidates(cmd *cobra.Command, _ []string) error {
	ns, _ := cmd.Flags().GetString("namespace")
	status, _ := cmd.Flags().GetString("status")
	client, err := newEntityClient(cmd)
	if err != nil {
		return err
	}
	if status != "" {
		return runEntitiesQueue(cmd, client, ns, status)
	}
	cands, err := client.EntityMergeCandidates(cmd.Context(), ns)
	if err != nil {
		return fmt.Errorf("entity candidates: %w", err)
	}
	if cands == nil {
		cands = []entitymerge.Candidate{}
	}
	if isJSONOutput() {
		return outputJSON(cmd.OutOrStdout(), cands)
	}
	rows := make([][]string, 0, len(cands))
	for _, c := range cands {
		rows = append(rows, []string{c.Loser, c.Winner, string(c.Method), c.LoserLabel + " / " + c.WinnerLabel})
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Merge candidates (%d)\n\n", len(cands))
	printTable(cmd.OutOrStdout(), []string{"Loser", "Winner", "Method", "Labels"}, rows)
	return nil
}

// runEntitiesQueue prints the review queue of the semantic merge.
func runEntitiesQueue(cmd *cobra.Command, client *dpkmsclient.Client, ns, status string) error {
	queue, err := client.EntityMergeQueue(cmd.Context(), ns, status)
	if err != nil {
		return fmt.Errorf("entity candidates: %w", err)
	}
	if queue == nil {
		queue = []storage.MergeCandidate{}
	}
	if isJSONOutput() {
		return outputJSON(cmd.OutOrStdout(), queue)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Review queue, %s (%d)\n\n", status, len(queue))
	printTable(cmd.OutOrStdout(), queueHeader, queueRows(queue))
	return nil
}

var queueHeader = []string{"Loser", "Winner", "Method", "Cosine", "Signals", "Verdict", "Status", "Reason"}

func queueRows(queue []storage.MergeCandidate) [][]string {
	rows := make([][]string, 0, len(queue))
	for _, c := range queue {
		cos := "-"
		if c.Cosine > 0 {
			cos = fmt.Sprintf("%.2f", c.Cosine)
		}
		rows = append(rows, []string{c.Loser, c.Winner, c.Method, cos, strings.Join(c.Signals, ","), c.Verdict, string(c.Status), c.Reason})
	}
	return rows
}

func runEntitiesDistinct(cmd *cobra.Command, args []string) error {
	dryRun := kitcli.IsDryRun(cmd)
	if err := requireYes(cmd, "entity distinct"); err != nil {
		return err
	}
	client, err := newEntityClient(cmd)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if err := client.DistinctEntities(cmd.Context(), args[0], args[1], dryRun); err != nil {
		return fmt.Errorf("entity distinct: %w", err)
	}
	if isJSONOutput() {
		return outputJSON(out, map[string]any{"a": args[0], "b": args[1], "distinct": !dryRun, "dry_run": dryRun})
	}
	if dryRun {
		fmt.Fprintf(out, "would record %s and %s as distinct (no changes made; add --yes without --dry-run to apply)\n", args[0], args[1])
		return nil
	}
	fmt.Fprintf(out, "recorded %s and %s as distinct\n", args[0], args[1])
	return nil
}

func runEntitiesMerge(cmd *cobra.Command, args []string) error {
	auto, _ := cmd.Flags().GetBool("auto")
	dryRun := kitcli.IsDryRun(cmd)
	switch {
	case auto && len(args) != 0:
		return output.UsageError("entity merge: --auto takes no entity arguments")
	case !auto && semanticFlag(cmd):
		return output.UsageError("entity merge: --semantic goes with --auto")
	case !auto && len(args) != 2:
		e := output.UsageError("entity merge: want <a> <b>, or --auto")
		e.SuggestedFix = "ctxt entity merge <loser> <winner> --yes"
		return e
	}
	if err := requireYes(cmd, "entity merge"); err != nil {
		return err
	}
	client, err := newEntityClient(cmd)
	if semanticFlag(cmd) {
		// The semantic pass embeds labels and asks a model in batches:
		// minutes on a large namespace, not the default 30 seconds.
		client, err = newDpkmsClient(cmd, entitySemanticTimeout)
	}
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if auto {
		ns, _ := cmd.Flags().GetString("namespace")
		if semanticFlag(cmd) {
			return runEntitiesMergeSemantic(cmd, client, ns, dryRun)
		}
		results, err := client.AutoMergeEntities(cmd.Context(), ns, dryRun)
		if err != nil {
			return fmt.Errorf("entity merge: %w", err)
		}
		if results == nil {
			results = []entitymerge.Outcome{}
		}
		if isJSONOutput() {
			return outputJSON(out, results)
		}
		renderMergeOutcomes(cmd, results, dryRun)
		return nil
	}
	res, err := client.MergeEntity(cmd.Context(), args[0], args[1], dryRun)
	if err != nil {
		return fmt.Errorf("entity merge: %w", err)
	}
	if isJSONOutput() {
		return outputJSON(out, res)
	}
	if dryRun {
		fmt.Fprintf(out, "would merge %s into %s (no changes made; add --yes without --dry-run to apply)\n", res.Loser, res.Winner)
		return nil
	}
	fmt.Fprintf(out, "merged %s into %s\n", res.Loser, res.Winner)
	return nil
}

// runEntitiesMergeSemantic runs the deterministic merge and the semantic
// stages and prints what each did.
func runEntitiesMergeSemantic(cmd *cobra.Command, client *dpkmsclient.Client, ns string, dryRun bool) error {
	results, rep, err := client.AutoMergeEntitiesSemantic(cmd.Context(), ns, dryRun)
	if err != nil {
		return fmt.Errorf("entity merge: %w", err)
	}
	if results == nil {
		results = []entitymerge.Outcome{}
	}
	out := cmd.OutOrStdout()
	if isJSONOutput() {
		return outputJSON(out, map[string]any{"deterministic": results, "semantic": rep})
	}
	renderMergeOutcomes(cmd, results, dryRun)
	fmt.Fprintf(out, "\nSemantic stages: %d entities, %d candidate pairs; merged %d, pending %d, distinct %d\n",
		rep.Entities, rep.Pairs, rep.Merged, rep.Pending, rep.Distinct)
	if dryRun {
		fmt.Fprintf(out, "A run would embed %d label descriptions and make %d model calls.\n", rep.Embeddings, rep.ModelCalls)
	}
	for _, n := range rep.Notes {
		fmt.Fprintf(out, "note: %s\n", n)
	}
	if len(rep.Candidates) > 0 {
		fmt.Fprintln(out)
		printTable(out, queueHeader, queueRows(rep.Candidates))
	}
	if dryRun {
		fmt.Fprintln(out, "(no changes made; add --yes without --dry-run to apply)")
	}
	return nil
}

// renderMergeOutcomes prints what the automatic merge did or would do.
func renderMergeOutcomes(cmd *cobra.Command, results []entitymerge.Outcome, dryRun bool) {
	out := cmd.OutOrStdout()
	verb := "Merged"
	if dryRun {
		verb = "Would merge"
	}
	rows := make([][]string, 0, len(results))
	merged := 0
	for _, r := range results {
		state := "pending"
		switch {
		case r.Merged:
			state, merged = "merged", merged+1
		case r.Skipped != "":
			state = "skipped: " + r.Skipped
		case r.Refused != "":
			state = "refused: " + r.Refused
		case r.Error != "":
			state = "error: " + r.Error
		case dryRun:
			state = "would merge"
		}
		rows = append(rows, []string{r.Loser, r.Winner, string(r.Method), state})
	}
	n := merged
	if dryRun {
		n = len(results)
	}
	fmt.Fprintf(out, "%s %d of %d pairs\n\n", verb, n, len(results))
	printTable(out, []string{"Loser", "Winner", "Method", "State"}, rows)
	if dryRun {
		fmt.Fprintln(out, "(no changes made; add --yes without --dry-run to apply)")
	}
}

func runEntitiesUnmerge(cmd *cobra.Command, args []string) error {
	dryRun := kitcli.IsDryRun(cmd)
	if err := requireYes(cmd, "entity unmerge"); err != nil {
		return err
	}
	client, err := newEntityClient(cmd)
	if err != nil {
		return err
	}
	res, err := client.UnmergeEntity(cmd.Context(), args[0], dryRun)
	if err != nil {
		return fmt.Errorf("entity unmerge: %w", err)
	}
	if isJSONOutput() {
		return outputJSON(cmd.OutOrStdout(), res)
	}
	if dryRun {
		fmt.Fprintf(cmd.OutOrStdout(), "would unmerge %s from %s (no changes made; add --yes without --dry-run to apply)\n", res.Loser, res.Winner)
		return nil
	}
	fmt.Fprintf(cmd.OutOrStdout(), "unmerged %s from %s\n", res.Loser, res.Winner)
	return nil
}
