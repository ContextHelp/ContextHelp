package cmd

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
)

var importBatchCmd = &cobra.Command{
	Use:   "batch",
	Short: "Import records from a file or directory",
	Long: `Import knowledge records from structured files or a directory of markdown files.

Supported file formats:
  - JSONL (.jsonl) — one JSON object per line
  - CSV  (.csv)   — comma-separated values
  - TSV  (.tsv)   — tab-separated values
  - Markdown (.md) — individual markdown documents (use --dir for batch)

Examples:
  # Import a JSONL file
  ctxt import batch --file records.jsonl

  # Dry-run import of a CSV file with column mappings
  ctxt import batch --file data.csv --map-content body --map-type kind --dry-run

  # Import all markdown files in a directory
  ctxt import batch --dir ./notes --format markdown

  # Check status of a batch import
  ctxt import batch status batch_12345678`,
	RunE: runImportBatch,
}

var importBatchStatusCmd = &cobra.Command{
	Use:   "status <batch-id>",
	Short: "Check the status of a batch import",
	Long:  `Retrieve the current status of an ongoing or completed batch import.`,
	Args:  cobra.ExactArgs(1),
	RunE:  runImportBatchStatus,
}

func init() {
	importCmd.AddCommand(importBatchCmd)
	importBatchCmd.AddCommand(importBatchStatusCmd)

	// batch flags
	importBatchCmd.Flags().String("file", "", "path to import file (JSONL, CSV, TSV)")
	importBatchCmd.Flags().String("dir", "", "directory to scan for markdown files")
	importBatchCmd.Flags().String("format", "", "file format: jsonl|csv|tsv|markdown (auto-detected from extension)")
	importBatchCmd.Flags().Bool("dry-run", false, "validate without importing (sends dry_run=true)")
	importBatchCmd.Flags().String("map-content", "", "column name to use as content (CSV/TSV imports)")
	importBatchCmd.Flags().String("map-type", "", "column name to use as type (CSV/TSV imports)")
	importBatchCmd.Flags().String("map-tags", "", "column name to use as tags (CSV/TSV imports)")

	// batch status flags

	// batch runs on its own as well as holding status: it imports like
	// every other `ctxt import <source>` leaf, so it declares the same tier.
	cliconv.WithSideEffect(importBatchCmd, cliconv.SideEffectWrite)
	cliconv.WithIdempotency(importBatchCmd, cliconv.IdempotencyConditional)

	cliconv.WithSideEffect(importBatchStatusCmd, cliconv.SideEffectRead)
	cliconv.WithIdempotency(importBatchStatusCmd, cliconv.IdempotencyYes)

	cliconv.WithExamples(importBatchStatusCmd, []cliconv.Example{
		{
			Title:   "Check a batch import status",
			Command: "ctxt import batch status batch_12345678",
		},
		{
			Title:   "Check status against a specific server",
			Command: "ctxt import batch status batch_12345678 --server https://dpkms.example.net",
		},
	})
}

// Import file formats besides markdown.
const (
	formatJSONL = "jsonl"
	formatCSV   = "csv"
	formatTSV   = "tsv"
)

// detectFormat returns the format string inferred from a filename extension.
func detectFormat(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jsonl":
		return formatJSONL
	case ".csv":
		return formatCSV
	case ".tsv":
		return formatTSV
	case ".md", ".markdown":
		return formatMarkdown
	default:
		return ""
	}
}

func runImportBatch(cmd *cobra.Command, args []string) error {
	dc, err := newDpkmsClient(cmd, 0)
	if err != nil {
		return err
	}
	filePath, _ := cmd.Flags().GetString("file")
	dirPath, _ := cmd.Flags().GetString("dir")
	format, _ := cmd.Flags().GetString("format")
	dryRun, _ := cmd.Flags().GetBool("dry-run")
	mapContent, _ := cmd.Flags().GetString("map-content")
	mapType, _ := cmd.Flags().GetString("map-type")
	mapTags, _ := cmd.Flags().GetString("map-tags")

	if filePath == "" && dirPath == "" {
		return fmt.Errorf("either --file or --dir is required")
	}
	if filePath != "" && dirPath != "" {
		return fmt.Errorf("--file and --dir are mutually exclusive")
	}

	if dirPath != "" {
		return runImportDir(cmdContext(cmd), dc, dirPath, dryRun)
	}

	return runImportFile(cmdContext(cmd), dc, filePath, format, dryRun, mapContent, mapType, mapTags)
}

func runImportFile(ctx context.Context, dc *dpkmsclient.Client, filePath, format string, dryRun bool, mapContent, mapType, mapTags string) error {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("read file: %w", err)
	}

	if format == "" {
		format = detectFormat(filePath)
	}
	if format == "" {
		return fmt.Errorf("cannot detect format from %q — use --format jsonl|csv|tsv|markdown", filePath)
	}

	payload := map[string]any{
		"content":  string(data),
		"format":   format,
		"dry_run":  dryRun,
		"filename": filepath.Base(filePath),
	}
	if mapContent != "" {
		payload["map_content"] = mapContent
	}
	if mapType != "" {
		payload["map_type"] = mapType
	}
	if mapTags != "" {
		payload["map_tags"] = mapTags
	}

	if !dryRun && format != formatMarkdown {
		return importInChunks(ctx, dc, filePath, string(data), format, payload)
	}

	var result map[string]any
	if err := dc.Post(ctx, "/api/v1/import", payload, &result); err != nil {
		return fmt.Errorf("import %s: %w", filepath.Base(filePath), err)
	}

	if dryRun {
		fmt.Printf("Dry-run complete (format: %s)\n", format)
		if count, ok := result["count"]; ok {
			fmt.Printf("Records found: %v\n", count)
		}
		return nil
	}

	if batchID, ok := result["batch_id"].(string); ok && batchID != "" {
		fmt.Printf("Batch ID: %s\n", batchID)
	}
	if count, ok := result["count"]; ok {
		fmt.Printf("Records queued: %v\n", count)
	}
	return nil
}

func runImportDir(ctx context.Context, dc *dpkmsclient.Client, dirPath string, dryRun bool) error {
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return fmt.Errorf("read directory: %w", err)
	}

	var mdFiles []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext == ".md" || ext == ".markdown" {
			mdFiles = append(mdFiles, filepath.Join(dirPath, e.Name()))
		}
	}

	if len(mdFiles) == 0 {
		return fmt.Errorf("no markdown files found in %s", dirPath)
	}

	if dryRun {
		fmt.Printf("Dry-run: found %d markdown files in %s\n", len(mdFiles), dirPath)
		for _, f := range mdFiles {
			fmt.Printf("  %s\n", filepath.Base(f))
		}
		return nil
	}

	var (
		success  int
		failed   int
		firstErr error
	)

	for _, f := range mdFiles {
		data, err := os.ReadFile(f)
		if err != nil {
			failed++
			if firstErr == nil {
				firstErr = err
			}
			continue
		}

		payload := map[string]any{
			"content":  string(data),
			"format":   formatMarkdown,
			"filename": filepath.Base(f),
			"dry_run":  false,
		}
		if err := dc.Post(ctx, "/api/v1/import", payload, nil); err != nil {
			failed++
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", filepath.Base(f), err)
			}
			continue
		}
		success++
	}

	fmt.Printf("Directory: %s\n", dirPath)
	fmt.Printf("Files processed: %d\n", len(mdFiles))
	fmt.Printf("Files imported: %d\n", success)
	if failed > 0 {
		fmt.Printf("Files failed: %d\n", failed)
	}

	if firstErr != nil {
		return fmt.Errorf("import failed for %d files (first error: %w)", failed, firstErr)
	}
	return nil
}

// batchStatusResponse represents the API response for a batch import status query.
type batchStatusResponse struct {
	ID        string `json:"id"`
	Status    string `json:"status"`
	Total     int    `json:"total"`
	Processed int    `json:"processed"`
	Failed    int    `json:"failed"`
	CreatedAt string `json:"created_at"`
}

func runImportBatchStatus(cmd *cobra.Command, args []string) error {
	batchID := args[0]
	dc, err := newDpkmsClient(cmd, 0)
	if err != nil {
		return err
	}

	var status batchStatusResponse
	if err := dc.Get(cmd.Context(), "/api/v1/import/"+url.PathEscape(batchID), nil, &status); err != nil {
		return fmt.Errorf("batch %s: %w", batchID, err)
	}

	if isJSONOutput() {
		return outputJSON(cmd.OutOrStdout(), status)
	}

	fmt.Printf("Batch: %s\n\n", status.ID)
	fmt.Printf("Status:     %s\n", statusStyle(status.Status))
	fmt.Printf("Total:      %d\n", status.Total)
	fmt.Printf("Processed:  %d\n", status.Processed)
	fmt.Printf("Failed:     %d\n", status.Failed)
	if status.CreatedAt != "" {
		fmt.Printf("Created:    %s\n", status.CreatedAt)
	}
	return nil
}

// importChunkRows is the most rows one import request carries: under
// the server's per-scope burst (120 a minute), so a chunk is admitted
// whole when the bucket is full.
const importChunkRows = 100

// importIdleRounds is how many requests in a row that admit nothing end
// an import.
const importIdleRounds = 3

// importSleep waits d or until ctx ends (a test replaces it).
var importSleep = func(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// importAnswer is the part of an import answer the chunk loop reads.
type importAnswer struct {
	BatchID         string `json:"batch_id"`
	Completed       int    `json:"completed"`
	Failed          int    `json:"failed"`
	NotAdmittedFrom *int   `json:"not_admitted_from"`
	RetryAfterS     int    `json:"retry_after_s"`
	NotAdmittedCode string `json:"not_admitted_code"`
}

// importInChunks sends a JSONL, CSV or TSV file at most importChunkRows
// rows per request. When the server admits only part of a request it
// answers where it stopped and when to send again: the loop waits that
// long and sends the rest from there, so nothing is dropped and nothing
// is sent twice. It stops after importIdleRounds requests in a row that
// admit nothing: exit 64 when the server was rate limiting, 6 when it
// was overloaded.
func importInChunks(ctx context.Context, dc *dpkmsclient.Client, filePath, data, format string, payload map[string]any) error {
	header, rows, err := importRows(data, format)
	if err != nil {
		return fmt.Errorf("read %s: %w", filepath.Base(filePath), err)
	}
	queued, failed, idle := 0, 0, 0
	for start := 0; start < len(rows); {
		end := min(start+importChunkRows, len(rows))
		chunk, err := encodeImportRows(header, rows[start:end], format)
		if err != nil {
			return fmt.Errorf("encode %s: %w", filepath.Base(filePath), err)
		}
		payload["content"] = chunk
		var ans importAnswer
		err = dc.Post(ctx, "/api/v1/import", payload, &ans)
		var wait time.Duration
		overloaded := false
		switch {
		case err != nil:
			ra, busy := dpkmsclient.RetryAfterOf(err)
			if !busy {
				return fmt.Errorf("import %s: %w", filepath.Base(filePath), err)
			}
			wait, overloaded = ra, isOverloaded(err)
			idle++
		default:
			if ans.BatchID != "" {
				fmt.Printf("Batch ID: %s\n", ans.BatchID)
			}
			queued += ans.Completed
			failed += ans.Failed
			if ans.NotAdmittedFrom == nil {
				start, idle = end, 0
				continue
			}
			from := max(*ans.NotAdmittedFrom, 0)
			if from == 0 {
				idle++
			} else {
				idle = 0
			}
			start += min(from, end-start)
			wait = time.Duration(ans.RetryAfterS) * time.Second
			overloaded = ans.NotAdmittedCode == "OVERLOADED"
		}
		if idle >= importIdleRounds {
			msg := fmt.Sprintf("server busy: retry after %ds; %d of %d records queued, resend from row %d",
				int(wait.Seconds()), queued, len(rows), start+1)
			if overloaded {
				return output.TransientError(msg)
			}
			return output.RateLimitedError(msg)
		}
		fmt.Fprintf(os.Stderr, "server busy: waiting %ds, then sending from row %d\n", int(wait.Seconds()), start+1)
		if err := importSleep(ctx, wait); err != nil {
			return err
		}
	}
	fmt.Printf("Records queued: %d\n", queued)
	if failed > 0 {
		fmt.Printf("Records failed: %d\n", failed)
	}
	return nil
}

// isOverloaded reports whether err is the server's 503.
func isOverloaded(err error) bool {
	var re *dpkmsclient.RemoteError
	return errors.As(err, &re) && re.StatusCode == http.StatusServiceUnavailable
}

// importRows splits a file into the rows the server counts: non-blank
// JSONL lines, or CSV/TSV data rows under their header.
func importRows(data, format string) (header []string, rows [][]string, err error) {
	switch format {
	case formatCSV, formatTSV:
		r := csv.NewReader(strings.NewReader(data))
		if format == formatTSV {
			r.Comma = '\t'
		}
		table, err := r.ReadAll()
		if err != nil || len(table) == 0 {
			return nil, nil, err
		}
		return table[0], table[1:], nil
	default:
		for _, line := range strings.Split(strings.TrimSpace(data), "\n") {
			if strings.TrimSpace(line) != "" {
				rows = append(rows, []string{line})
			}
		}
		return nil, rows, nil
	}
}

// encodeImportRows renders rows as one request's content.
func encodeImportRows(header []string, rows [][]string, format string) (string, error) {
	if format != formatCSV && format != formatTSV {
		lines := make([]string, len(rows))
		for i, r := range rows {
			lines[i] = r[0]
		}
		return strings.Join(lines, "\n") + "\n", nil
	}
	var b strings.Builder
	w := csv.NewWriter(&b)
	if format == formatTSV {
		w.Comma = '\t'
	}
	if err := w.Write(header); err != nil {
		return "", err
	}
	if err := w.WriteAll(rows); err != nil {
		return "", err
	}
	return b.String(), nil
}
