package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	gohttp "net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/cli"
	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"hop.top/kit/go/console/output"
)

var analyzeCmd = &cobra.Command{
	Use:   "analyze [content]",
	Short: "Enqueue content for ingestion",
	Long: `Analyze enqueues content into the ingestion pipeline.

This does not run pipelines directly; the worker (dpkms serve) handles execution.
The content goes only to the one dpkms instance ctxt resolves (--server,
--instance, CTXT_INSTANCE, the current instance, then server.urls).
When nothing answers there the command exits 70; when the
instance rejects the token it exits 5. Nothing is queued locally and no
other instance is tried.

Content can be provided as:
  - Command argument: ctxt analyze "some text"
  - Stdin: echo "text" | ctxt analyze
  - File: ctxt analyze --file path/to/file.txt
  - Clipboard: ctxt analyze (if no argument, stdin, or file is provided)

Examples:
  # Analyze text with hints and mentions
  echo "Fix signup flow" | ctxt analyze --type text --hint "ux,bad" --mention "@ui.best-practice"

  # Analyze an image
  ctxt analyze --file screenshot.png --type image --mention "@ui.layout"

  # Analyze a URL with a focus profile
  ctxt analyze https://example.com --type url --profile growth

  # Use clipboard content
  ctxt analyze

  # Wait for job completion
  ctxt analyze --wait

It prints the Job ID of the enqueued job. A --raw submission is stored
(or, under a known --source-key, updated) before the command returns and
prints its Object ID instead; there is no job, so --wait returns at once.
A duplicate dropped by duplicates.policy also prints the stored object's ID.

Re-submitting under a stored --source-key updates that object. When the
pipeline derives the object from the text it is given and the text
differs from the stored body, the body is replaced in place (same object
ID): everything derived from the old body is cleared (summaries,
sections, step tags and mentions, step graph, step metadata, embeddings)
and the new body is derived by the steps this instance can run (none
that needs a missing LLM; embeddings are recomputed by a manual
"ctxt embeddings migrate --to <model>"). The same content again only applies --note, --data,
--hint and --mention. With --raw the new body is stored as a raw capture
(status raw; an archived, discarded or inbox object keeps its status),
the derived output cleared. Binary content never replaces a body.
Concurrent keyed jobs are unordered: the last writer wins. A URL or feed (whatever
--type), a container export, a binary capture and an encrypted object
keep the stored body; a held object, one with a captured original, and a
differing body over an encrypted object are refused.`,
	RunE: RunAnalyze,
}

func init() {
	rootCmd.AddCommand(analyzeCmd)
	cliconv.WithSideEffect(analyzeCmd, cliconv.SideEffectWrite)
	cliconv.WithExamples(analyzeCmd, []cliconv.Example{
		{Title: "Analyze text from an argument", Command: "ctxt analyze \"Fix signup flow\""},
		{Title: "Analyze text from stdin with hints", Command: "echo \"draft note\" | ctxt analyze --hint research"},
		{Title: "Analyze a URL and wait for the job", Command: "ctxt analyze https://example.com --type url --wait"},
	})
	cliconv.WithNextSteps(analyzeCmd, []cliconv.NextStep{
		{When: "on success", Suggest: "ctxt job status <job-id>", Reason: "track the enqueued job"},
		{When: "after enrichment completes", Suggest: "ctxt find <topic>", Reason: "discover related items"},
	})
	// "analyze" is not in kit's defaultIdempotency table. Each invocation
	// is one logical submission with its own idempotency key: running the
	// command twice is two submissions and mints two jobs.
	cliconv.WithIdempotency(analyzeCmd, cliconv.IdempotencyConditional)

	// Register flags on analyzeCmd for `ctxt analyze --help`.
	analyzeCmd.Flags().String("type", objectTypeText, "input type (text|url|image|audio|video|feed|auto)")
	analyzeCmd.Flags().StringP("file", "f", "", "read input from file")
	analyzeCmd.Flags().StringArray("hint", nil, hintFlagUsage)
	analyzeCmd.Flags().StringArray("mention", nil, mentionFlagUsage)
	analyzeCmd.Flags().String("pipeline", "", "force specific pipeline")
	analyzeCmd.Flags().String("language", "", "input language override")
	analyzeCmd.Flags().String("translate", "", "translation mode (none to skip)")
	analyzeCmd.Flags().Bool("raw", false, "disable AI; store raw knowledge object")
	analyzeCmd.Flags().Bool("no-fanout", false, "skip post-ingest fan-out enrichment")
	analyzeCmd.Flags().Bool("no-dedup", false, "skip duplicate detection")
	analyzeCmd.Flags().String("source-key", "", "stable source identity (youtube:<id>, Slack ts, ...); a repeat updates the stored object; a changed text body replaces it in place")
	analyzeCmd.Flags().String("note", "", "free-form text stored with the object, e.g. a transcript (@file reads a file, @@ starts a literal @)")
	analyzeCmd.Flags().String("data", "", "structured JSON object stored as object metadata, inline or @file (max 256 KiB)")
	analyzeCmd.Flags().Bool("wait", false, "block until job completes")
	analyzeCmd.Flags().String("stance", "", "the owner's stance: "+storage.StanceNames())
	addMaxRetriesFlag(analyzeCmd)
	addEnqueueLLMTimeoutFlag(analyzeCmd)

	// Mirror flags on rootCmd (local, not persistent) so `ctxt <content> --type url` works
	// without leaking these flags into every subcommand's help.
	rootCmd.Flags().String("type", objectTypeText, "input type (text|url|image|audio|video|feed|auto)")
	rootCmd.Flags().StringP("file", "f", "", "read input from file")
	rootCmd.Flags().StringArray("hint", nil, hintFlagUsage)
	rootCmd.Flags().StringArray("mention", nil, mentionFlagUsage)
	rootCmd.Flags().String("pipeline", "", "force specific pipeline")
	rootCmd.Flags().String("language", "", "input language override")
	rootCmd.Flags().String("translate", "", "translation mode (none to skip)")
	rootCmd.Flags().Bool("raw", false, "disable AI; store raw knowledge object")
	rootCmd.Flags().Bool("no-fanout", false, "skip post-ingest fan-out enrichment")
	rootCmd.Flags().Bool("no-dedup", false, "skip duplicate detection")
	rootCmd.Flags().String("source-key", "", "stable source identity (youtube:<id>, Slack ts, ...); a repeat updates the stored object; a changed text body replaces it in place")
	rootCmd.Flags().String("note", "", "free-form text stored with the object, e.g. a transcript (@file reads a file, @@ starts a literal @)")
	rootCmd.Flags().String("data", "", "structured JSON object stored as object metadata, inline or @file (max 256 KiB)")
	rootCmd.Flags().Bool("wait", false, "block until job completes")
	rootCmd.Flags().String("stance", "", "the owner's stance: "+storage.StanceNames())
	addMaxRetriesFlag(rootCmd)
	addEnqueueLLMTimeoutFlag(rootCmd)

	// Bind viper keys: RunAnalyze reads from cmd.Flags() directly, so viper bindings
	// here are for config-file fallback only (flag values take precedence via cmd.Flags()).
	viper.BindPFlag("analyze.type", analyzeCmd.Flags().Lookup("type"))
	viper.BindPFlag("analyze.file", analyzeCmd.Flags().Lookup("file"))
	viper.BindPFlag("analyze.hint", analyzeCmd.Flags().Lookup("hint"))
	viper.BindPFlag("analyze.mention", analyzeCmd.Flags().Lookup("mention"))
	viper.BindPFlag("analyze.note", analyzeCmd.Flags().Lookup("note"))
	viper.BindPFlag("analyze.data", analyzeCmd.Flags().Lookup("data"))
	viper.BindPFlag("analyze.pipeline", analyzeCmd.Flags().Lookup("pipeline"))
	viper.BindPFlag("analyze.language", analyzeCmd.Flags().Lookup("language"))
	viper.BindPFlag("analyze.translate", analyzeCmd.Flags().Lookup("translate"))
	viper.BindPFlag("analyze.raw", analyzeCmd.Flags().Lookup("raw"))
	viper.BindPFlag("analyze.wait", analyzeCmd.Flags().Lookup("wait"))
}

// flagString reads a string flag from cmd.Flags(), falling back to viper.
func flagString(cmd *cobra.Command, name, viperKey string) string {
	if f := cmd.Flags().Lookup(name); f != nil && f.Changed {
		v, _ := cmd.Flags().GetString(name)
		return v
	}
	return viper.GetString(viperKey)
}

// maxDataFlagBytes mirrors the server's limit on --data, so an oversized
// value fails here before it is sent.
const maxDataFlagBytes = service.MaxAnalyzeDataBytes

// noteFlag resolves --note: its value, the contents of the file named
// after a leading @, or a literal text starting with @ written @@.
func noteFlag(cmd *cobra.Command) (string, error) {
	v := flagString(cmd, "note", "analyze.note")
	switch {
	case strings.HasPrefix(v, "@@"):
		return v[1:], nil
	case strings.HasPrefix(v, "@"):
		b, err := os.ReadFile(v[1:])
		if err != nil {
			return "", output.UsageError(fmt.Sprintf("--note: %v", err))
		}
		return string(b), nil
	}
	return v, nil
}

// dataFlag resolves --data to a JSON object: the value inline, or the
// file named after a leading @. Anything but an object, or one over the
// size limit, is a usage error.
func dataFlag(cmd *cobra.Command) (map[string]any, error) {
	v := strings.TrimSpace(flagString(cmd, "data", "analyze.data"))
	if v == "" {
		return nil, nil
	}
	raw := []byte(v)
	if strings.HasPrefix(v, "@") {
		b, err := os.ReadFile(v[1:])
		if err != nil {
			return nil, output.UsageError(fmt.Sprintf("--data: %v", err))
		}
		raw = b
	}
	if len(raw) > maxDataFlagBytes {
		return nil, output.UsageError(fmt.Sprintf("--data: %d bytes, the limit is %d", len(raw), maxDataFlagBytes))
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, output.UsageError(fmt.Sprintf("--data: want a JSON object: %v", err))
	}
	return data, nil
}

func RunAnalyze(cmd *cobra.Command, args []string) error {
	// Flag values that can be refused fail before any instance is probed.
	validMentions, err := parseMentionList(listFlag(cmd, "mention", "analyze.mention"))
	if err != nil {
		return err
	}
	note, err := noteFlag(cmd)
	if err != nil {
		return err
	}
	data, err := dataFlag(cmd)
	if err != nil {
		return err
	}

	// The one instance this invocation talks to (see resolveEndpoint).
	retry, err := retryOption(cmd)
	if err != nil {
		return err
	}
	client, _, err := enqueueClient(cmd, retry)
	if err != nil {
		return err
	}

	var content string
	var source string

	// Determine input source.
	file := flagString(cmd, "file", "analyze.file")
	if file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return fmt.Errorf("failed to read file: %w", err)
		}
		content = string(data)
		source = cli.SourceFile
	} else {
		var err error
		content, source, err = cli.GetInput(args)
		if err != nil {
			return err
		}
	}

	if source == cli.SourceClipboard {
		fmt.Fprintf(os.Stderr, "Using content from clipboard...\n")
	}

	// Resolve --raw flag (present on both analyzeCmd and rootCmd).
	rawMode := false
	if f := cmd.Flags().Lookup("raw"); f != nil && f.Changed {
		rawMode, _ = cmd.Flags().GetBool("raw")
	} else {
		rawMode = viper.GetBool("analyze.raw")
	}

	// Resolve --no-fanout flag.
	noFanout := false
	if f := cmd.Flags().Lookup("no-fanout"); f != nil && f.Changed {
		noFanout, _ = cmd.Flags().GetBool("no-fanout")
	}

	noDedup := false
	if f := cmd.Flags().Lookup("no-dedup"); f != nil && f.Changed {
		noDedup, _ = cmd.Flags().GetBool("no-dedup")
	}

	sourceKey := flagString(cmd, "source-key", "analyze.source_key")

	// ship `--mention "@client.acme" --mention "@project.foo"` through to
	// the server so user-asserted mentions become real edges + entity rows
	// (handled by service.Analyze + jobs/worker.go). The CLI flag is
	// --mention; the server-side JSON field is still `mentions`.
	userMentions := validMentions

	// ship `--hint research,ux` (repeatable, CSV) through to the
	// server as a JSON array. service.Analyze pre-populates draft.Tags
	// with Source:"user"; the auto-tagger merges with these rather
	// than overwriting.
	userHints, err := parseHintList(listFlag(cmd, "hint", ""))
	if err != nil {
		return err
	}

	// --llm-timeout bounds each model call of this job; the server
	// applies the same 1s-2h range.
	callTimeout, err := llmTimeout(cmd)
	if err != nil {
		return err
	}
	if callTimeout > 0 && rawMode {
		return output.UsageError(llmTimeoutRawMsg)
	}

	// Use actual source value; "argument"/"stdin"/"clipboard"/"file" are not
	// fetchable URLs — downstream steps (url_fetcher) must validate before use.
	reqSource := source

	req := dpkmsclient.AnalyzeRequest{
		Content:   content,
		Type:      flagString(cmd, "type", "analyze.type"),
		Pipeline:  flagString(cmd, "pipeline", "analyze.pipeline"),
		Source:    reqSource,
		Raw:       rawMode,
		NoFanout:  noFanout,
		Force:     noDedup,
		SourceKey: sourceKey,
		// the active profile attributes what analyze submits.
		Profile:  activeProfileName(cmd),
		Mentions: userMentions,
		Hints:    userHints,
		Note:     note,
		Data:     data,
		Stance:   flagString(cmd, "stance", "analyze.stance"),
		// --idempotency-key, else a fresh key: one run is one submission,
		// resent under the same key.
		IdempotencyKey: submissionKey(cmd),
	}
	if callTimeout > 0 {
		req.LLMTimeout = callTimeout.String()
	}

	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}

	// One request to the resolved instance. Its failure is final: exit 70
	// when nothing answered, 5 for a rejected token, 2 for a request the
	// instance refused (a 422 names the unrouted type or pipeline).
	res, err := client.AnalyzeSubmission(ctx, req)
	if err != nil {
		return err
	}
	if endedStatus(res.Status) {
		return keptFailed(ctx, client, keptAnswer{JobID: res.JobID, Status: res.Status, Dedup: res.Deduplicated != "", Bypass: true})
	}

	// A raw submission (or a duplicate the policy drops) settles on an
	// object without a job: there is no job to report or wait for.
	if res.JobID == "" {
		printSettledObject(res.ObjectID, rawMode)
		return nil
	}
	jobID := res.JobID
	if res.Deduplicated != "" {
		printDedupNote(cmd.ErrOrStderr(), jobID, res.DuplicateAgeS, true)
	}
	if err := printJobAnswer(res); err != nil {
		return err
	}

	// Resolve --wait flag (present on both analyzeCmd and rootCmd).
	wait := false
	if f := cmd.Flags().Lookup("wait"); f != nil && f.Changed {
		wait, _ = cmd.Flags().GetBool("wait")
	} else {
		wait = viper.GetBool("analyze.wait")
	}
	if !wait {
		return nil
	}

	// --wait was previously a no-op. The CLI returned the job ID
	// from POST /analyze and exited even when the job was never persisted,
	// so the user never learned the work was dropped. Poll GET /jobs/{id}
	// on the instance that accepted the enqueue and fail loudly if the ID
	// can't be located within a short window — that 404 is the canonical
	// "silently dropped" signal.
	return waitForJob(ctx, client, jobID)
}

// printJobAnswer prints the answer of a submission that names a job:
// under --format json the served result, else the job ID, and for a
// request merged into the earlier capture what it updated.
func printJobAnswer(res dpkmsclient.AnalyzeResult) error {
	if isJSONOutput() {
		return outputJSON(os.Stdout, res)
	}
	if res.Resubmit != "" {
		id := res.JobID
		if res.ObjectID != "" {
			id = res.ObjectID
		}
		printResubmit(os.Stdout, id, res.Updated)
	}
	fmt.Printf("Job ID: %s\n", res.JobID)
	return nil
}

// printSettledObject reports an object a submission settled on without a
// job. A raw object is not in a plain `ctxt list` (active objects only):
// the hint names the listing that shows it.
func printSettledObject(id string, raw bool) {
	fmt.Printf("Object ID: %s\n", id)
	if raw {
		fmt.Println("Raw objects are listed with: ctxt list --status raw")
	}
}

// waitForJob polls GET /api/v1/jobs/{id} on the instance that accepted the
// enqueue until the job reaches a terminal state, the context is cancelled,
// or pollTimeout elapses. If the job ID is not present in the queue within
// notFoundTimeout, return a clear error pointing at the silent-drop class
// of bug — the worker may have rejected the job before persistence.
func waitForJob(ctx context.Context, client *dpkmsclient.Client, jobID string) error {
	const (
		pollTimeout     = 5 * time.Minute
		notFoundTimeout = 5 * time.Second
		pollInterval    = 500 * time.Millisecond
	)

	ctx, cancel := context.WithTimeout(ctx, pollTimeout)
	defer cancel()

	path := "/api/v1/jobs/" + url.PathEscape(jobID)
	deadline404 := time.Now().Add(notFoundTimeout)

	for {
		var job struct {
			ID     string `json:"id"`
			Status string `json:"status"`
			Error  string `json:"error,omitempty"`
		}
		err := client.Get(ctx, path, nil, &job)
		var re *dpkmsclient.RemoteError
		switch {
		case ctx.Err() != nil:
			return fmt.Errorf("wait: timed out after %s polling for job %s", pollTimeout, jobID)
		case errors.As(err, &re) && re.StatusCode == gohttp.StatusNotFound:
			if time.Now().After(deadline404) {
				return fmt.Errorf(
					"error: job %s not found in queue after %s; the job may have been silently dropped — please report this",
					jobID, notFoundTimeout)
			}
			time.Sleep(pollInterval)
			continue
		case err != nil:
			return fmt.Errorf("wait for job %s: %w", jobID, err)
		}

		switch job.Status {
		case "done", string(storage.JobCompleted), "succeeded":
			fmt.Printf("Job %s: %s\n", jobID, job.Status)
			return nil
		case string(storage.JobFailed), "error":
			return fmt.Errorf("job %s failed: %s", jobID, job.Error)
		default:
			time.Sleep(pollInterval)
		}
	}
}
