package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
	"github.com/ideacrafterslabs/ctxt/internal/doclang"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
)

// find --consolidate flag names.
const (
	flagConsolidate = "consolidate"
	flagLanguage    = "language"
	flagCursor      = "cursor"
	flagTranslate   = "translate"
	flagPages       = "pages"
	flagCollection  = "collection"
	flagObject      = "object"
)

// consolidateRefineFlags only mean something alongside --consolidate.
var consolidateRefineFlags = []string{flagLanguage, flagCursor, flagTranslate, flagPages, flagCollection, flagObject}

// defaultConsolidatePages is how many pages of a knowledge set the command
// reads by default: 5 pages of up to 60 statements.
const defaultConsolidatePages = 5

// consolidateConflictFlags select a result shape or search mode the
// knowledge set cannot carry.
var consolidateConflictFlags = []string{flagGraph, "fts", "semantic", "hybrid", "explain", "facets"}

// registerFindConsolidateFlags adds the --consolidate flag family to find.
func registerFindConsolidateFlags(cmd *cobra.Command) {
	f := cmd.Flags()
	f.Bool(flagConsolidate, false, "return the consolidated knowledge set: the statements every related object makes, "+
		"in every language, duplicates merged, conflicts kept whole, each with its verbatim quote")
	f.String(flagLanguage, "", "output language of entity labels and fixed words ("+supportedLanguages()+"; default: the instance's; with --consolidate)")
	f.String(flagCursor, "", "continue an earlier consolidated set with its next value (with --consolidate)")
	f.Int(flagPages, defaultConsolidatePages, "how many pages of the set to read, following next; 1 reads one (with --consolidate)")
	f.Bool(flagTranslate, false, "ask for each statement in the output language; says so when no writer is available (with --consolidate)")
	f.StringArray(flagCollection, nil, "scope consolidation strictly to a collection by name or ID (repeatable; with --consolidate)")
	f.StringArray(flagObject, nil, "scope consolidation strictly to an object ID (repeatable; with --consolidate)")
}

func supportedLanguages() string {
	out := ""
	for i, c := range doclang.Codes() {
		if i > 0 {
			out += " "
		}
		out += c
	}
	return out
}

// findConsolidateEnabled reports whether --consolidate is set, refusing
// the flags it cannot be combined with and the ones that need it.
func findConsolidateEnabled(cmd *cobra.Command) (bool, error) {
	f := cmd.Flags()
	on, _ := f.GetBool(flagConsolidate)
	if !on {
		for _, name := range consolidateRefineFlags {
			if f.Changed(name) {
				return false, output.UsageError(fmt.Sprintf("--%s has no effect without --%s", name, flagConsolidate))
			}
		}
		return false, nil
	}
	for _, name := range consolidateConflictFlags {
		if f.Changed(name) {
			if b, err := f.GetBool(name); err == nil && b {
				return true, output.UsageError(fmt.Sprintf("--%s cannot be combined with --%s: a knowledge set is built from claims, not from one search mode", flagConsolidate, name))
			}
		}
	}
	return true, nil
}

// runFindConsolidate asks dpkms for the knowledge set of query and prints
// it: text by default, the set itself with --format json.
func runFindConsolidate(cmd *cobra.Command, query string) error {
	if lang, _ := cmd.Flags().GetString(flagLanguage); lang != "" {
		if _, err := doclang.Check(lang); err != nil {
			return output.UsageError("find: " + err.Error())
		}
	}
	filter, err := findFilter(cmd)
	if err != nil {
		return err
	}
	client, err := newDpkmsClient(cmd, dpkmsclient.DefaultTimeout)
	if err != nil {
		return err
	}
	req := dpkmsclient.ConsolidateRequest{
		Query:  query,
		Filter: filter,
		Search: findSearchKnobs(resolveFindSearch(activeProfileName(cmd))),
	}
	req.Language, _ = cmd.Flags().GetString(flagLanguage)
	req.Cursor, _ = cmd.Flags().GetString(flagCursor)
	req.Translate, _ = cmd.Flags().GetBool(flagTranslate)
	req.Collections, _ = cmd.Flags().GetStringArray(flagCollection)
	req.Objects, _ = cmd.Flags().GetStringArray(flagObject)
	if cmd.Flags().Changed("limit") {
		req.Limit = viper.GetInt("find.limit")
	}
	pages, _ := cmd.Flags().GetInt(flagPages)
	if pages < 1 {
		return output.UsageError("find: --pages must be at least 1")
	}
	var got []*consolidate.KnowledgeSet
	var res *dpkmsclient.ConsolidateResponse
	for len(got) < pages {
		page, err := client.Consolidate(cmd.Context(), req)
		if err != nil {
			return err
		}
		if res == nil {
			res = page
		}
		got = append(got, &page.KnowledgeSet)
		if page.Next == "" {
			break
		}
		req.Cursor = page.Next
	}
	merged := consolidate.Merge(got)
	res.KnowledgeSet = *merged
	printFindNotice(cmd, res.Semantic)
	if res.Translation != nil && res.Translation.Status != consolidate.TranslationOK {
		fmt.Fprintf(cmd.ErrOrStderr(), "notice: %s\n", res.Translation.Notice)
	}
	if isJSONOutput() {
		return outputJSON(cmd.OutOrStdout(), res)
	}
	_, err = fmt.Fprint(cmd.OutOrStdout(), consolidate.Render(&res.KnowledgeSet))
	return err
}
