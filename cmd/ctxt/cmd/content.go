package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/composition"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"hop.top/kit/go/console/output"
)

var contentCmd = &cobra.Command{
	Use:     "content <type>",
	Aliases: []string{"compose"},
	Short:   "Generate content from knowledge",
	Long: `Generate compositions such as briefs, plans, summaries, or drafts.

Compositions are rendered locally from knowledge objects read from the
dpkms instance ctxt resolves (--server, --instance, CTXT_INSTANCE,
ctxt instance use, then config): the 100 most recently created objects
the filters select (objects matching more of the listed tags come first).

--tagged takes a comma list, a repeated flag, or both; any listed tag
matches. A leading + requires a tag (+a,+b,+c needs all three; +a,b,+c
needs a and c, and b only ranks). Objects matching more of the listed
tags come first. Quote a tag that holds spaces.

Types:
  brief   - Generate executive brief
  plan    - Generate action plan
  summary - Generate summary
  draft   - Generate publish-ready draft

Examples:
  # Generate a brief with inline citations (default)
  ctxt content brief --tagged ux

  # Brief of the last 30 days: a and c required, b optional (ranks first)
  ctxt content brief --tagged +a,b,+c --since 30d

  # Several tags, any match
  ctxt content summary --tagged ux --tagged design --since 1w

  # Generate a plan with specific mentions
  ctxt content plan --mention @project.signup-redesign

  # Generate summary of objects created since a date
  ctxt content summary --since 2025-01-01

  # Generate summary across a creation-time range: 3d, 42h, 1w, 30m (minutes), 1M or 1mo (month),
  # yesterday, today, YYYY-MM-DD or RFC 3339
  ctxt content summary --since 2025-01-01 --until 2025-01-31T18:00:00Z

  # Generate draft and save to file
  ctxt content draft --tagged launch --output-file launch-plan.md

  # Export as JSON (includes structured citations)
  ctxt content brief --tagged launch --export json

  # Disable citations
  ctxt content brief --tagged launch --no-citations`,
	Args: cobra.ExactArgs(1),
	RunE: runContent,
}

func init() {
	rootCmd.AddCommand(contentCmd)
	cliconv.WithSideEffect(contentCmd, cliconv.SideEffectWrite)
	cliconv.WithExamples(contentCmd, []cliconv.Example{
		{Title: "Generate a brief from tagged knowledge", Command: "ctxt content brief --tagged ux"},
		{Title: "Brief of the last 30 days: a and c required, b ranks first", Command: "ctxt content brief --tagged +a,b,+c --since 30d"},
		{Title: "Generate a plan scoped to a mention", Command: "ctxt content plan --mention @project.signup-redesign"},
		{Title: "Write a draft to a file as JSON", Command: "ctxt content draft --tagged launch --output-file launch.md --export json"},
	})
	cliconv.WithNextSteps(contentCmd, []cliconv.NextStep{
		{When: "on success", Suggest: "ctxt show <id>", Reason: "review the generated composition"},
		{When: "if results miss context", Suggest: "ctxt find <topic>", Reason: "verify what knowledge was available"},
	})
	// "content" is not in kit's defaultIdempotency table; LLM-backed
	// generation is non-deterministic by default, so the same inputs may
	// produce different outputs across runs.
	cliconv.WithIdempotency(contentCmd, cliconv.IdempotencyNo)

	// Filter flags
	contentCmd.Flags().String("mention", "", "focus on one mention (@ns.slug or ctxt:// URI)")
	addTaggedFlag(contentCmd)
	contentCmd.Flags().String("since", "", sinceFlagUsage)
	contentCmd.Flags().String("until", "", untilFlagUsage)

	// Output flags. -o shorthand is reserved by kit/cli's --output (write
	// path), so --output-file is long-name only. A follow-up should drop
	// --output-file entirely in favor of kit's --output.
	contentCmd.Flags().String("output-file", "", "write to file")

	// Citation flags
	contentCmd.Flags().Bool("no-citations", false, "disable inline [ref:ID] citations")
	contentCmd.Flags().String("export", formatMarkdown, "output format: markdown or json")

	for _, name := range []string{"mention", "tagged", "since", "until", "output-file", "no-citations", "export"} {
		_ = viper.BindPFlag("content."+name, contentCmd.Flags().Lookup(name))
	}
}

func runContent(cmd *cobra.Command, args []string) error {
	compositionType := args[0]

	switch compositionType {
	case "brief", "plan", "summary", "draft":
	default:
		return output.UsageError(fmt.Sprintf("unknown composition type: %s (expected brief|plan|summary|draft)", compositionType))
	}

	exportFormat := viper.GetString("content.export")
	switch exportFormat {
	case formatMarkdown, formatJSON, "":
	default:
		return output.UsageError(fmt.Sprintf("unknown export format: %s (expected markdown or json)", exportFormat))
	}

	filter, err := contentFilter(cmd)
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
	if viper.GetBool("content.no-citations") || exportFormat == "" {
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

	if outputFile := viper.GetString("content.output-file"); outputFile != "" {
		if err := os.WriteFile(outputFile, []byte(out), 0600); err != nil {
			return fmt.Errorf("write file: %w", err)
		}
		fmt.Printf("Composition written to %s\n", outputFile)
		return nil
	}

	fmt.Print(out)
	return nil
}

// contentFilter selects the 100 most recently created objects the
// content flags name. --since and --until bound created_at; a malformed
// tag list or date is a usage error naming the flag.
func contentFilter(cmd *cobra.Command) (dpkmsclient.ObjectFilter, error) {
	tags, err := parseTaggedFlag(cmd)
	if err != nil {
		return dpkmsclient.ObjectFilter{}, err
	}
	f := dpkmsclient.ObjectFilter{
		Tagged:  tags,
		Mention: viper.GetString("content.mention"),
		Limit:   100,
	}
	if f.Since, f.Until, err = dateRange(viper.GetString("content.since"), viper.GetString("content.until")); err != nil {
		return dpkmsclient.ObjectFilter{}, err
	}
	return f, nil
}
