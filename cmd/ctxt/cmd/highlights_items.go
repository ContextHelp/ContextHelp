package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/service"
)

var captureHighlightsCmd = &cobra.Command{
	Use:   "highlights [url]",
	Short: "List the highlights captured on a web page",
	Long: `List the selections captured from a page with a text-quote anchor
(GET /api/v1/captures), oldest first, as the browser extension repaints
them. The owner also gets each highlight's note, stance, stance history
and colour, and the page's set note (the one note on all its
highlights; ctxt edit --page sets it); anyone else gets the highlights
its shares show, without them.

One page holds at most 500 highlights; "Next cursor" names the next
page for --cursor, and --all reads every page. --format json prints the
served body (with --all, every page's rows in one body).

` + urlHistoryNote + `

Examples:
  ctxt capture highlights https://example.com/post
  ctxt capture highlights --url-file url.txt --format json
  ctxt capture highlights https://example.com/post --all`,
	Args: cobra.MaximumNArgs(1),
	RunE: runCaptureHighlights,
}

var itemsCmd = &cobra.Command{
	Use:   "items <list-id>",
	Short: "List the items captured into a list",
	Long: `List the items of a list object (GET /api/v1/lists/{id}/items): the
objects item captures linked into it, oldest first, with the source each
was captured under. --source keeps only the item stored under that
source, so a re-collection can skip what it already captured.

A page holds --limit items (1 to 500, default 100); "Next cursor" names
the next page for --cursor, and --all reads every page. --format json
prints the served body (with --all, every page's rows in one body).

A list you cannot see answers as no list at all (exit 3).

A URL is kept in shell history and visible in the process list; to keep
one out, pass --source-file F (- for stdin).

Examples:
  ctxt items 0193a5c4-...
  ctxt items 0193a5c4-... --source https://papers.example.com/p/1
  ctxt items 0193a5c4-... --all --format json`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 1 {
			return output.UsageError("give one list id: ctxt items <list-id>")
		}
		return nil
	},
	RunE: runItems,
}

func init() {
	captureCmd.AddCommand(captureHighlightsCmd)
	rootCmd.AddCommand(itemsCmd)

	hf := captureHighlightsCmd.Flags()
	hf.String("url-file", "", "read the URL from file F (- for stdin) instead of the argument")
	hf.String("cursor", "", "the next cursor of an earlier page: list the page after it")
	hf.Bool("all", false, "read every page")

	f := itemsCmd.Flags()
	f.String("source", "", "only the item captured under this source")
	f.String("source-file", "", "read the source from file F (- for stdin)")
	f.Int("limit", 0, fmt.Sprintf("items per page, 1 to %d (default %d)", service.MaxListItemsPage, service.DefaultListItemsPage))
	f.String("cursor", "", "the next cursor of an earlier page: list the page after it")
	f.Bool("all", false, "read every page")

	for _, c := range []*cobra.Command{captureHighlightsCmd, itemsCmd} {
		cliconv.WithSideEffect(c, cliconv.SideEffectRead)
		cliconv.WithIdempotency(c, cliconv.IdempotencyYes)
	}
	cliconv.WithExamples(captureHighlightsCmd, []cliconv.Example{
		{Title: "List a page's highlights", Command: "ctxt capture highlights https://example.com/post"},
	})
	cliconv.WithExamples(itemsCmd, []cliconv.Example{
		{Title: "List a list's items", Command: "ctxt items <list-id>"},
		{Title: "Check whether an item was captured", Command: "ctxt items <list-id> --source https://papers.example.com/p/1"},
	})
}

// pageReader reads one served page: its raw body and the cursor of the
// next page, nil on the last.
type pageReader func(ctx context.Context, cursor string) (raw json.RawMessage, next *string, err error)

// readPages reads the page after cursor, or with all every page from
// there on, handing each body to keep. A cursor handed out twice in a
// row is refused, so a server that does not advance cannot loop the
// command.
func readPages(ctx context.Context, cursor string, all bool, read pageReader, keep func(json.RawMessage) error) (next *string, err error) {
	for {
		raw, nxt, err := read(ctx, cursor)
		if err != nil {
			return nil, err
		}
		if err := keep(raw); err != nil {
			return nil, err
		}
		if !all || nxt == nil {
			return nxt, nil
		}
		if *nxt == cursor {
			return nil, fmt.Errorf("the server handed out cursor %q twice", cursor)
		}
		cursor = *nxt
	}
}

func runCaptureHighlights(cmd *cobra.Command, args []string) error {
	in := &textInputs{cmd: cmd}
	source, err := in.targetURL(args)
	if err != nil {
		return err
	}
	cursor, _ := cmd.Flags().GetString("cursor")
	all, _ := cmd.Flags().GetBool("all")
	client, err := newDpkmsClient(cmd, dpkmsclient.DefaultTimeout)
	if err != nil {
		return err
	}
	read := func(ctx context.Context, cursor string) (json.RawMessage, *string, error) {
		q := url.Values{"source": {source}, "kind": {"selection"}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var raw json.RawMessage
		if err := client.Get(ctx, "/api/v1/captures", q, &raw); err != nil {
			return nil, nil, err
		}
		var page service.PageHighlightsResult
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, nil, fmt.Errorf("decode highlights: %w", err)
		}
		return raw, page.NextCursor, nil
	}
	var first json.RawMessage
	var res service.PageHighlightsResult
	next, err := readPages(cmd.Context(), cursor, all, read, func(raw json.RawMessage) error {
		var page service.PageHighlightsResult
		if err := json.Unmarshal(raw, &page); err != nil {
			return fmt.Errorf("decode highlights: %w", err)
		}
		if first == nil {
			// The first page carries the owner's set note, if any.
			first, res = raw, page
			return nil
		}
		res.Data = append(res.Data, page.Data...)
		return nil
	})
	if err != nil {
		return err
	}
	res.Total, res.NextCursor = len(res.Data), next
	out := cmd.OutOrStdout()
	if isJSONOutput() {
		if !all {
			return outputServed(out, first)
		}
		return outputJSON(out, res)
	}
	printHighlights(out, res)
	return nil
}

// printHighlights renders highlights as a table: the quote and when it
// was captured, and the stance, colour and note only on rows the owner
// got. The owner's set note of the page, when there is one, comes
// first with its version (edit --page --if-version takes it), or why it
// could not be read.
func printHighlights(w io.Writer, res service.PageHighlightsResult) {
	switch {
	case !res.Owner():
	case res.SetNoteUnavailable != "":
		fmt.Fprintf(w, "Set note: unavailable: %s\n\n", oneLine(res.SetNoteUnavailable))
	case res.SetNote != "":
		fmt.Fprintf(w, "Set note (version %d): %s\n\n", res.SetNoteVersion, oneLine(res.SetNote))
	}
	if len(res.Data) == 0 {
		fmt.Fprintln(w, "No highlights on this page.")
		return
	}
	owner := false
	for _, h := range res.Data {
		owner = owner || h.Owner()
	}
	headers := []string{"ID", "Quote", "Created"}
	if owner {
		headers = []string{"ID", "Quote", "Stance", "Color", "Note", "Created"}
	}
	rows := make([][]string, 0, len(res.Data))
	for _, h := range res.Data {
		quote := truncate(oneLine(h.Anchor.Exact), 60)
		created := h.CreatedAt.UTC().Format(time.RFC3339)
		if !owner {
			rows = append(rows, []string{h.ObjectID, quote, created})
			continue
		}
		stance := ""
		if h.Stance != nil {
			stance = string(*h.Stance)
		}
		color := ""
		if h.HighlightColor != nil {
			color = string(*h.HighlightColor)
		}
		rows = append(rows, []string{h.ObjectID, quote, stance, color, truncate(oneLine(h.Note), 40), created})
	}
	printTable(w, headers, rows)
	printNextCursor(w, res.NextCursor)
}

func runItems(cmd *cobra.Command, args []string) error {
	in := &textInputs{cmd: cmd}
	source, err := flagOrFile(in, "source", "source-file")
	if err != nil {
		return err
	}
	limit, _ := cmd.Flags().GetInt("limit")
	if cmd.Flags().Changed("limit") && (limit < 1 || limit > service.MaxListItemsPage) {
		return output.UsageError(fmt.Sprintf("--limit must be 1 to %d", service.MaxListItemsPage))
	}
	cursor, _ := cmd.Flags().GetString("cursor")
	all, _ := cmd.Flags().GetBool("all")
	client, err := newDpkmsClient(cmd, dpkmsclient.DefaultTimeout)
	if err != nil {
		return err
	}
	path := "/api/v1/lists/" + url.PathEscape(args[0]) + "/items"
	read := func(ctx context.Context, cursor string) (json.RawMessage, *string, error) {
		q := url.Values{}
		if source != "" {
			q.Set("source", source)
		}
		if limit > 0 {
			q.Set("limit", fmt.Sprint(limit))
		}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var raw json.RawMessage
		if err := client.Get(ctx, path, q, &raw); err != nil {
			return nil, nil, err
		}
		var page service.ListItemsResult
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, nil, fmt.Errorf("decode list items: %w", err)
		}
		return raw, page.NextCursor, nil
	}
	var first json.RawMessage
	res := service.ListItemsResult{Data: []service.ListItem{}}
	next, err := readPages(cmd.Context(), cursor, all, read, func(raw json.RawMessage) error {
		if first == nil {
			first = raw
		}
		var page service.ListItemsResult
		if err := json.Unmarshal(raw, &page); err != nil {
			return fmt.Errorf("decode list items: %w", err)
		}
		res.Data = append(res.Data, page.Data...)
		return nil
	})
	if err != nil {
		return err
	}
	res.NextCursor = next
	out := cmd.OutOrStdout()
	if isJSONOutput() {
		if !all {
			return outputServed(out, first)
		}
		return outputJSON(out, res)
	}
	if len(res.Data) == 0 {
		fmt.Fprintln(out, "No items.")
		return nil
	}
	rows := make([][]string, 0, len(res.Data))
	for _, it := range res.Data {
		rows = append(rows, []string{it.ObjectID, it.Source, it.CreatedAt.UTC().Format(time.RFC3339)})
	}
	printTable(out, []string{"ID", "Source", "Created"}, rows)
	printNextCursor(out, res.NextCursor)
	return nil
}

// printNextCursor names the cursor of the next page, when one follows.
func printNextCursor(w io.Writer, next *string) {
	if next != nil {
		fmt.Fprintf(w, "Next cursor: %s\n", *next)
	}
}

// oneLine folds s's whitespace runs, newlines included, to one space.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
