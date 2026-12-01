package cmd

import (
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/mentions"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
)

const (
	hintFlagUsage    = "tag hints for the captured object; repeatable; tags are separated by commas or spaces, a leading # is optional, case is kept, and a tag differing only in case from an earlier one is not added (e.g. --hint ux,research or --hint \"#ui #inspiration\")"
	mentionFlagUsage = "mentions to attach as @namespace.slug; repeatable, comma- or space-separated (e.g. --mention @client.acme,@project.foo)"
)

// parseHintList resolves --hint values by the tag rule the server
// applies too (taglabel.Parse), so the server
// reading what the CLI sends (typed forms) gets the same tags. A refused tag
// fails the command before anything is sent, with the server's message.
func parseHintList(vals []string) ([]string, error) {
	tags, err := taglabel.Parse(vals)
	if err != nil {
		return nil, output.UsageError("--hint: " + err.Error())
	}
	return typedForms(tags), nil
}

// typedForms is tags as the CLI sends them: each in typed form
// (taglabel.Typed), which the server's rule reads back as the same tag.
func typedForms(tags []string) []string {
	for i, t := range tags {
		tags[i] = taglabel.Typed(t)
	}
	return tags
}

// splitListTokens splits every value on commas and whitespace, dropping
// empties. Repeats, commas and spaces mix freely.
func splitListTokens(vals []string) []string {
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		out = append(out, strings.FieldsFunc(v, func(r rune) bool {
			return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
		})...)
	}
	return out
}

// parseMentionList normalises --mention values and refuses any token
// that is not a valid @namespace.slug (or ctxt:// URI): nothing
// malformed is ever sent.
func parseMentionList(vals []string) ([]string, error) {
	toks := splitListTokens(vals)
	for _, t := range toks {
		if mentions.IsToken(t) {
			continue
		}
		if strings.HasPrefix(t, "ctxt://") {
			if _, ok := mentions.Parse(t); ok {
				continue
			}
		}
		e := output.UsageError("invalid --mention " + quoteToken(t) + ": want @namespace.slug")
		e.SuggestedFix = "separate mentions with commas or spaces, e.g. --mention @client.acme,@project.foo"
		return nil, e
	}
	return toks, nil
}

func quoteToken(t string) string { return "\"" + t + "\"" }

// listFlag reads a list flag set with StringArray. A flag that was not
// passed falls back to viperKey (config file) when non-empty.
func listFlag(cmd *cobra.Command, name, viperKey string) []string {
	if f := cmd.Flags().Lookup(name); f != nil && f.Changed {
		v, _ := cmd.Flags().GetStringArray(name)
		return v
	}
	if viperKey != "" {
		return viper.GetStringSlice(viperKey)
	}
	return nil
}
