package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

var tagsCmd = &cobra.Command{
	Use:   "tags",
	Short: "List the tags in use, with how many objects carry each",
	Long: `List the tag labels in use (GET /api/v1/tags) with the number of
active objects carrying each, most objects first, then by label. A
restricted principal's counts cover only the objects it may see.

--prefix keeps the labels starting with it, ignoring case; --prefix-file F
reads it from a file (- for stdin). --limit is 1 to 100 (the server's
default is 20). --format json prints the served body.

Examples:
  ctxt tags
  ctxt tags --prefix lang: --limit 50
  ctxt tags --format json`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) > 0 {
			return output.UsageError("ctxt tags takes no arguments; pass a prefix with --prefix")
		}
		return nil
	},
	RunE: runTags,
}

var historyCmd = &cobra.Command{
	Use:   "history",
	Short: "List or clear the searches recorded on the instance",
	Long: `The searches recorded on the dpkms instance (/api/v1/search-history).
The owner lists and clears every principal's searches; any other
principal only the ones it ran.

  list    the searches, newest first
  clear   remove recorded searches (destructive): every principal's
          for the owner, the caller's alone for anyone else`,
}

var historyListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the recorded searches, newest first",
	Long: `List the searches recorded on the instance (GET /api/v1/search-history),
newest first: the query, the profile it ran under, the strategies used,
how many results it found and when. A principal other than the owner
gets its own searches only.

--profile-id keeps one profile's searches. --limit (default 50) and
--offset page through them. --format json prints the served body.

Examples:
  ctxt history list
  ctxt history list --profile-id work --limit 10`,
	Args: cobra.NoArgs,
	RunE: runHistoryList,
}

var historyClearCmd = &cobra.Command{
	Use:   "clear",
	Short: "Remove recorded searches",
	Long: `Remove recorded searches on the instance (DELETE /api/v1/search-history):
one profile's with --profile-id, otherwise all of them, those recorded
with no profile included. The owner's clear removes every principal's
searches; a principal other than the owner clears only the ones it ran.
The caller needs the delete:searches scope.

Destructive. Requires --confirm-token: run it once without and the
refusal prints the token.

Examples:
  ctxt history clear --confirm-token=<token>
  ctxt history clear --profile-id work --confirm-token=<token>`,
	Args: cobra.NoArgs,
	RunE: runHistoryClear,
}

func init() {
	rootCmd.AddCommand(tagsCmd)
	rootCmd.AddCommand(historyCmd)
	historyCmd.AddCommand(historyListCmd)
	historyCmd.AddCommand(historyClearCmd)

	tf := tagsCmd.Flags()
	tf.String("prefix", "", "only labels starting with this, ignoring case")
	tf.String("prefix-file", "", "read the prefix from file F (- for stdin)")
	tf.Int("limit", 0, "labels to list, 1 to 100 (server default 20)")

	lf := historyListCmd.Flags()
	lf.String("profile-id", "", "only the searches run under this profile")
	lf.Int("limit", 0, "searches to list (server default 50)")
	lf.Int("offset", 0, "skip this many searches first")

	historyClearCmd.Flags().String("profile-id", "", "clear only the searches run under this profile")

	for _, c := range []*cobra.Command{tagsCmd, historyListCmd} {
		cliconv.WithSideEffect(c, cliconv.SideEffectRead)
		cliconv.WithIdempotency(c, cliconv.IdempotencyYes)
	}
	cliconv.WithSideEffect(historyClearCmd, cliconv.SideEffectDestructive)
	cliconv.WithDestructiveToken(historyClearCmd)
	cliconv.WithIdempotency(historyClearCmd, cliconv.IdempotencyYes)

	cliconv.WithExamples(tagsCmd, []cliconv.Example{
		{Title: "List the tags in use", Command: "ctxt tags"},
		{Title: "Tags starting with a prefix", Command: "ctxt tags --prefix lang:"},
	})
	cliconv.WithExamples(historyListCmd, []cliconv.Example{
		{Title: "List the recent searches", Command: "ctxt history list"},
	})
	cliconv.WithExamples(historyClearCmd, []cliconv.Example{
		{Title: "Clear one profile's searches", Command: "ctxt history clear --profile-id work --confirm-token=<token>"},
	})
	cliconv.WithNextSteps(historyClearCmd, []cliconv.NextStep{
		{When: "after clear", Suggest: "ctxt history list", Reason: "confirm the history is empty"},
	})
}

// tagsPage is the body GET /tags serves.
type tagsPage struct {
	Data []storage.TagCount `json:"data"`
}

func runTags(cmd *cobra.Command, _ []string) error {
	in := &textInputs{cmd: cmd}
	prefix, err := flagOrFile(in, "prefix", "prefix-file")
	if err != nil {
		return err
	}
	q := url.Values{}
	if cmd.Flags().Changed("prefix") || cmd.Flags().Changed("prefix-file") {
		// Sent as given: the server refuses an empty prefix by name.
		q.Set("prefix", prefix)
	}
	if cmd.Flags().Changed("limit") {
		limit, _ := cmd.Flags().GetInt("limit")
		q.Set("limit", strconv.Itoa(limit))
	}
	client, err := newDpkmsClient(cmd, dpkmsclient.DefaultTimeout)
	if err != nil {
		return err
	}
	var raw json.RawMessage
	if err := client.Get(cmdContext(cmd), "/api/v1/tags", q, &raw); err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if isJSONOutput() {
		return outputServed(out, raw)
	}
	var page tagsPage
	if err := json.Unmarshal(raw, &page); err != nil {
		return fmt.Errorf("decode tags: %w", err)
	}
	if len(page.Data) == 0 {
		fmt.Fprintln(out, "No tags.")
		return nil
	}
	rows := make([][]string, 0, len(page.Data))
	for _, tc := range page.Data {
		rows = append(rows, []string{tc.Label, strconv.Itoa(tc.Count)})
	}
	printTable(out, []string{"Label", "Count"}, rows)
	return nil
}

// historyPage is the body GET /search-history serves.
type historyPage struct {
	Data []storage.SearchHistoryEntry `json:"data"`
}

func runHistoryList(cmd *cobra.Command, _ []string) error {
	q := url.Values{}
	if v, _ := cmd.Flags().GetString("profile-id"); v != "" {
		q.Set("profile_id", v)
	}
	if cmd.Flags().Changed("limit") {
		limit, _ := cmd.Flags().GetInt("limit")
		if limit < 1 {
			return output.UsageError("--limit must be at least 1")
		}
		q.Set("limit", strconv.Itoa(limit))
	}
	if cmd.Flags().Changed("offset") {
		offset, _ := cmd.Flags().GetInt("offset")
		if offset < 0 {
			return output.UsageError("--offset must be 0 or more")
		}
		q.Set("offset", strconv.Itoa(offset))
	}
	client, err := newDpkmsClient(cmd, dpkmsclient.DefaultTimeout)
	if err != nil {
		return err
	}
	var raw json.RawMessage
	if err := client.Get(cmdContext(cmd), "/api/v1/search-history", q, &raw); err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if isJSONOutput() {
		return outputServed(out, raw)
	}
	var page historyPage
	if err := json.Unmarshal(raw, &page); err != nil {
		return fmt.Errorf("decode search history: %w", err)
	}
	printHistory(out, page.Data)
	return nil
}

// printHistory renders searches as a table, newest first as served.
func printHistory(w io.Writer, entries []storage.SearchHistoryEntry) {
	if len(entries) == 0 {
		fmt.Fprintln(w, "No search history.")
		return
	}
	rows := make([][]string, 0, len(entries))
	for _, e := range entries {
		rows = append(rows, []string{
			truncate(oneLine(e.Query), 60), e.ProfileID, e.StrategiesUsed,
			strconv.Itoa(e.ResultCount), e.SearchedAt.UTC().Format(time.RFC3339),
		})
	}
	printTable(w, []string{"Query", "Profile", "Strategies", "Results", "Searched"}, rows)
}

func runHistoryClear(cmd *cobra.Command, _ []string) error {
	profile, _ := cmd.Flags().GetString("profile-id")
	q := url.Values{}
	if profile != "" {
		q.Set("profile_id", profile)
	}
	client, err := newDpkmsClient(cmd, dpkmsclient.DefaultTimeout)
	if err != nil {
		return err
	}
	if err := client.Do(cmdContext(cmd), dpkmsclient.Request{Method: http.MethodDelete, Path: "/api/v1/search-history", Query: q}, nil); err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if isJSONOutput() {
		res := map[string]any{"cleared": true}
		if profile != "" {
			res["profile_id"] = profile
		}
		return outputJSON(out, res)
	}
	fmt.Fprintln(out, clearedText(profile, callerIsOwner(cmd, client)))
	return nil
}

// ownerAnswer is what whoami told about the caller: the instance owner,
// another principal, or unknown when the key cannot ask.
type ownerAnswer int

const (
	ownerUnknown ownerAnswer = iota
	ownerYes
	ownerNo
)

// callerIsOwner asks GET /whoami whether the key acts for the instance
// owner, whose clear removes every principal's searches. whoami needs
// read:system, which a key narrowed to delete:searches lacks; any
// failure answers ownerUnknown rather than failing a clear already done.
func callerIsOwner(cmd *cobra.Command, client *dpkmsclient.Client) ownerAnswer {
	var who whoamiReply
	if err := client.Get(cmdContext(cmd), "/api/v1/whoami", nil, &who); err != nil || who.Principal == "" {
		return ownerUnknown
	}
	if who.Principal == storage.OwnerPrincipal {
		return ownerYes
	}
	return ownerNo
}

// clearedText says whose searches a clear removed.
func clearedText(profile string, owner ownerAnswer) string {
	switch owner {
	case ownerYes:
		if profile != "" {
			return "Cleared every principal's recorded searches under profile " + profile + " on this instance."
		}
		return "Cleared all recorded searches on this instance, every principal's."
	case ownerNo:
		if profile != "" {
			return "Cleared your own recorded searches under profile " + profile + "."
		}
		return "Cleared your own recorded searches."
	}
	what := "Cleared the recorded searches"
	if profile != "" {
		what += " under profile " + profile
	}
	return what + ": every principal's if this key acts for the owner, its own otherwise."
}
