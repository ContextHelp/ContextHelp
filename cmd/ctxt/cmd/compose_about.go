package cmd

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/compose"
	"github.com/ideacrafterslabs/ctxt/internal/doclang"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
)

// composeTimeout bounds a compose request: dpkms caps a request at 10 model
// calls of 3 minutes each, and a local model writing a fat topic takes
// minutes, so the default 30 seconds of a read would cut it off.
const composeTimeout = 35 * time.Minute

// runComposeAbout asks dpkms to write a question or topic as a structured
// document and prints it: markdown by default, the whole result with
// --format json (or --export json). --dry-run prints the plan instead.
func runComposeAbout(cmd *cobra.Command, args []string, about string) error {
	if strings.TrimSpace(about) == "" {
		return output.UsageError("compose: --about needs a question or topic")
	}
	structure := ""
	if len(args) == 1 {
		structure = args[0]
		if structure == "auto" {
			structure = ""
		}
		if structure != "" && !compose.IsStructure(structure) {
			return output.UsageError(fmt.Sprintf("unknown structure: %s (expected %s)", structure, strings.Join(compose.Structures, "|")))
		}
	}
	for _, name := range []string{"mention", "no-citations"} {
		if cmd.Flags().Changed(name) {
			return output.UsageError(fmt.Sprintf("--%s only applies to compose without --about", name))
		}
	}
	lang, _ := cmd.Flags().GetString(flagLanguage)
	if lang != "" {
		if _, err := doclang.Check(lang); err != nil {
			return output.UsageError("compose: " + err.Error())
		}
	}
	budget, _ := cmd.Flags().GetFloat64("budget")
	if budget < 0 {
		return output.UsageError("compose: --budget must not be negative")
	}
	exportFormat := viper.GetString("compose.export")
	switch exportFormat {
	case formatMarkdown, formatJSON, "":
	default:
		return output.UsageError(fmt.Sprintf("unknown export format: %s (expected markdown or json)", exportFormat))
	}
	filter, err := findFilterFromCompose(cmd)
	if err != nil {
		return err
	}
	dryRun, _ := cmd.Flags().GetBool("dry-run")
	collections, _ := cmd.Flags().GetStringArray(flagCollection)
	objects, _ := cmd.Flags().GetStringArray(flagObject)
	client, err := newDpkmsClient(cmd, composeTimeout)
	if err != nil {
		return err
	}
	res, err := client.Compose(cmd.Context(), dpkmsclient.ComposeRequest{
		Query: about, Structure: structure, Language: lang, Filter: filter,
		Collections: collections, Objects: objects,
		Search: findSearchKnobs(resolveFindSearch(activeProfileName(cmd))), BudgetUSD: budget, DryRun: dryRun,
	})
	if err != nil {
		return err
	}
	printFindNotice(cmd, res.Semantic)
	printComposeNotices(cmd.ErrOrStderr(), res)
	asJSON := isJSONOutput() || exportFormat == formatJSON
	var out string
	switch {
	case asJSON:
		return writeComposeOutput(cmd, asJSON, res, "")
	case res.DryRun:
		out = composePlanText(res)
	default:
		out = res.Text
	}
	return writeComposeOutput(cmd, false, res, out)
}

// writeComposeOutput prints the result, or writes it to --output-file.
func writeComposeOutput(cmd *cobra.Command, asJSON bool, res *dpkmsclient.ComposeResponse, text string) error {
	file := viper.GetString("compose.output-file")
	if file != "" && !asJSON {
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			return fmt.Errorf("write file: %w", err)
		}
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "Composition written to %s\n", file)
		return err
	}
	if asJSON {
		return outputJSON(cmd.OutOrStdout(), res)
	}
	_, err := io.WriteString(cmd.OutOrStdout(), text)
	return err
}

// findFilterFromCompose is the seed-search filter of the compose flags:
// the tags and the creation-time range.
func findFilterFromCompose(cmd *cobra.Command) (dpkmsclient.FindFilter, error) {
	f, err := composeFilter(cmd)
	if err != nil {
		return dpkmsclient.FindFilter{}, err
	}
	return dpkmsclient.FindFilter{Tagged: f.Tagged.String(), Since: f.Since, Until: f.Until}, nil
}

// printComposeNotices says on stderr what the document does not show:
// warnings, statements left out, sections unavailable. Nothing is silent.
func printComposeNotices(w io.Writer, res *dpkmsclient.ComposeResponse) {
	if res.DryRun {
		return
	}
	for _, warn := range res.Warnings {
		switch warn {
		case compose.WarnLanguageMismatch:
			fmt.Fprintf(w, "warning: the statements may not be in %s: the model answered in another language after one retry\n", res.Language)
		case compose.WarnDropped:
			fmt.Fprintf(w, "notice: %d written statements cited no source and were dropped\n", res.Dropped)
		case compose.WarnNotWritten:
			fmt.Fprintf(w, "notice: %d statements of the set were not written (a fat topic is written by groups within the call cap); ask with --tagged or a narrower question\n", res.NotWritten)
		case compose.WarnEmptySet:
			fmt.Fprintln(w, "notice: no knowledge found for this question")
		case compose.WarnCallCap:
			fmt.Fprintln(w, "notice: the model call cap was reached")
		}
	}
	if len(res.Unavailable) > 0 {
		fmt.Fprintf(w, "notice: sections unavailable (the model failed): %s\n", strings.Join(res.Unavailable, ", "))
	}
	if res.Withheld > 0 {
		fmt.Fprintf(w, "notice: %d statements were not sent to the hosted model (their passages are classed)\n", res.Withheld)
	}
}

// composePlanText is the human text of a dry run.
func composePlanText(res *dpkmsclient.ComposeResponse) string {
	p := res.Plan
	var b strings.Builder
	b.WriteString("Dry run: no model was called.\n")
	basis := p.Selection.Basis
	if p.Selection.Detail != "" {
		basis += ": " + p.Selection.Detail
	}
	fmt.Fprintf(&b, "Structure:   %s (%s)\n", p.Selection.Structure, basis)
	fmt.Fprintf(&b, "Language:    %s\n", p.Language)
	if len(p.Entities) > 0 {
		fmt.Fprintf(&b, "Entities:    %s\n", strings.Join(p.Entities, ", "))
	}
	fmt.Fprintf(&b, "Statements:  %d (threads: %d)\n", p.Statements, p.Threads)
	mode := "one call"
	if p.Hierarchical {
		mode = fmt.Sprintf("by groups (%s), then a lead", strings.Join(p.Groups, ", "))
	}
	fmt.Fprintf(&b, "Calls:       %d, %s\n", p.Calls, mode)
	fmt.Fprintf(&b, "Input:       about %d tokens\n", p.InputTokens)
	if res.Model != nil {
		where := "hosted"
		if res.Model.Local {
			where = "local"
		}
		fmt.Fprintf(&b, "Model:       %s (%s)\n", res.Model.Name, where)
	} else {
		b.WriteString("Model:       none\n")
	}
	switch {
	case res.CostKnown:
		fmt.Fprintf(&b, "Cost:        $%.4f estimated\n", res.CostUSD)
	default:
		b.WriteString("Cost:        unknown\n")
	}
	if res.Withheld > 0 {
		fmt.Fprintf(&b, "Withheld:    %d statements (classed passages are never sent to a hosted model)\n", res.Withheld)
	}
	if res.Refusal != "" {
		fmt.Fprintf(&b, "Refused:     %s\n", res.Refusal)
	}
	return b.String()
}
