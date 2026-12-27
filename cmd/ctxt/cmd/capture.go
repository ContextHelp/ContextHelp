package cmd

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/atotto/clipboard"
	"github.com/ideacrafterslabs/ctxt/internal/cli"
	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/contentenc"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/expiry"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"
)

var captureCmd = &cobra.Command{
	Use:   "capture [source]",
	Short: "Capture content from a URL, file, stdin, or clipboard",
	Long: `Capture is the canonical user-facing verb for explicit reads from any
source the dPKMS substrate handles — URLs, files, stdin, and (Track 2)
the ambient set of configured sensors.

Source resolution:
  - Positional <source>  URL, file path, or quoted string
  - --stdin              read from stdin
  - (none)               fall back to the system clipboard

Examples:
  # URL capture (server detects the right pipeline)
  ctxt capture https://example.com/post

  # File capture
  ctxt capture ./notes.md

  # Stdin capture
  cat README.md | ctxt capture --stdin

  # Continuous mode (re-poll every 15m, ctrl-c to stop)
  ctxt capture https://hnrss.org/frontpage.rss --every 15m

  # Hints + mentions
  ctxt capture https://example.com --hint research --mention @project.alpha

  # Route through the inbox instead of running the pipeline now
  ctxt capture ./meeting.m4a --inbox

Web captures, as the browser extension sends them:
  ctxt capture page|selection|element|item <...>   (see each --help)
  ctxt capture preview <url>, ctxt capture recent
  ctxt capture highlights <url>                     (a page's highlights)

A source literally named like a subcommand (page, selection, element,
item, preview, recent, highlights, browsers, history, tabs, schedule) is
captured as ./page, or after --: ctxt capture -- page

Track 2 (not yet implemented): --ambient, --input, --skip, --window.`,
	RunE: RunCapture,
}

func init() {
	rootCmd.AddCommand(captureCmd)
	cliconv.WithSideEffect(captureCmd, cliconv.SideEffectWrite)
	cliconv.WithExamples(captureCmd, []cliconv.Example{
		{Title: "Capture a URL", Command: "ctxt capture https://example.com/post"},
		{Title: "Capture a file", Command: "ctxt capture ./notes.md"},
		{Title: "Capture from stdin", Command: "cat README.md | ctxt capture --stdin"},
	})
	cliconv.WithNextSteps(captureCmd, []cliconv.NextStep{
		{When: "on success", Suggest: "ctxt show <id>", Reason: "inspect the captured object"},
		{When: "to find captured content later", Suggest: "ctxt find <query>", Reason: "search across captures"},
	})
	// "capture" is not in kit's defaultIdempotency table; each invocation
	// enqueues a fresh job unless the caller supplies --source-key or
	// --idempotency-key for replay-safe dedup.
	cliconv.WithIdempotency(captureCmd, cliconv.IdempotencyConditional)

	// --- Source selection ---
	captureCmd.Flags().String("source", "", "override auto-detection on the positional source")
	captureCmd.Flags().Bool("stdin", false, "read input from stdin")
	captureCmd.Flags().String("type", objectTypeText, "input type (text|url|image|audio|video|feed|auto)")

	// --- Routing ---
	captureCmd.Flags().String("pipeline", "", "override server-side pipeline pick")
	captureCmd.Flags().Bool("inbox", false, "route captured object through the inbox instead of running the pipeline now")

	// --- Continuous mode ---
	captureCmd.Flags().Duration("every", 0, "continuous mode: re-run on this cadence (one-shot when absent)")

	// --- Metadata ---
	captureCmd.Flags().StringArray("hint", nil, hintFlagUsage)
	captureCmd.Flags().StringArray("mention", nil, mentionFlagUsage)
	captureCmd.Flags().String("note", "", "audit note explaining the capture")
	// --profile is inherited from kit's persistent flag set; do not
	// re-register it locally. capture resolves it via activeProfileName at run
	// time (cobra resolves inherited persistent flags through Flags()).

	// --- Pipeline behavior ---
	captureCmd.Flags().Bool("raw", false, "disable AI; store raw knowledge object")
	captureCmd.Flags().Bool("no-fanout", false, "skip post-ingest fan-out enrichment")
	captureCmd.Flags().Bool("no-dedup", false, "skip duplicate detection")
	captureCmd.Flags().String("source-key", "", "external dedup key (Slack ts, tweet ID, etc.)")
	// capture has subcommands, so the kit root registers no
	// --idempotency-key on it (leaves only): it is registered here.
	captureCmd.Flags().String("idempotency-key", "", "key of this submission; dpkms answers a replay with the first job or inbox object (default: a fresh key)")
	captureCmd.Flags().String("stance", "", "the owner's stance: "+storage.StanceNames())
	captureCmd.Flags().String("expires", "", "auto-expire capture at this time (RFC3339, date, or expression like 'in 7d', 'tomorrow 9am')")
	captureCmd.Flags().String("ttl", "", "auto-expire capture after this duration (e.g. 30m, 24h, 7d, 2w)")
	captureCmd.Flags().String("expires-scope", "", "optional natural-language description of what to expire (e.g. 'PII and phone numbers', 'raw content, keep summary'); default expires whole object; redacting content or a summary also deletes the original file, irreversibly")
	captureCmd.Flags().Bool("encrypt", false, "encrypt this capture's data at rest using the configured key provider")
	captureCmd.Flags().String("encrypt-scope", "", "optional natural-language description of which data to encrypt (e.g. 'PII and phone numbers', 'raw content, keep summary'); implies --encrypt")
	captureCmd.Flags().Bool("wait", false, "block until job completes")
	addMaxRetriesFlag(captureCmd)
	addEnqueueLLMTimeoutFlag(captureCmd)

	// --- Track 2 / ambient daemon flags ---
	captureCmd.Flags().Bool("ambient", false, "manage or start the ambient capture daemon (ctxd)")
	captureCmd.Flags().StringSlice("input", nil, "restrict ambient capture to listed sensors")
	captureCmd.Flags().StringSlice("skip", nil, "exclude listed sensors from ambient capture")
	captureCmd.Flags().Duration("window", 0, "(Track 2) capture state from the last duration")
	captureCmd.Flags().String("runner", "", "daemon runner for --ambient: local | pod (overrides daemon.runner)")
	captureCmd.Flags().String("pod", "", "existing pod name for --ambient --runner pod (overrides daemon.pod.name)")
	captureCmd.Flags().Bool("stop-pod", false, "with --ambient stop --runner pod, also stop the pod")
	captureCmd.Flags().Bool("foreground", false, "run ambient daemon attached to the terminal (local runner only)")
}

// validateCaptureFlags enforces mutex rules for ctxt capture:
//   - --ambient dispatches to the ambient runner (pod mode or local mode).
//   - --input / --skip / --window / --runner / --pod / --stop-pod / --foreground
//     require --ambient.
//   - positional source is mutually exclusive with --stdin.
func validateCaptureFlags(cmd *cobra.Command, args []string) error {
	ambientOn, _ := cmd.Flags().GetBool("ambient")
	if ambientOn {
		return nil
	}
	for _, name := range []string{"input", "skip", "window"} {
		if cmd.Flags().Changed(name) {
			return fmt.Errorf("flag --%s is part of ambient mode (Track 2 — not yet implemented)", name)
		}
	}
	for _, name := range []string{"runner", "pod", "stop-pod", "foreground"} {
		if cmd.Flags().Changed(name) {
			return fmt.Errorf("flag --%s requires --ambient", name)
		}
	}
	stdin, _ := cmd.Flags().GetBool("stdin")
	if stdin && len(args) > 0 {
		return fmt.Errorf("cannot combine --stdin with a positional source")
	}
	expiresExpr, _ := cmd.Flags().GetString("expires")
	ttlExpr, _ := cmd.Flags().GetString("ttl")
	expiresScope, _ := cmd.Flags().GetString("expires-scope")
	if strings.TrimSpace(expiresExpr) != "" && strings.TrimSpace(ttlExpr) != "" {
		return fmt.Errorf("cannot combine --expires and --ttl")
	}
	if strings.TrimSpace(expiresScope) != "" && strings.TrimSpace(expiresExpr) == "" && strings.TrimSpace(ttlExpr) == "" {
		return fmt.Errorf("--expires-scope requires --expires or --ttl")
	}
	if _, _, err := resolveCaptureExpiry(cmd, time.Now()); err != nil {
		return err
	}
	if s, _ := cmd.Flags().GetString("stance"); s != "" {
		if _, err := storage.ParseStance(s); err != nil {
			return output.UsageError("--stance: " + err.Error())
		}
	}
	return nil
}

func resolveCaptureExpiry(cmd *cobra.Command, now time.Time) (*time.Time, string, error) {
	expiresExpr, _ := cmd.Flags().GetString("expires")
	ttlExpr, _ := cmd.Flags().GetString("ttl")
	scope, _ := cmd.Flags().GetString("expires-scope")
	scope = strings.TrimSpace(scope)
	switch {
	case strings.TrimSpace(ttlExpr) != "":
		d, err := expiry.ParseTTL(ttlExpr)
		if err != nil {
			return nil, "", fmt.Errorf("invalid --ttl: %w", err)
		}
		t := now.UTC().Add(d).Truncate(time.Second)
		return &t, scope, nil
	case strings.TrimSpace(expiresExpr) != "":
		t, err := expiry.ParseExpiry(expiresExpr, now)
		if err != nil {
			return nil, "", fmt.Errorf("invalid --expires: %w", err)
		}
		if !t.After(now.UTC()) {
			return nil, "", fmt.Errorf("--expires time %s must be in the future", t.Format(time.RFC3339))
		}
		return &t, scope, nil
	default:
		return nil, "", nil
	}
}

// captureTimeout bounds each capture-side request to dpkms, so an
// unreachable server cannot hang the CLI; in --every loops the
// per-request context is also cancellable via SIGINT so Ctrl-C
// interrupts an in-flight POST instead of waiting for the timeout.
const captureTimeout = 30 * time.Second

// RunCapture is the entry point for `ctxt capture`. Implements positional /
// file / stdin / clipboard capture by POSTing to /api/v1/analyze. When
// --every is set, wraps captureOnce in a ticker loop until SIGINT.
func RunCapture(cmd *cobra.Command, args []string) error {
	if err := validateCaptureFlags(cmd, args); err != nil {
		return err
	}
	if ambientOn, _ := cmd.Flags().GetBool("ambient"); ambientOn {
		return runAmbientPod(cmd, args, defaultAmbientPodDeps)
	}
	every, _ := cmd.Flags().GetDuration("every")
	if every <= 0 {
		return captureOnce(cmd.Context(), cmd, args)
	}
	return captureLoop(cmd, args, every)
}

// captureLoop runs captureOnce immediately, then on every tick of `every`
// until the context is cancelled (SIGINT). Per-tick errors are logged to
// stderr and don't kill the loop — only ctx cancellation does. The loop
// context threads into each captureOnce call so an in-flight HTTP
// request cancels promptly on Ctrl-C instead of waiting for the
// per-request timeout.
func captureLoop(cmd *cobra.Command, args []string, every time.Duration) error {
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
	defer stop()

	label := captureSourceLabel(cmd, args)
	fmt.Fprintf(os.Stderr, "capturing %s every %s (ctrl-c to stop)\n", label, every)

	if err := captureOnce(ctx, cmd, args); err != nil {
		fmt.Fprintf(os.Stderr, "capture: %v\n", err)
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := captureOnce(ctx, cmd, args); err != nil {
				fmt.Fprintf(os.Stderr, "capture: %v\n", err)
			}
		}
	}
}

// captureSourceLabel produces a short label for the loop banner.
func captureSourceLabel(cmd *cobra.Command, args []string) string {
	if stdin, _ := cmd.Flags().GetBool("stdin"); stdin {
		return cli.SourceStdin
	}
	if len(args) > 0 {
		return args[0]
	}
	return cli.SourceClipboard
}

// captureOnce performs a single capture: resolves input → builds request →
// POSTs to /api/v1/analyze → prints job ID → optionally waits for completion.
//
// ctx threads through to the HTTP request so a SIGINT during --every loops
// cancels the in-flight POST instead of blocking on the client timeout.
func captureOnce(ctx context.Context, cmd *cobra.Command, args []string) error {
	// Refuse a bad --llm-timeout before reading stdin or the clipboard,
	// so a usage error consumes no input.
	callTimeout, err := llmTimeout(cmd)
	if err != nil {
		return err
	}
	if callTimeout > 0 {
		if raw, _ := cmd.Flags().GetBool("raw"); raw {
			return output.UsageError(llmTimeoutRawMsg)
		}
		if inbox, _ := cmd.Flags().GetBool("inbox"); inbox {
			// No job runs at capture time; the timeout would be dropped.
			return output.UsageError("--llm-timeout does not apply with --inbox: no model call runs until triage")
		}
	}

	content, source, err := resolveCaptureInput(cmd, args)
	if err != nil {
		return err
	}

	// --source overrides the auto-detected source string. Operators use
	// it to pin pipeline detection (e.g. --source /vault/notes/file.md
	// when the actual content arrived via --stdin). Empty value keeps
	// the auto-detected source from resolveCaptureInput.
	if override, _ := cmd.Flags().GetString("source"); override != "" {
		source = override
	}

	retry, err := retryOption(cmd)
	if err != nil {
		return err
	}
	client, err := newDpkmsClient(cmd, captureTimeout, retry)
	if err != nil {
		return err
	}

	contentType, _ := cmd.Flags().GetString("type")
	pipeline, _ := cmd.Flags().GetString("pipeline")
	rawMode, _ := cmd.Flags().GetBool("raw")
	noFanout, _ := cmd.Flags().GetBool("no-fanout")
	noDedup, _ := cmd.Flags().GetBool("no-dedup")
	sourceKey, _ := cmd.Flags().GetString("source-key")
	hints, err := parseHintList(listFlag(cmd, "hint", ""))
	if err != nil {
		return err
	}
	mentions, err := parseMentionList(listFlag(cmd, "mention", ""))
	if err != nil {
		return err
	}
	profile := activeProfileName(cmd)
	note, _ := cmd.Flags().GetString("note")
	wait, _ := cmd.Flags().GetBool("wait")
	inbox, _ := cmd.Flags().GetBool("inbox")
	stance, _ := cmd.Flags().GetString("stance")
	idemKey := submissionKey(cmd)

	// Build request body. Server-side JSON contract uses `hints`
	// and `mentions` arrays — both are caller-asserted user inputs that
	// merge with auto-extracted entries during pipeline execution.
	wireContent, contentEncoding := contentenc.Encode(content)
	reqBody := map[string]any{
		"content":         wireContent,
		"type":            contentType,
		"pipeline":        pipeline,
		"source":          source,
		"raw":             rawMode,
		"no_fanout":       noFanout,
		"force":           noDedup,
		"source_key":      sourceKey,
		"idempotency_key": idemKey,
	}
	if stance != "" {
		reqBody["stance"] = stance
	}
	if contentEncoding != "" {
		reqBody["content_encoding"] = contentEncoding
	}
	if len(hints) > 0 {
		reqBody["hints"] = hints
	}
	if profile != "" {
		reqBody["profile"] = profile
	}
	if note != "" {
		reqBody["note"] = note
	}
	if len(mentions) > 0 {
		reqBody["mentions"] = mentions
	}
	expiresAt, expiryScope, err := resolveCaptureExpiry(cmd, time.Now())
	if err != nil {
		return err
	}
	if expiresAt != nil {
		reqBody["expires_at"] = expiresAt.Format(time.RFC3339)
		if expiryScope != "" {
			reqBody["expiry_scope"] = expiryScope
		}
	}
	encryptFlag, _ := cmd.Flags().GetBool("encrypt")
	encryptScope, _ := cmd.Flags().GetString("encrypt-scope")
	encryptScope = strings.TrimSpace(encryptScope)
	if encryptFlag || encryptScope != "" {
		reqBody["encrypt"] = true
		if encryptScope != "" {
			reqBody["encrypt_scope"] = encryptScope
		}
	}

	if callTimeout > 0 {
		reqBody["llm_timeout"] = callTimeout.String()
	}

	if inbox {
		// The inbox endpoint takes no content_encoding: binary would
		// reach it as U+FFFD. Refuse rather than store a corrupt copy.
		if contentEncoding != "" {
			return fmt.Errorf("binary content is not supported with --inbox; capture it without --inbox")
		}
		return postInboxCapture(ctx, client, inboxCapture{
			content: content, source: source, contentType: contentType, hints: hints, mentions: mentions,
			expiresAt: expiresAt, expiryScope: expiryScope, encrypt: encryptFlag || encryptScope != "", encryptScope: encryptScope,
			idempotencyKey: idemKey, stance: stance,
		}, cmd)
	}

	resend, err := noReplayBody(reqBody)
	if err != nil {
		return err
	}
	var result dpkmsclient.AnalyzeResult
	if err := client.Do(ctx, dpkmsclient.Request{Method: http.MethodPost, Path: "/api/v1/analyze", Body: reqBody, Resend: resend}, &result); err != nil {
		return err
	}
	if endedStatus(result.Status) {
		return keptFailed(ctx, client, keptAnswer{JobID: result.JobID, Status: result.Status, Dedup: result.Deduplicated != "", Bypass: true})
	}
	// A raw capture is stored before the answer: no job to report or poll.
	if result.JobID == "" {
		printSettledObject(result.ObjectID, rawMode)
		return nil
	}
	if result.Deduplicated != "" {
		printDedupNote(cmd.ErrOrStderr(), result.JobID, result.DuplicateAgeS, true)
	}
	if err := printJobAnswer(result); err != nil {
		return err
	}

	if wait {
		return waitForCaptureJob(ctx, client, result.JobID)
	}
	return nil
}

// postInboxCapture POSTs to /api/v1/inbox (the CaptureInbox handler) instead
// of /api/v1/analyze. The endpoint accepts a different body shape (no
// `tag`/`pipeline`/`raw`; uses `inbox_note` + `hints` instead of `tag`).
//
// --wait is intentionally ignored on this path: the inbox endpoint does NOT
// enqueue a job — it only stores the object in inbox state for later triage
// (svc.CaptureToInbox). There is no job to poll.
// inboxCapture is what capture --inbox sends.
type inboxCapture struct {
	content, source, contentType string
	hints, mentions              []string
	expiresAt                    *time.Time
	expiryScope                  string
	encrypt                      bool
	encryptScope                 string
	// idempotencyKey dedupes a retried note: a replay answers the first
	// inbox object.
	idempotencyKey string
	stance         string
}

func postInboxCapture(ctx context.Context, client *dpkmsclient.Client, in inboxCapture, cmd *cobra.Command) error {
	body := map[string]any{
		"content":         in.content,
		"type":            in.contentType,
		"source":          in.source,
		"mentions":        in.mentions,
		"idempotency_key": in.idempotencyKey,
	}
	if in.stance != "" {
		body["stance"] = in.stance
	}
	hints := in.hints
	if in.expiresAt != nil {
		body["expires_at"] = in.expiresAt.Format(time.RFC3339)
		if in.expiryScope != "" {
			body["expiry_scope"] = in.expiryScope
		}
	}
	if in.encrypt {
		body["encrypt"] = true
		if in.encryptScope != "" {
			body["encrypt_scope"] = in.encryptScope
		}
	}
	if note, _ := cmd.Flags().GetString("note"); note != "" {
		body["inbox_note"] = note
	}
	if len(hints) > 0 {
		body["hints"] = hints
	}
	// --profile partitions the inbox item to a focus profile.
	if profile := activeProfileName(cmd); profile != "" {
		body["profile"] = profile
	}
	var obj map[string]any
	if err := client.Post(ctx, "/api/v1/inbox", body, &obj); err != nil {
		return err
	}
	if id, ok := obj["id"].(string); ok && id != "" {
		fmt.Printf("Inbox object: %s\n", id)
	} else {
		fmt.Println("Inbox object stored")
	}
	return nil
}

// resolveCaptureInput picks the input source:
//   - --stdin       read from os.Stdin
//   - positional    URL, file path, or literal string
//   - (none)        fall back to clipboard
//
// The returned source string mirrors `ctxt analyze`'s convention:
// "stdin" / "argument" / "clipboard" / "file" / <url>.
func resolveCaptureInput(cmd *cobra.Command, args []string) (content, source string, err error) {
	stdin, _ := cmd.Flags().GetBool("stdin")
	if stdin {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return "", "", fmt.Errorf("read stdin: %w", err)
		}
		return string(data), cli.SourceStdin, nil
	}

	if len(args) > 0 {
		raw := strings.Join(args, " ")
		// Treat http(s) URLs as URL captures: pass through the raw URL as
		// content; service.Analyze auto-detects type=url and uses the URL
		// as the job source.
		if u, perr := url.Parse(strings.TrimSpace(raw)); perr == nil && (u.Scheme == "http" || u.Scheme == "https") {
			return strings.TrimSpace(raw), strings.TrimSpace(raw), nil
		}
		// File path?
		if info, statErr := os.Stat(raw); statErr == nil && !info.IsDir() {
			data, err := os.ReadFile(raw)
			if err != nil {
				return "", "", fmt.Errorf("read file %q: %w", raw, err)
			}
			// Send the absolute path as `source` so the server's
			// pipeline detector chain can fire both extension-based
			// detectors (foo.png → image.ocr) AND prefix-based ones
			// (/vault/notes/... → watch.file). The earlier
			// "file:<path>" prefix broke the latter. Resolution
			// failure falls back to the raw path the operator typed.
			abs, absErr := filepath.Abs(raw)
			if absErr != nil {
				abs = raw
			}
			return string(data), abs, nil
		}
		// Literal string.
		return raw, cli.SourceArgument, nil
	}

	// Clipboard fallback.
	if clipboard.Unsupported || os.Getenv("CTXT_NO_CLIPBOARD") != "" {
		return "", "", fmt.Errorf("no input provided and clipboard is unsupported")
	}
	c, err := clipboard.ReadAll()
	if err != nil || c == "" {
		return "", "", fmt.Errorf("no input provided (use a positional source, --stdin, or copy something to the clipboard)")
	}
	fmt.Fprintln(os.Stderr, "Using content from clipboard...")
	return c, cli.SourceClipboard, nil
}

// waitForCaptureJob polls /api/v1/jobs/<id> on the instance that accepted
// the capture until terminal status. Mirrors
// cmd/dpkms/cmd/pipeline.go::waitForJob's contract.
func waitForCaptureJob(ctx context.Context, client *dpkmsclient.Client, jobID string) error {
	for {
		var job struct {
			Status string `json:"status"`
			Error  string `json:"error,omitempty"`
		}
		if err := client.Get(ctx, "/api/v1/jobs/"+url.PathEscape(jobID), nil, &job); err != nil {
			return fmt.Errorf("poll job %s: %w", jobID, err)
		}
		switch job.Status {
		case string(storage.JobCompleted):
			return nil
		case string(storage.JobFailed):
			return fmt.Errorf("job %s failed: %s", jobID, job.Error)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}
