package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// The web capture subcommands send what the browser extension sends, to
// the same routes, in the same body (the service wire types). Text never
// rides on argv: titles, notes, selections, content, item fields, list
// queries and auth state come from a file or stdin. URLs, ids, selectors
// and enum values stay on argv.

// urlHistoryNote is the sentence every URL-taking command's help carries.
const urlHistoryNote = `A URL is kept in shell history and visible in the process list; to keep
one out, pass --url-file F (or --url-file - for stdin).`

// captureSubmitFlagsHelp lists the submission flags the page, selection,
// element and item subcommands share.
const captureSubmitFlagsHelp = `Text comes from a file or stdin, never from the command line: --note-file F
(or --note - for stdin), --auth-state-file F (or --auth-state -). stdin feeds
one input per run. --idempotency-key K keys the submission (default: a fresh
key per run); dpkms answers a replay of K with the first job.`

var capturePageCmd = &cobra.Command{
	Use:   "page [url]",
	Short: "Capture a web page: its text, or a server-side fetch of the URL",
	Long: `Capture a web page as the browser extension does (POST /api/v1/capture/page).

With --stdin or --content-file the text is kept as given, under the URL as
source, and never fetched; without, dpkms fetches the URL itself.

` + captureSubmitFlagsHelp + `

` + urlHistoryNote + `

Examples:
  ctxt capture page https://example.com/post
  pbpaste | ctxt capture page https://example.com/post --stdin --title-file title.txt
  ctxt capture page --url-file url.txt --note-file note.txt --stance agree`,
	Args: cobra.MaximumNArgs(1),
	RunE: runCapturePage,
}

var captureSelectionCmd = &cobra.Command{
	Use:   "selection [url]",
	Short: "Capture text selected on a web page",
	Long: `Capture a selection taken from a page (POST /api/v1/capture/selection),
linked part-of the page object of its URL unless --attach-to names another.
The selection comes from --text-file F or --stdin; --anchor-file F holds its
text-quote anchor as JSON ({"exact","prefix","suffix"}).

` + captureSubmitFlagsHelp + `

` + urlHistoryNote + `

Examples:
  ctxt capture selection https://example.com/post --text-file quote.txt
  ctxt capture selection https://example.com/post --stdin --anchor-file anchor.json`,
	Args: cobra.MaximumNArgs(1),
	RunE: runCaptureSelection,
}

var captureElementCmd = &cobra.Command{
	Use:   "element [url]",
	Short: "Capture one or more elements of a web page as one object",
	Long: `Capture elements of a page (POST /api/v1/capture/element) as one object, linked
as a selection is. Each element has a CSS selector and its text; the object's
content is the element texts in the order given, separated by a blank line.
Each element's text may be at most 512 KiB, and the texts together at most
512 KiB; at most 50 elements.

Give the elements as --elements-file F (- for stdin): a JSON array, or one JSON
object per line, of {"selector", "content", "heading"?}. Or repeat
--selector S --content-file F, one file per selector, matched in order.

` + captureSubmitFlagsHelp + `

` + urlHistoryNote + `

Examples:
  ctxt capture element https://example.com/post --selector '#main' --content-file main.md
  ctxt capture element https://example.com/post \
    --selector '#summary' --content-file summary.md --selector 'table.results' --content-file results.md
  jq -c '.[]' picked.json | ctxt capture element https://example.com/post --elements-file -`,
	Args: cobra.MaximumNArgs(1),
	RunE: runCaptureElement,
}

var captureItemCmd = &cobra.Command{
	Use:   "item",
	Short: "Capture one item of a list or grid page",
	Long: `Capture one item of a list (POST /api/v1/capture/item), linked into the
list object of (--list-url, list query), created on the first item. The
item's text comes from --content-file F or --stdin, its fields from
--fields-file F (a JSON object: title, link, authors, date, summary), the
list's query from --list-query-file F. An item already stored under the
same source is linked, not stored again (Object ID, no job).

An item's key is its source and it is linked to its list: --source-key and
--attach-to are not accepted.

` + captureSubmitFlagsHelp + `

A URL is kept in shell history and visible in the process list; to keep
one out, pass --list-url-file F or --source-file F (- for stdin).

Examples:
  ctxt capture item --list-url https://papers.example.com/search --source https://papers.example.com/p/1 \
    --fields-file item.json --content-file item.txt`,
	Args: cobra.NoArgs,
	RunE: runCaptureItem,
}

var capturePreviewCmd = &cobra.Command{
	Use:   "preview [url]",
	Short: "Show what a capture of a URL would fetch, without keeping it",
	Long: `Dry-run the server-side fetch a page capture without content would make
(POST /api/v1/capture/preview): the pipeline, the fetch step, what would be
kept and a word estimate. Nothing is stored.

` + urlHistoryNote + `

Examples:
  ctxt capture preview https://github.com/owner/repo
  ctxt capture preview --url-file url.txt --format json`,
	Args: cobra.MaximumNArgs(1),
	RunE: runCapturePreview,
}

var captureRecentCmd = &cobra.Command{
	Use:   "recent",
	Short: "List the last 10 captures of web pages",
	Long: `List the last 10 jobs whose source is a URL (GET /api/v1/capture/recent):
page captures with or without content, selections and elements, newest
first. An element capture's row lists its selectors in order; its headings
are in ctxt job status <id> and in --format json. Owner-only.

Examples:
  ctxt capture recent
  ctxt capture recent --format json`,
	Args: cobra.NoArgs,
	RunE: runCaptureRecent,
}

func init() {
	captureCmd.AddCommand(capturePageCmd, captureSelectionCmd, captureElementCmd, captureItemCmd, capturePreviewCmd, captureRecentCmd)

	for _, c := range []*cobra.Command{capturePageCmd, captureSelectionCmd, captureElementCmd, capturePreviewCmd} {
		c.Flags().String("url-file", "", "read the URL from file F (- for stdin) instead of the argument")
	}
	for _, c := range []*cobra.Command{capturePageCmd, captureSelectionCmd, captureElementCmd} {
		addCaptureSubmitFlags(c, false)
		c.Flags().String("title-file", "", "read the page title from file F (- for stdin)")
		inlineTextFlag(c, "title")
	}
	addCaptureSubmitFlags(captureItemCmd, true)

	capturePageCmd.Flags().Bool("stdin", false, "read the page text from stdin")
	capturePageCmd.Flags().String("content-file", "", "read the page text from file F (- for stdin); absent: dpkms fetches the URL")
	inlineTextFlag(capturePageCmd, "content")

	captureSelectionCmd.Flags().Bool("stdin", false, "read the selection from stdin")
	captureSelectionCmd.Flags().String("text-file", "", "read the selection from file F (- for stdin)")
	captureSelectionCmd.Flags().String("anchor-file", "", `read the text-quote anchor from file F as JSON {"exact","prefix","suffix"}`)
	inlineTextFlag(captureSelectionCmd, "text")

	captureElementCmd.Flags().String("elements-file", "", `read the elements from file F (- for stdin): a JSON array, or one object per line, of {"selector","content","heading"?}`)
	captureElementCmd.Flags().StringArray("selector", nil, "CSS selector of an element (repeatable; the nth goes with the nth --content-file)")
	captureElementCmd.Flags().StringArray("content-file", nil, "read an element's text from file F (repeatable; - for stdin, once)")
	inlineTextFlag(captureElementCmd, "elements")
	inlineTextFlag(captureElementCmd, "content")

	f := captureItemCmd.Flags()
	f.String("list-url", "", "URL of the list page the item was taken from")
	f.String("list-url-file", "", "read the list URL from file F (- for stdin)")
	f.String("list-query-file", "", "read the query the list showed from file F (- for stdin)")
	f.String("source", "", "the item's normalized link (its source key)")
	f.String("source-file", "", "read the item's link from file F (- for stdin)")
	f.String("fields-file", "", "read the item's fields from file F, a JSON object (title, link, authors, date, summary)")
	f.Bool("stdin", false, "read the item text from stdin")
	f.String("content-file", "", "read the item text from file F (- for stdin)")
	inlineTextFlag(captureItemCmd, "content")
	inlineTextFlag(captureItemCmd, "fields")
	inlineTextFlag(captureItemCmd, "list-query")

	capturePreviewCmd.Flags().String("pipeline", "", "the pipeline to preview instead of the one routing picks")

	for _, c := range []*cobra.Command{capturePageCmd, captureSelectionCmd, captureElementCmd, captureItemCmd} {
		cliconv.WithSideEffect(c, cliconv.SideEffectWrite)
		// A replay of the same --idempotency-key answers the first job.
		cliconv.WithIdempotency(c, cliconv.IdempotencyConditional)
		cliconv.WithNextSteps(c, []cliconv.NextStep{
			{When: "on success", Suggest: "ctxt job status <job-id>", Reason: "follow the capture through the pipeline"},
		})
	}
	for _, c := range []*cobra.Command{capturePreviewCmd, captureRecentCmd} {
		cliconv.WithSideEffect(c, cliconv.SideEffectRead)
		cliconv.WithIdempotency(c, cliconv.IdempotencyYes)
	}
	cliconv.WithExamples(capturePageCmd, []cliconv.Example{
		{Title: "Capture a page, fetched by dpkms", Command: "ctxt capture page https://example.com/post"},
		{Title: "Capture the page text you hold", Command: "ctxt capture page https://example.com/post --content-file page.txt"},
	})
	cliconv.WithExamples(captureSelectionCmd, []cliconv.Example{
		{Title: "Capture a selection", Command: "ctxt capture selection https://example.com/post --text-file quote.txt"},
	})
	cliconv.WithExamples(captureElementCmd, []cliconv.Example{
		{Title: "Capture an element", Command: "ctxt capture element https://example.com/post --selector '#main' --content-file main.md"},
		{Title: "Capture two elements as one object", Command: "ctxt capture element https://example.com/post --selector '#summary' --content-file summary.md --selector 'table.results' --content-file results.md"},
	})
	cliconv.WithExamples(captureItemCmd, []cliconv.Example{
		{Title: "Capture a list item", Command: "ctxt capture item --list-url https://papers.example.com/search --fields-file item.json --content-file item.txt"},
	})
	cliconv.WithExamples(capturePreviewCmd, []cliconv.Example{
		{Title: "Preview a capture", Command: "ctxt capture preview https://github.com/owner/repo"},
	})
	cliconv.WithExamples(captureRecentCmd, []cliconv.Example{
		{Title: "List recent web captures", Command: "ctxt capture recent"},
	})
}

// addCaptureSubmitFlags registers the submission flags the capture
// bodies share. An item takes neither --source-key nor --attach-to.
func addCaptureSubmitFlags(c *cobra.Command, item bool) {
	f := c.Flags()
	f.StringArray("hint", nil, hintFlagUsage)
	f.StringArray("mention", nil, mentionFlagUsage)
	f.String("note-file", "", "read the note from file F (- for stdin)")
	f.String("note", "", `"-" reads the note from stdin; a note is never taken from the command line`)
	if !item {
		f.String("source-key", "", "external key of the capture; a repeat updates the object stored under it")
		f.String("attach-to", "", "object id the capture becomes part of, instead of its page")
	}
	f.String("sitting", "", "id of the sitting the capture was taken in")
	f.String("stance", "", "the owner's stance: "+storage.StanceNames())
	f.StringArray("feedback", nil, "a decision on a suggestion, kind:value=accept|dismiss (repeatable)")
	f.String("pipeline", "", "the pipeline to run instead of the one routing picks")
	f.String("expires", "", "auto-expire the capture at this time (RFC3339, date, or expression like 'in 7d')")
	f.String("expires-scope", "", "what to expire, in plain words; default the whole object; redacting content or a summary also deletes the original file, irreversibly")
	f.Bool("encrypt", false, "encrypt the capture at rest")
	f.String("encrypt-scope", "", "what to encrypt, in plain words; implies --encrypt")
	f.String("auth-state-file", "", "read the opaque auth state from file F (- for stdin)")
	f.String("auth-state", "", `"-" reads the auth state from stdin; it is never taken from the command line`)
	f.Bool("wait", false, "block until the job completes")
	addMaxRetriesFlag(c)
}

// inlineTextFlag registers --name as a hidden flag that refuses any
// value: the text goes in --name-file. It turns an argv value into a
// usage error naming the file form instead of an unknown flag.
func inlineTextFlag(c *cobra.Command, name string) {
	c.Flags().String(name, "", "")
	_ = c.Flags().MarkHidden(name)
}

// refuseInlineText refuses every inline text flag c has that was set,
// and a --note or --auth-state other than "-". The value is never
// echoed.
func refuseInlineText(c *cobra.Command) error {
	for _, name := range []string{"title", "content", "elements", "text", "fields", "list-query"} {
		if f := c.Flags().Lookup(name); f != nil && f.Changed {
			return output.UsageError(fmt.Sprintf("--%s takes no text on the command line: use --%s-file F (or --%s-file - for stdin)",
				name, name, name))
		}
	}
	for _, name := range []string{"note", "auth-state"} {
		if f := c.Flags().Lookup(name); f != nil && f.Changed && f.Value.String() != "-" {
			return output.UsageError(fmt.Sprintf("--%s takes no text on the command line: use --%s-file F, or --%s - for stdin",
				name, name, name))
		}
	}
	return nil
}

// textInputs reads one run's text inputs, each from a file or, for "-",
// stdin; stdin feeds one input at most.
type textInputs struct {
	cmd   *cobra.Command
	stdin string // the flag that read stdin
}

// fromStdin reads stdin for flag.
func (in *textInputs) fromStdin(flag string) (string, error) {
	if in.stdin != "" {
		return "", output.UsageError(fmt.Sprintf("--%s and --%s both read stdin: give one of them a file", in.stdin, flag))
	}
	in.stdin = flag
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return "", fmt.Errorf("--%s: read stdin: %w", flag, err)
	}
	return string(data), nil
}

// file reads the file flag names ("-": stdin) when it was set; trim
// drops surrounding white space (a URL, a title, a note).
func (in *textInputs) file(flag string, trim bool) (string, bool, error) {
	f := in.cmd.Flags().Lookup(flag)
	if f == nil || !f.Changed {
		return "", false, nil
	}
	var text string
	if path := f.Value.String(); path == "-" {
		s, err := in.fromStdin(flag)
		if err != nil {
			return "", true, err
		}
		text = s
	} else {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", true, output.UsageError(fmt.Sprintf("--%s: %v", flag, err))
		}
		text = string(data)
	}
	if trim {
		text = strings.TrimSpace(text)
	}
	return text, true, nil
}

// dash reads stdin for a --note or --auth-state given as "-".
func (in *textInputs) dash(flag string) (string, bool, error) {
	f := in.cmd.Flags().Lookup(flag)
	if f == nil || !f.Changed {
		return "", false, nil
	}
	s, err := in.fromStdin(flag)
	return strings.TrimSpace(s), true, err
}

// either reads the text one of two exclusive flags gives.
func (in *textInputs) either(a, b string, trim bool) (string, error) {
	va, okA, err := in.read(a, trim)
	if err != nil {
		return "", err
	}
	vb, okB, err := in.read(b, trim)
	if err != nil {
		return "", err
	}
	if okA && okB {
		return "", output.UsageError(fmt.Sprintf("give one of --%s and --%s", a, b))
	}
	if okA {
		return va, nil
	}
	return vb, nil
}

// read reads flag: a *-file flag through file, --note/--auth-state
// through dash, --stdin from stdin.
func (in *textInputs) read(flag string, trim bool) (string, bool, error) {
	switch flag {
	case "stdin":
		on, _ := in.cmd.Flags().GetBool("stdin")
		if !on {
			return "", false, nil
		}
		s, err := in.fromStdin(flag)
		return s, true, err
	case "note", "auth-state":
		return in.dash(flag)
	default:
		return in.file(flag, trim)
	}
}

// targetURL is the URL of a capture: the argument or --url-file, one of
// them.
func (in *textInputs) targetURL(args []string) (string, error) {
	fromFile, ok, err := in.file("url-file", true)
	if err != nil {
		return "", err
	}
	switch {
	case ok && len(args) > 0:
		return "", output.UsageError("give the URL as the argument or with --url-file, not both")
	case ok:
		return fromFile, nil
	case len(args) > 0:
		return args[0], nil
	}
	return "", output.UsageError("a URL is required: pass it as the argument or with --url-file F")
}

// checkCaptureSubmitFlags refuses a bad flag before any input is read.
func checkCaptureSubmitFlags(cmd *cobra.Command) error {
	if err := refuseInlineText(cmd); err != nil {
		return err
	}
	if s, _ := cmd.Flags().GetString("stance"); s != "" {
		if _, err := storage.ParseStance(s); err != nil {
			return output.UsageError("--stance: " + err.Error())
		}
	}
	if _, err := parseFeedbackFlags(listFlag(cmd, "feedback", "")); err != nil {
		return err
	}
	expires, _ := cmd.Flags().GetString("expires")
	scope, _ := cmd.Flags().GetString("expires-scope")
	if strings.TrimSpace(scope) != "" && strings.TrimSpace(expires) == "" {
		return output.UsageError("--expires-scope requires --expires")
	}
	if _, _, err := resolveCaptureExpiry(cmd, time.Now()); err != nil {
		return output.UsageError(err.Error())
	}
	return nil
}

// parseFeedbackFlags parses each kind:value=accept|dismiss.
func parseFeedbackFlags(vals []string) ([]service.SuggestionFeedback, error) {
	var out []service.SuggestionFeedback
	for _, v := range vals {
		head, decision, ok := cutLast(v, "=")
		kind, value, okKind := strings.Cut(head, ":")
		if !ok || !okKind || kind == "" || value == "" {
			return nil, output.UsageError(fmt.Sprintf("--feedback %q: want kind:value=accept|dismiss", v))
		}
		var accepted bool
		switch decision {
		case "accept":
			accepted = true
		case "dismiss":
		default:
			return nil, output.UsageError(fmt.Sprintf("--feedback %q: the decision is accept or dismiss", v))
		}
		out = append(out, service.SuggestionFeedback{Kind: kind, Value: value, Accepted: accepted})
	}
	return out, nil
}

// submissionKey is the run's idempotency key: kit's --idempotency-key,
// which the kit root registers on every conditional write command (ctxt
// keeps no local replay store, so the key goes to dpkms, which answers a
// replay with the first job), else a fresh key: one run is one logical
// submission, as dpkmsclient keys it.
func submissionKey(cmd *cobra.Command) string {
	if f := cmd.Flags().Lookup("idempotency-key"); f != nil && f.Value.String() != "" {
		return f.Value.String()
	}
	return uuid.NewString()
}

// cutLast cuts s around the last sep.
func cutLast(s, sep string) (before, after string, found bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}

// captureSubmission reads the shared submission of a capture.
func captureSubmission(cmd *cobra.Command, in *textInputs) (service.CaptureSubmissionWire, error) {
	var sub service.CaptureSubmissionWire
	hints, err := parseHintList(listFlag(cmd, "hint", ""))
	if err != nil {
		return sub, err
	}
	mentions, err := parseMentionList(listFlag(cmd, "mention", ""))
	if err != nil {
		return sub, err
	}
	note, err := in.either("note-file", "note", true)
	if err != nil {
		return sub, err
	}
	fb, err := parseFeedbackFlags(listFlag(cmd, "feedback", ""))
	if err != nil {
		return sub, err
	}
	sub.Hints, sub.Mentions, sub.Note, sub.SuggestionsFeedback = hints, mentions, note, fb
	sub.Profile = activeProfileName(cmd)
	sub.SourceKey, _ = cmd.Flags().GetString("source-key")
	sub.AttachTo, _ = cmd.Flags().GetString("attach-to")
	sub.SittingID, _ = cmd.Flags().GetString("sitting")
	sub.Stance, _ = cmd.Flags().GetString("stance")
	sub.IdempotencyKey = submissionKey(cmd)
	return sub, nil
}

// captureKeep reads how a capture is routed and kept.
func captureKeep(cmd *cobra.Command, in *textInputs) (service.CaptureKeepWire, error) {
	var k service.CaptureKeepWire
	auth, err := in.either("auth-state-file", "auth-state", true)
	if err != nil {
		return k, err
	}
	expiresAt, scope, err := resolveCaptureExpiry(cmd, time.Now())
	if err != nil {
		return k, output.UsageError(err.Error())
	}
	k.AuthState, k.ExpiresAt, k.ExpiryScope = auth, expiresAt, scope
	k.Pipeline, _ = cmd.Flags().GetString("pipeline")
	encrypt, _ := cmd.Flags().GetBool("encrypt")
	encryptScope, _ := cmd.Flags().GetString("encrypt-scope")
	encryptScope = strings.TrimSpace(encryptScope)
	k.Encrypt, k.EncryptScope = encrypt || encryptScope != "", encryptScope
	return k, nil
}

func runCapturePage(cmd *cobra.Command, args []string) error {
	if err := checkCaptureSubmitFlags(cmd); err != nil {
		return err
	}
	in := &textInputs{cmd: cmd}
	content, err := in.either("stdin", "content-file", false)
	if err != nil {
		return err
	}
	w := service.CapturePageWire{Content: content}
	if w.URL, err = in.targetURL(args); err != nil {
		return err
	}
	if w.Title, _, err = in.file("title-file", true); err != nil {
		return err
	}
	if w.CaptureKeepWire, err = captureKeep(cmd, in); err != nil {
		return err
	}
	if w.CaptureSubmissionWire, err = captureSubmission(cmd, in); err != nil {
		return err
	}
	return postCapture(cmd, "/api/v1/capture/page", w)
}

func runCaptureSelection(cmd *cobra.Command, args []string) error {
	if err := checkCaptureSubmitFlags(cmd); err != nil {
		return err
	}
	in := &textInputs{cmd: cmd}
	selection, err := in.either("stdin", "text-file", false)
	if err != nil {
		return err
	}
	w := service.CaptureSelectionWire{Selection: selection}
	if w.URL, err = in.targetURL(args); err != nil {
		return err
	}
	if w.Title, _, err = in.file("title-file", true); err != nil {
		return err
	}
	if raw, ok, err := in.file("anchor-file", false); err != nil {
		return err
	} else if ok {
		var a storage.QuoteAnchor
		if err := strictJSON(raw, &a); err != nil {
			return output.UsageError("--anchor-file: " + err.Error())
		}
		w.Anchor = &a
	}
	if w.CaptureKeepWire, err = captureKeep(cmd, in); err != nil {
		return err
	}
	if w.CaptureSubmissionWire, err = captureSubmission(cmd, in); err != nil {
		return err
	}
	return postCapture(cmd, "/api/v1/capture/selection", w)
}

func runCaptureElement(cmd *cobra.Command, args []string) error {
	if err := checkCaptureSubmitFlags(cmd); err != nil {
		return err
	}
	in := &textInputs{cmd: cmd}
	elements, err := in.elements()
	if err != nil {
		return err
	}
	w := service.CaptureElementWire{Elements: elements}
	if w.URL, err = in.targetURL(args); err != nil {
		return err
	}
	if w.Title, _, err = in.file("title-file", true); err != nil {
		return err
	}
	if w.CaptureKeepWire, err = captureKeep(cmd, in); err != nil {
		return err
	}
	if w.CaptureSubmissionWire, err = captureSubmission(cmd, in); err != nil {
		return err
	}
	// The server's own check, run before sending: a bad file fails here
	// and nothing is sent. The server stays authoritative.
	if err := w.Validate(); err != nil {
		return output.UsageError(err.Error())
	}
	return postCapture(cmd, "/api/v1/capture/element", w)
}

// elements reads an element capture's elements: --elements-file, or the
// --selector/--content-file pairs, matched by position.
func (in *textInputs) elements() ([]service.CaptureElement, error) {
	f := in.cmd.Flags()
	selectors, _ := f.GetStringArray("selector")
	files, _ := f.GetStringArray("content-file")
	if f.Changed("elements-file") {
		if len(selectors) > 0 || len(files) > 0 {
			return nil, output.UsageError("give the elements as --elements-file or as --selector/--content-file pairs, not both")
		}
		raw, _, err := in.file("elements-file", false)
		if err != nil {
			return nil, err
		}
		out, err := service.DecodeCaptureElements([]byte(raw))
		if err != nil {
			return nil, output.UsageError("--elements-file: " + err.Error())
		}
		return out, nil
	}
	if len(selectors) != len(files) {
		return nil, output.UsageError(fmt.Sprintf("--selector given %s, --content-file %s: give one --content-file per --selector",
			times(len(selectors)), times(len(files))))
	}
	if len(selectors) == 0 {
		return nil, output.UsageError("elements are required: give --elements-file F, or --selector S --content-file F (repeatable)")
	}
	out := make([]service.CaptureElement, len(selectors))
	stdin := false
	for i, path := range files {
		var content string
		if path == "-" {
			if stdin {
				return nil, output.UsageError("--content-file - (stdin) may be given once")
			}
			stdin = true
			s, err := in.fromStdin("content-file")
			if err != nil {
				return nil, err
			}
			content = s
		} else {
			data, err := os.ReadFile(path)
			if err != nil {
				return nil, output.UsageError(fmt.Sprintf("--content-file: %v", err))
			}
			content = string(data)
		}
		out[i] = service.CaptureElement{Selector: selectors[i], Content: content}
	}
	return out, nil
}

// times is n as a count of times given.
func times(n int) string {
	if n == 1 {
		return "1 time"
	}
	return fmt.Sprintf("%d times", n)
}

func runCaptureItem(cmd *cobra.Command, _ []string) error {
	if err := checkCaptureSubmitFlags(cmd); err != nil {
		return err
	}
	in := &textInputs{cmd: cmd}
	content, err := in.either("stdin", "content-file", false)
	if err != nil {
		return err
	}
	w := service.CaptureItemWire{Content: content, List: &service.ItemList{}}
	if w.List.URL, err = flagOrFile(in, "list-url", "list-url-file"); err != nil {
		return err
	}
	if w.List.Query, _, err = in.file("list-query-file", true); err != nil {
		return err
	}
	if w.Source, err = flagOrFile(in, "source", "source-file"); err != nil {
		return err
	}
	if raw, ok, err := in.file("fields-file", false); err != nil {
		return err
	} else if ok {
		if err := strictJSON(raw, &w.Fields); err != nil {
			return output.UsageError("--fields-file: " + err.Error())
		}
	}
	if w.CaptureKeepWire, err = captureKeep(cmd, in); err != nil {
		return err
	}
	if w.CaptureSubmissionWire, err = captureSubmission(cmd, in); err != nil {
		return err
	}
	return postCapture(cmd, "/api/v1/capture/item", w)
}

// flagOrFile is the value of --flag or the text of --file, one of them.
func flagOrFile(in *textInputs, flag, file string) (string, error) {
	fromFile, ok, err := in.file(file, true)
	if err != nil {
		return "", err
	}
	v, _ := in.cmd.Flags().GetString(flag)
	if ok && in.cmd.Flags().Changed(flag) {
		return "", output.UsageError(fmt.Sprintf("give one of --%s and --%s", flag, file))
	}
	if ok {
		return fromFile, nil
	}
	return v, nil
}

// strictJSON decodes one JSON value (an object, or an array of objects)
// from raw into v, refusing unknown keys and trailing data: a typo in a
// hand-written file is named, not dropped.
func strictJSON(raw string, v any) error {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return fmt.Errorf("trailing data after the JSON value")
	}
	return nil
}

// postCapture sends body to path and prints the answer: the served body
// under a machine format, else the job (and list) it settled as. --wait
// polls the job until it settles.
func postCapture(cmd *cobra.Command, path string, body any) error {
	retry, err := retryOption(cmd)
	if err != nil {
		return err
	}
	client, err := newDpkmsClient(cmd, captureTimeout, retry)
	if err != nil {
		return err
	}
	resend, err := noReplayBody(body)
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	var raw json.RawMessage
	if err := client.Do(ctx, dpkmsclient.Request{Method: http.MethodPost, Path: path, Body: body, Resend: resend}, &raw); err != nil {
		return err
	}
	var res service.CaptureItemResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return fmt.Errorf("decode capture answer: %w", err)
	}
	if endedStatus(res.Status) {
		return keptFailed(ctx, client, keptAnswer{JobID: res.JobID, Status: res.Status, Dedup: res.Deduplicated != ""})
	}
	out := cmd.OutOrStdout()
	if res.Deduplicated != "" {
		printDedupNote(cmd.ErrOrStderr(), res.JobID, res.DuplicateAgeS, false)
	}
	if isJSONOutput() {
		if err := outputServed(out, raw); err != nil {
			return err
		}
	} else {
		if res.Resubmit != "" {
			printResubmit(out, res.JobID, res.Updated)
		}
		switch {
		case res.JobID != "":
			fmt.Fprintf(out, "Job ID: %s\n", res.JobID)
		case res.ObjectID != "":
			fmt.Fprintf(out, "Object ID: %s (already captured; nothing enqueued)\n", res.ObjectID)
		}
		if res.ListID != "" {
			fmt.Fprintf(out, "List ID: %s\n", res.ListID)
		}
	}
	if wait, _ := cmd.Flags().GetBool("wait"); wait && res.JobID != "" {
		return waitForCaptureJob(ctx, client, res.JobID)
	}
	return nil
}

// outputServed writes a served JSON body in the active machine format,
// keys and values as served.
func outputServed(w io.Writer, raw json.RawMessage) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return fmt.Errorf("decode served body: %w", err)
	}
	return outputJSON(w, v)
}

func runCapturePreview(cmd *cobra.Command, args []string) error {
	in := &textInputs{cmd: cmd}
	w := service.CapturePreviewWire{}
	var err error
	if w.URL, err = in.targetURL(args); err != nil {
		return err
	}
	w.Pipeline, _ = cmd.Flags().GetString("pipeline")
	client, err := newDpkmsClient(cmd, captureTimeout)
	if err != nil {
		return err
	}
	var raw json.RawMessage
	if err := client.Post(cmd.Context(), "/api/v1/capture/preview", w, &raw); err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if isJSONOutput() {
		return outputServed(out, raw)
	}
	var p service.CapturePreview
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("decode preview: %w", err)
	}
	fmt.Fprintf(out, "Pipeline:  %s\n", p.Pipeline)
	fmt.Fprintf(out, "Strategy:  %s\n", p.Strategy)
	fmt.Fprintf(out, "Source:    %s\n", p.Fetched.Source)
	if p.Fetched.Title != "" {
		fmt.Fprintf(out, "Title:     %s\n", p.Fetched.Title)
	}
	if p.Fetched.Type != "" {
		fmt.Fprintf(out, "Type:      %s\n", strings.TrimSuffix(p.Fetched.Type+"/"+p.Fetched.Subtype, "/"))
	}
	fmt.Fprintf(out, "Words:     %d\n", p.WordEstimate)
	return nil
}

func runCaptureRecent(cmd *cobra.Command, _ []string) error {
	client, err := newDpkmsClient(cmd, dpkmsclient.DefaultTimeout)
	if err != nil {
		return err
	}
	var raw json.RawMessage
	if err := client.Do(cmd.Context(), dpkmsclient.Request{Method: http.MethodGet, Path: "/api/v1/capture/recent"}, &raw); err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if isJSONOutput() {
		return outputServed(out, raw)
	}
	var res service.RecentCapturesResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return fmt.Errorf("decode recent captures: %w", err)
	}
	if len(res.Items) == 0 {
		fmt.Fprintln(out, "No web captures yet.")
		return nil
	}
	rows := make([][]string, 0, len(res.Items))
	for _, j := range res.Items {
		rows = append(rows, []string{j.ID, j.Type, string(j.Status), j.Source, elementSelectors(j.UserElements), j.CreatedAt.Format(time.RFC3339)})
	}
	printTable(out, []string{"ID", "Type", "Status", "Source", "Elements", "Created"}, rows)
	return nil
}

// elementsColumnRunes is the widest the Elements column of capture
// recent prints; --format json carries every selector.
const elementsColumnRunes = 60

// elementSelectors is an element capture's selectors in order, joined by
// ", " and clipped to elementsColumnRunes; blank for any other job.
// Printed as plain text: the server refuses control and bidi characters
// in a selector.
func elementSelectors(refs storage.ElementRefs) string {
	sel := make([]string, len(refs))
	for i, r := range refs {
		sel[i] = r.Selector
	}
	return truncate(strings.Join(sel, ", "), elementsColumnRunes)
}

// printDedupNote tells the user the server answered with the job of an
// identical request instead of running this one; bypass names the flag
// that runs it anyway.
// printResubmit reports a request the server merged into the capture
// of the same content sent earlier: the capture it updated and what
// changed, or that nothing did.
func printResubmit(w io.Writer, id string, updated []string) {
	if len(updated) == 0 {
		fmt.Fprintf(w, "updated %s: nothing new\n", id)
		return
	}
	names := make([]string, 0, len(updated))
	for _, f := range updated {
		names = append(names, resubmitFieldName(f))
	}
	fmt.Fprintf(w, "updated %s: %s\n", id, strings.Join(names, ", "))
}

// resubmitFieldName is the word the CLI prints for a served updated
// field: wording, note, tags.
func resubmitFieldName(f string) string {
	switch f {
	case service.ResubmitFieldRawContent:
		return "wording"
	case service.ResubmitFieldInboxNote:
		return "note"
	case service.ResubmitFieldTags:
		return "tags"
	}
	return f
}

func printDedupNote(w io.Writer, jobID string, ageS int, bypass bool) {
	age := (time.Duration(ageS) * time.Second).String()
	if ageS >= 60 {
		age = fmt.Sprintf("%dm", ageS/60)
	}
	fmt.Fprintf(w, "note: same content as job %s sent %s ago; not run again", jobID, age)
	if bypass {
		fmt.Fprint(w, " (--no-dedup runs it)")
	}
	fmt.Fprintln(w)
}
