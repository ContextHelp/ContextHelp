package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// disclosureQ is the fixed prefix of the call that asks dpkms which
// model and embedder a draft would reach. It is never any part of the
// user's text.
const disclosureQ = "a"

// hostedRefusedLine is what a draft command prints to stderr when it
// sent the refusal of hosted models: built from the flag alone, it
// never claims the server has one.
const hostedRefusedLine = "hosted models not allowed for this command (pass --allow-hosted)"

// suggestDraftHelp is the draft and hosted-model part of the suggest
// subcommands' help.
const suggestDraftHelp = `A draft (--draft) is suggestions for text you are about to capture: its
content from --content-file F or --stdin, its title from --title-file F,
its page URL from --url (or --url-file F). The draft is sent to dpkms,
which reads and drops it; dpkms may send it, redacted, to the model it
suggests with.

Hosted models are refused unless --allow-hosted is given: the draft
carries no_hosted_model, so dpkms sends it to no hosted model (a local one
still runs) and answers with existing values only. With --allow-hosted
the CLI first asks dpkms which model and embedder a draft would reach,
prints them to stderr, then sends the draft. After the answer, stderr
names the model the draft was sent to.

A lookup (--q-file F, or --q - for stdin) is autocomplete for a prefix; it
asks no model.

` + urlHistoryNote

var suggestCmd = &cobra.Command{
	Use:   "suggest",
	Short: "Suggest tags or mentions for a prefix or a capture draft",
	Long: `Suggest existing tags or entity mentions for a prefix (autocomplete) or for
a capture draft, as the browser extension's capture form does
(/api/v1/suggest/tags, /api/v1/suggest/mentions).`,
}

var suggestTagsCmd = &cobra.Command{
	Use:   "tags",
	Short: "Suggest tags for a prefix or a capture draft",
	Long: `Suggest tags: existing tags starting with a prefix (GET /api/v1/suggest/tags),
or tags for a capture draft (POST /api/v1/suggest/tags), existing ones
first, then any the model proposes.

` + suggestDraftHelp + `

Examples:
  echo orb | ctxt suggest tags --q -
  ctxt suggest tags --draft --content-file draft.md --url https://example.com/post
  pbpaste | ctxt suggest tags --draft --stdin --allow-hosted`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error { return runSuggest(cmd, "tags") },
}

var suggestMentionsCmd = &cobra.Command{
	Use:   "mentions",
	Short: "Suggest entity mentions for a prefix or a capture draft",
	Long: `Suggest mentions (@namespace.name): visible entities containing a prefix
(GET /api/v1/suggest/mentions), or entities a capture draft names
(POST /api/v1/suggest/mentions), existing ones first, then any the model
proposes.

` + suggestDraftHelp + `

Examples:
  echo ada | ctxt suggest mentions --q -
  ctxt suggest mentions --draft --content-file notes.md`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error { return runSuggest(cmd, "mentions") },
}

func init() {
	rootCmd.AddCommand(suggestCmd)
	suggestCmd.AddCommand(suggestTagsCmd, suggestMentionsCmd)
	for _, c := range []*cobra.Command{suggestTagsCmd, suggestMentionsCmd} {
		f := c.Flags()
		f.String("q-file", "", "read the prefix to complete from file F (- for stdin)")
		f.String("q", "", `"-" reads the prefix from stdin; a prefix is never taken from the command line`)
		f.Int("limit", 0, fmt.Sprintf("at most N suggestions (1 to %d; default %d)", service.SuggestMaxLimit, service.SuggestDefaultLimit))
		addDraftFlags(c)
		cliconv.WithSideEffect(c, cliconv.SideEffectRead)
		cliconv.WithIdempotency(c, cliconv.IdempotencyYes)
	}
	cliconv.WithExamples(suggestTagsCmd, []cliconv.Example{
		{Title: "Complete a tag prefix", Command: "echo orb | ctxt suggest tags --q -"},
		{Title: "Tags for a draft", Command: "ctxt suggest tags --draft --content-file draft.md"},
	})
	cliconv.WithExamples(suggestMentionsCmd, []cliconv.Example{
		{Title: "Complete a mention", Command: "echo ada | ctxt suggest mentions --q -"},
		{Title: "Mentions for a draft", Command: "ctxt suggest mentions --draft --content-file notes.md"},
	})
}

// addDraftFlags registers the draft flags suggest and related share.
func addDraftFlags(c *cobra.Command) {
	f := c.Flags()
	f.Bool("draft", false, "suggest for a capture draft instead of a prefix")
	f.String("url", "", "the draft's page URL")
	f.String("url-file", "", "read the draft's page URL from file F (- for stdin)")
	f.String("title-file", "", "read the draft's title from file F (- for stdin)")
	f.String("content-file", "", "read the draft's text from file F (- for stdin)")
	f.Bool("stdin", false, "read the draft's text from stdin")
	f.Bool("allow-hosted", false, "let dpkms send the draft to a hosted (third-party) model or embedder it allows")
	inlineTextFlag(c, "title")
	inlineTextFlag(c, "content")
}

// draftFlagNames are the flags only a draft takes.
var draftFlagNames = []string{"url", "url-file", "title-file", "content-file", "stdin", "allow-hosted"}

// draftInputs reads a draft's URL, title and text.
func draftInputs(in *textInputs) (pageURL, title, content string, err error) {
	if content, err = in.either("stdin", "content-file", false); err != nil {
		return
	}
	if title, _, err = in.file("title-file", true); err != nil {
		return
	}
	pageURL, err = flagOrFile(in, "url", "url-file")
	return
}

// refuseInlineQuery refuses --q with any value but "-".
func refuseInlineQuery(cmd *cobra.Command) error {
	if f := cmd.Flags().Lookup("q"); f != nil && f.Changed && f.Value.String() != "-" {
		return output.UsageError("--q takes no text on the command line: use --q-file F, or --q - for stdin")
	}
	return nil
}

func runSuggest(cmd *cobra.Command, kind string) error {
	if err := refuseInlineText(cmd); err != nil {
		return err
	}
	if err := refuseInlineQuery(cmd); err != nil {
		return err
	}
	draft, _ := cmd.Flags().GetBool("draft")
	lookup := cmd.Flags().Changed("q") || cmd.Flags().Changed("q-file")
	switch {
	case draft && lookup:
		return output.UsageError("give a prefix (--q-file, --q -) or --draft, not both")
	case !draft && !lookup:
		if changed(cmd, draftFlagNames...) {
			return output.UsageError("draft flags need --draft")
		}
		return output.UsageError("give a prefix (--q-file F, or --q - for stdin) or --draft")
	case lookup && changed(cmd, draftFlagNames...):
		return output.UsageError("draft flags need --draft, not a prefix")
	}
	limit, _ := cmd.Flags().GetInt("limit")
	client, err := newDpkmsClient(cmd, dpkmsclient.DefaultTimeout)
	if err != nil {
		return err
	}
	in := &textInputs{cmd: cmd}
	if lookup {
		q, err := in.either("q-file", "q", true)
		if err != nil {
			return err
		}
		if q == "" {
			return output.UsageError("the prefix is empty")
		}
		res, raw, err := suggestQuery(cmd, client, kind, q, limit)
		if err != nil {
			return err
		}
		return printSuggestions(cmd, raw, res)
	}

	w := service.SuggestDraftWire{Profile: activeProfileName(cmd), Limit: limit}
	if w.URL, w.Title, w.Content, err = draftInputs(in); err != nil {
		return err
	}
	allow, _ := cmd.Flags().GetBool("allow-hosted")
	if allow {
		if err := discloseDraftReach(cmd, client); err != nil {
			return err
		}
	} else {
		w.NoHostedModel = true
	}
	var raw json.RawMessage
	if err := client.Post(cmd.Context(), "/api/v1/suggest/"+kind, w, &raw); err != nil {
		return explainNoHostedRefusal(err)
	}
	var res service.SuggestResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return fmt.Errorf("decode suggestions: %w", err)
	}
	errOut := os.Stderr
	fmt.Fprintf(errOut, "model: %s; embedding: %s; draft sent to: %s\n", res.Model, res.Embedding, sentTo(res.Model, "model"))
	if !allow {
		fmt.Fprintln(errOut, hostedRefusedLine)
	}
	return printSuggestions(cmd, raw, res)
}

// changed reports whether any of names was set.
func changed(cmd *cobra.Command, names ...string) bool {
	for _, n := range names {
		if cmd.Flags().Changed(n) {
			return true
		}
	}
	return false
}

// sentTo names where a draft went: "no <what>" or "<kind> <what>".
func sentTo(kind, what string) string {
	if kind == "" || kind == service.SuggestModelNone {
		return "no " + what
	}
	return kind + " " + what
}

// suggestQuery asks GET /suggest/<kind> for q.
func suggestQuery(cmd *cobra.Command, client *dpkmsclient.Client, kind, q string, limit int) (service.SuggestResult, json.RawMessage, error) {
	v := url.Values{"q": {q}}
	if p := activeProfileName(cmd); p != "" {
		v.Set("profile", p)
	}
	if limit != 0 {
		v.Set("limit", strconv.Itoa(limit))
	}
	var raw json.RawMessage
	var res service.SuggestResult
	if err := client.Do(cmd.Context(), dpkmsclient.Request{Method: http.MethodGet, Path: "/api/v1/suggest/" + kind, Query: v}, &raw); err != nil {
		return res, nil, err
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return res, nil, fmt.Errorf("decode suggestions: %w", err)
	}
	return res, raw, nil
}

// discloseDraftReach asks dpkms, with the fixed disclosure prefix,
// which model and embedder a draft from this caller would reach, and
// prints them to stderr before any draft is sent. It discloses; it
// refuses nothing.
func discloseDraftReach(cmd *cobra.Command, client *dpkmsclient.Client) error {
	var raw json.RawMessage
	err := client.Do(cmd.Context(), dpkmsclient.Request{
		Method: http.MethodGet, Path: "/api/v1/suggest/tags", Query: url.Values{"q": {disclosureQ}},
	}, &raw)
	if err != nil {
		return fmt.Errorf("ask which model a draft would reach: %w", err)
	}
	var res service.SuggestResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return fmt.Errorf("decode disclosure: %w", err)
	}
	fmt.Fprintf(os.Stderr, "model: %s; embedding: %s\n", res.Model, res.Embedding)
	return nil
}

// explainNoHostedRefusal turns a server's refusal of no_hosted_model as
// an unknown field (a dpkms older than the field) into a usage error
// that says what to do. Nothing is resent without the field.
func explainNoHostedRefusal(err error) error {
	var re *dpkmsclient.RemoteError
	if errors.As(err, &re) && re.StatusCode == http.StatusBadRequest && strings.Contains(re.Message, "no_hosted_model") {
		return output.UsageError("server does not accept no_hosted_model; upgrade dpkms or pass --allow-hosted")
	}
	return err
}

// printSuggestions prints the served body under a machine format, else
// the rows.
func printSuggestions(cmd *cobra.Command, raw json.RawMessage, res service.SuggestResult) error {
	out := cmd.OutOrStdout()
	if isJSONOutput() {
		return outputServed(out, raw)
	}
	if len(res.Rows) == 0 {
		fmt.Fprintln(out, "No suggestions.")
		return nil
	}
	rows := make([][]string, 0, len(res.Rows))
	for _, s := range res.Rows {
		origin := "existing"
		if !s.Existing {
			origin = "new"
		}
		rows = append(rows, []string{s.Value, origin, strconv.FormatFloat(s.Score, 'f', -1, 64), strconv.Itoa(s.Count)})
	}
	printTable(out, []string{"Value", "Origin", "Score", "Count"}, rows)
	return nil
}
