package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/compose"
	"github.com/ideacrafterslabs/ctxt/internal/composition"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"hop.top/kit/go/console/output"
)

var composeCmd = &cobra.Command{
	Use:   "compose [<type>]",
	Short: "Generate compositions from knowledge",
	Long: `Write what the knowledge says about a question or topic (--about), or
generate a brief, plan, summary or draft from the most recent objects.

With --about, dpkms writes the topic as one of eight structures in the
instance's language (--language overrides): the statements of every related
object in every language, written by the instance's language model, each
credited to its original passage quoted verbatim in the language it was
written in ([ref:object#claim]). Sources that disagree are shown with both
sides and never resolved. The structure is chosen from the question when
none is named (the words of any supported language, then the shape of what
was found; no model decides).

  answer      the answer first, then the evidence behind it (a fact lookup)
  brief       a lead, then sections by aspect, no fact twice
  timeline    dated entries in strict chronology, oldest first
  changes     what changed: the earlier value, the new one, when and from which source
  comparison  subjects side by side, aspect by aspect, then what differs
  faq         questions and their answers
  decisions   what was decided, by date, with the rationale
  conflicts   every contradiction with both sides, every open question

--dry-run prints the plan (structure and why, entities, statements, model
calls, estimated input tokens, model and cost) without calling a model.
A hosted model needs a known price and stays within --budget (default
knowledge.compose.budget_usd, 0.25); the owner's instance refuses a hosted
writer for a shared viewer unless knowledge.compose.allow_hosted_for_shared
is set, and passages of classed objects are never sent to one. --tagged,
--since and --until narrow the search that seeds the set; --format json
prints the whole result, with each statement's evidence and offsets.

Without --about, compositions are rendered locally from the 100 most
recently created objects the filters select (objects matching more of the
listed tags come first), read from the dpkms instance ctxt resolves
(--server, --instance, CTXT_INSTANCE, ctxt instance use, then config).

--tagged takes a comma list, a repeated flag, or both; any listed tag
matches. A leading + requires a tag (+a,+b,+c needs all three; +a,b,+c
needs a and c, and b only ranks). Objects matching more of the listed
tags come first. Quote a tag that holds spaces.

Types without --about:
  brief   - Generate executive brief
  plan    - Generate action plan
  summary - Generate summary
  draft   - Generate publish-ready draft

Examples:
  # Answer a question, with sources (structure chosen from the question)
  ctxt compose --about "How tall is the Eiffel Tower?"

  # A timeline in French, whatever the instance's language
  ctxt compose timeline --about "Notre-Dame de Paris" --language fr

  # What would it do, and what would it cost?
  ctxt compose conflicts --about "Louvre visitor figures" --dry-run

  # Generate a brief with inline citations (default)
  ctxt compose brief --tagged ux

  # Brief of the last 30 days: a and c required, b optional (ranks first)
  ctxt compose brief --tagged +a,b,+c --since 30d

  # Several tags, any match
  ctxt compose summary --tagged ux --tagged design --since 1w

  # Generate a plan with specific mentions
  ctxt compose plan --mention @project.signup-redesign

  # Generate summary of objects created since a date
  ctxt compose summary --since 2025-01-01

  # Generate summary across a creation-time range: 3d, 42h, 1w, 30m (minutes), 1M or 1mo (month),
  # yesterday, today, YYYY-MM-DD or RFC 3339
  ctxt compose summary --since 2025-01-01 --until 2025-01-31T18:00:00Z

  # Generate draft and save to file
  ctxt compose draft --tagged launch --output-file launch-plan.md

  # Export as JSON (includes structured citations)
  ctxt compose brief --tagged launch --export json

  # Disable citations
  ctxt compose brief --tagged launch --no-citations`,
	Args: cobra.MaximumNArgs(1),
	RunE: runCompose,
}

func init() {
	rootCmd.AddCommand(composeCmd)
	cliconv.WithSideEffect(composeCmd, cliconv.SideEffectWrite)
	cliconv.WithExamples(composeCmd, []cliconv.Example{
		{Title: "Write a topic as a structured document with sources", Command: `ctxt compose brief --about "Mont-Saint-Michel"`},
		{Title: "Plan a composition without calling a model", Command: `ctxt compose timeline --about "Notre-Dame de Paris" --dry-run`},
		{Title: "Generate a brief from tagged knowledge", Command: "ctxt compose brief --tagged ux"},
		{Title: "Brief of the last 30 days: a and c required, b ranks first", Command: "ctxt compose brief --tagged +a,b,+c --since 30d"},
		{Title: "Generate a plan scoped to a mention", Command: "ctxt compose plan --mention @project.signup-redesign"},
		{Title: "Write a draft to a file as JSON", Command: "ctxt compose draft --tagged launch --output-file launch.md --export json"},
	})
	cliconv.WithNextSteps(composeCmd, []cliconv.NextStep{
		{When: "on success", Suggest: "ctxt show <id>", Reason: "review the generated composition"},
		{When: "if results miss context", Suggest: "ctxt find <topic>", Reason: "verify what knowledge was available"},
	})
	// "compose" is not in kit's defaultIdempotency table; LLM-backed
	// generation is non-deterministic by default, so the same inputs may
	// produce different outputs across runs.
	cliconv.WithIdempotency(composeCmd, cliconv.IdempotencyNo)

	// --about mode
	composeCmd.Flags().String("about", "", "write this question or topic as a structured document (see the structures below)")
	composeCmd.Flags().String(flagLanguage, "", "output language ("+supportedLanguages()+"; default: the instance's; with --about)")
	composeCmd.Flags().Float64("budget", 0, "most to spend at a hosted model, in USD (0: knowledge.compose.budget_usd; with --about)")
	composeCmd.Flags().StringArray(flagCollection, nil, "scope composition strictly to a collection by name or ID (repeatable; with --about)")
	composeCmd.Flags().StringArray(flagObject, nil, "scope composition strictly to an object ID (repeatable; with --about)")

	// Filter flags
	composeCmd.Flags().String("mention", "", "focus on one mention (@ns.slug or ctxt:// URI)")
	addTaggedFlag(composeCmd)
	composeCmd.Flags().String("since", "", sinceFlagUsage)
	composeCmd.Flags().String("until", "", untilFlagUsage)

	// Output flags. -o shorthand is reserved by kit/cli's --output (write
	// path), so --output-file is long-name only. A follow-up should drop
	// --output-file entirely in favor of kit's --output.
	composeCmd.Flags().String("output-file", "", "write to file")

	// Citation flags
	composeCmd.Flags().Bool("no-citations", false, "disable inline [ref:ID] citations")
	composeCmd.Flags().String("export", formatMarkdown, "output format: markdown or json")

	for _, name := range []string{"mention", "tagged", "since", "until", "output-file", "no-citations", "export"} {
		_ = viper.BindPFlag("compose."+name, composeCmd.Flags().Lookup(name))
	}
}

func runCompose(cmd *cobra.Command, args []string) error {
	if about, _ := cmd.Flags().GetString("about"); about != "" || cmd.Flags().Changed("about") {
		return runComposeAbout(cmd, args, about)
	}
	for _, name := range []string{flagLanguage, "budget", flagCollection, flagObject} {
		if cmd.Flags().Changed(name) {
			return output.UsageError(fmt.Sprintf("--%s has no effect without --about", name))
		}
	}
	if len(args) != 1 {
		return output.UsageError("compose needs a type (brief|plan|summary|draft), or --about <question> to write a structured document")
	}
	compositionType := args[0]

	switch compositionType {
	case "brief", "plan", "summary", "draft":
	default:
		if compose.IsStructure(compositionType) {
			return output.UsageError(fmt.Sprintf("compose %s needs --about <question>", compositionType))
		}
		return output.UsageError(fmt.Sprintf("unknown composition type: %s (expected brief|plan|summary|draft)", compositionType))
	}

	exportFormat := viper.GetString("compose.export")
	switch exportFormat {
	case formatMarkdown, formatJSON, "":
	default:
		return output.UsageError(fmt.Sprintf("unknown export format: %s (expected markdown or json)", exportFormat))
	}

	filter, err := composeFilter(cmd)
	if err != nil {
		return err
	}

	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	client, err := newDpkmsClient(cmd, dpkmsclient.DefaultTimeout)
	if err != nil {
		return err
	}
	objects, _, err := client.ListObjects(ctx, filter)
	if err != nil {
		return err
	}

	if len(objects) == 0 {
		fmt.Println("No matching objects found for composition.")
		return nil
	}

	var out string
	if viper.GetBool("compose.no-citations") || exportFormat == "" {
		// Plain composition without citation markers.
		out = composition.Compose(objects, compositionType)
	} else {
		// Citation-enriched composition (default path).
		result := composition.WithCitations(objects, compositionType)
		if exportFormat == formatJSON {
			b, err := json.MarshalIndent(result, "", "  ")
			if err != nil {
				return fmt.Errorf("marshal: %w", err)
			}
			out = string(b)
		} else {
			out = result.Content
		}
	}

	if outputFile := viper.GetString("compose.output-file"); outputFile != "" {
		if err := os.WriteFile(outputFile, []byte(out), 0600); err != nil {
			return fmt.Errorf("write file: %w", err)
		}
		fmt.Printf("Composition written to %s\n", outputFile)
		return nil
	}

	fmt.Print(out)
	return nil
}

// composeFilter selects the 100 most recently created objects the
// compose flags name. --since and --until bound created_at; a malformed
// tag list or date is a usage error naming the flag.
func composeFilter(cmd *cobra.Command) (dpkmsclient.ObjectFilter, error) {
	tags, err := parseTaggedFlag(cmd)
	if err != nil {
		return dpkmsclient.ObjectFilter{}, err
	}
	f := dpkmsclient.ObjectFilter{
		Tagged:  tags,
		Mention: viper.GetString("compose.mention"),
		Limit:   100,
	}
	if f.Since, f.Until, err = dateRange(viper.GetString("compose.since"), viper.GetString("compose.until")); err != nil {
		return dpkmsclient.ObjectFilter{}, err
	}
	return f, nil
}
