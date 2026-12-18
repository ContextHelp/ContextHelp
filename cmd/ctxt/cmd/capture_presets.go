package cmd

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/urlfilter"
)

var capturePresetsCmd = &cobra.Command{
	Use:   "presets",
	Short: "List the URL hygiene levels and the categories they refuse",
	Long: `List the URL hygiene presets that "ctxt capture tabs", "ctxt capture
history" and the ambient browser-history source apply before a URL
leaves this machine: each level, the shipped categories it enables, and
the number of rules in each category (all rules with --format json).

  off      nothing beyond the builtin rules
  minimal  auth, checkout, finance
  default  minimal + webmail, calendar (the shipped level)
  strict   default + admin_consoles, and refuses a URL whose query
           carries a credential key (token, key, code, session)

The level comes from capture.url_filter.hygiene.preset; single
categories turn on or off under capture.url_filter.hygiene.categories.
Settings that lower protection count only from your own config, never
from a project file. The last line names the level in effect globally.
The lists ship with ctxt; nothing is fetched.`,
	Args: cobra.NoArgs,
	RunE: runCapturePresets,
}

func init() {
	captureCmd.AddCommand(capturePresetsCmd)
	cliconv.WithSideEffect(capturePresetsCmd, cliconv.SideEffectRead)
	cliconv.WithIdempotency(capturePresetsCmd, cliconv.IdempotencyYes)
	cliconv.WithExamples(capturePresetsCmd, []cliconv.Example{
		{Title: "List levels and categories", Command: "ctxt capture presets"},
		{Title: "Every rule, as JSON", Command: "ctxt capture presets --format json"},
	})
	cliconv.WithNextSteps(capturePresetsCmd, []cliconv.NextStep{
		{When: "to see which tabs a level refuses", Suggest: "ctxt capture tabs --dry-run", Reason: "each refused tab names its preset"},
	})
}

// presetsReport is capture presets' structured result.
type presetsReport struct {
	Levels     []presetLevel    `json:"levels"`
	Categories []presetCategory `json:"categories"`
	// CredentialQueryKeys are the query keys the strict level refuses.
	CredentialQueryKeys []string    `json:"credential_query_keys"`
	Effective           presetLevel `json:"effective"`
}

type presetLevel struct {
	Level              string   `json:"level"`
	Categories         []string `json:"categories"`
	CredentialQueryKey bool     `json:"credential_query_key"`
}

type presetCategory struct {
	Name  string   `json:"name"`
	Level string   `json:"level"`
	Rules []string `json:"rules"`
}

func runCapturePresets(cmd *cobra.Command, _ []string) error {
	report := presetsReport{CredentialQueryKeys: urlfilter.CredentialQueryKeys()}
	for _, lvl := range urlfilter.Levels() {
		report.Levels = append(report.Levels, levelEntry(lvl, urlfilter.LevelCategories(lvl)))
	}
	for _, name := range urlfilter.Categories() {
		report.Categories = append(report.Categories, presetCategory{
			Name: name, Level: urlfilter.CategoryLevel(name), Rules: urlfilter.CategoryRules(name),
		})
	}
	report.Effective = effectiveHygiene(captureURLFilter(func(msg string) {
		fmt.Fprintln(cmd.ErrOrStderr(), "warning: "+msg)
	}).Hygiene)
	return renderPresetsReport(cmd.OutOrStdout(), report)
}

func levelEntry(lvl string, cats []string) presetLevel {
	if cats == nil {
		cats = []string{}
	}
	return presetLevel{Level: lvl, Categories: cats, CredentialQueryKey: urlfilter.LevelChecksCredentialKeys(lvl)}
}

// effectiveHygiene is the global hygiene in effect.
func effectiveHygiene(h urlfilter.Hygiene) presetLevel {
	return levelEntry(h.Resolved())
}

func renderPresetsReport(w io.Writer, r presetsReport) error {
	if isJSONOutput() {
		return outputJSON(w, r)
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "LEVEL\tCATEGORIES")
	for _, l := range r.Levels {
		fmt.Fprintf(tw, "%s\t%s\n", l.Level, levelSummary(l))
	}
	fmt.Fprintln(tw, "\t")
	fmt.Fprintln(tw, "CATEGORY\tFROM LEVEL\tRULES")
	for _, c := range r.Categories {
		fmt.Fprintf(tw, "%s\t%s\t%d\n", c.Name, c.Level, len(c.Rules))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "\nin effect: %s (%s)\n", r.Effective.Level, levelSummary(r.Effective))
	return err
}

func levelSummary(l presetLevel) string {
	parts := append([]string(nil), l.Categories...)
	if l.CredentialQueryKey {
		parts = append(parts, string(urlfilter.ReasonCredentialQueryKey))
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}
