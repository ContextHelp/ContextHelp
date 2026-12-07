package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	gohttp "net/http"
	"net/url"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/cli/cliformat"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/spf13/cobra"
	kitcli "hop.top/kit/go/console/cli"
	"hop.top/kit/go/console/output"
)

var feedCmd = &cobra.Command{
	Use:   "feed",
	Short: "Manage RSS/Atom feeds",
	Long: `Add, list, sync, and remove feed subscriptions.

Examples:
  # Add a feed
  ctxt feed add https://example.com/feed.xml

  # Add a feed with pipeline and language overrides
  ctxt feed add https://example.com/feed.xml --pipeline text.short --language fr

  # Update a feed's collection settings
  ctxt feed set feed_12345678 --language en-US

  # List all feeds
  ctxt feed list

  # Sync a feed by ID
  ctxt feed sync feed_12345678

  # Sync a feed by URL
  ctxt feed sync https://example.com/feed.xml

  # Remove a feed
  ctxt feed delete feed_12345678 --confirm-token=<sha>`,
}

var feedAddCmd = &cobra.Command{
	Use:   "add <url>",
	Short: "Subscribe to a feed",
	Long:  `Add a new RSS or Atom feed subscription.`,
	Args:  cobra.ExactArgs(1),
	RunE:  runFeedAdd,
}

var feedListCmd = &cobra.Command{
	Use:   "list",
	Short: "List feed subscriptions",
	Long:  `List all RSS/Atom feed subscriptions with their current status.`,
	RunE:  runFeedList,
}

var feedSyncCmd = &cobra.Command{
	Use:   "sync <url-or-id>",
	Short: "Trigger a feed sync",
	Long:  `Trigger an immediate sync of a feed subscription, named by its URL or ID.`,
	Args:  cobra.ExactArgs(1),
	RunE:  runFeedSync,
}

var feedRemoveCmd = &cobra.Command{
	Use:   "delete <url-or-id>",
	Short: "Remove a feed subscription",
	Long:  "Remove an RSS/Atom feed subscription by URL or ID.\n\n" + cliconv.DestructiveTokenHelp,
	Args:  cobra.ExactArgs(1),
	RunE:  runFeedRemove,
}

func init() {
	rootCmd.AddCommand(feedCmd)

	feedCmd.AddCommand(feedAddCmd)
	feedCmd.AddCommand(feedListCmd)
	feedCmd.AddCommand(feedSyncCmd)
	feedCmd.AddCommand(feedRemoveCmd)

	cliconv.WithSideEffect(feedAddCmd, cliconv.SideEffectWrite)
	cliconv.WithExamples(feedAddCmd, []cliconv.Example{
		{Title: "Subscribe to a feed", Command: "ctxt feed add https://example.com/feed.xml"},
		{Title: "Subscribe to a YouTube channel with backfill", Command: "ctxt feed add https://www.youtube.com/@example --backfill 20"},
		{Title: "Preview selective episodes before subscribing", Command: `ctxt feed add https://www.youtube.com/@example --episodes=-5 --dry-run`},
		{Title: "Subscribe and ingest only matching episodes", Command: `ctxt feed add https://example.com/podcast.xml --episodes "7d.. sleep"`},
		{Title: "Run its items through one pipeline", Command: "ctxt feed add https://example.com/feed.xml --pipeline text.short"},
		{Title: "Set a language hint", Command: "ctxt feed add https://example.com/feed.xml --language fr"},
		{Title: "Use a specific dpkms server", Command: "ctxt feed add https://example.com/feed.xml --server https://dpkms.example.net"},
	})
	cliconv.WithNextSteps(feedAddCmd, []cliconv.NextStep{
		{When: "on success", Suggest: "ctxt feed sync <feed-id>", Reason: "trigger an immediate first sync"},
		{When: "after a few minutes", Suggest: "ctxt feed list", Reason: "confirm the new feed reached active status"},
	})
	cliconv.WithSideEffect(feedListCmd, cliconv.SideEffectRead)
	cliconv.WithExamples(feedListCmd, []cliconv.Example{
		{Title: "List feed subscriptions", Command: "ctxt feed list"},
		{Title: "Filter by status", Command: "ctxt feed list --status active"},
	})
	cliconv.WithSideEffect(feedSyncCmd, cliconv.SideEffectWrite)
	cliconv.WithExamples(feedSyncCmd, []cliconv.Example{
		{Title: "Sync by feed ID", Command: "ctxt feed sync feed_12345678"},
		{Title: "Sync by feed URL", Command: "ctxt feed sync https://example.com/feed.xml"},
		{Title: "Preview selective episodes on sync", Command: "ctxt feed sync feed_12345678 --episodes=-5 --dry-run"},
		{Title: "Backfill selected episodes by range", Command: "ctxt feed sync feed_12345678 --episodes 1-3,7"},
	})
	cliconv.WithNextSteps(feedSyncCmd, []cliconv.NextStep{
		{When: "on success", Suggest: "ctxt job status <sync-job-id>", Reason: "follow the spawned sync job to completion"},
	})
	cliconv.WithSideEffect(feedRemoveCmd, cliconv.SideEffectDestructive)
	// 12fcc strict-gate: feed delete drops the subscription record on
	// the dpkms server; opt into kit's typed-token confirmation flow.
	cliconv.WithDestructiveToken(feedRemoveCmd)
	cliconv.WithExamples(feedRemoveCmd, []cliconv.Example{
		{Title: "Remove a feed by ID", Command: "ctxt feed delete feed_12345678 --confirm-token=<sha>"},
		{Title: "Remove a feed by URL", Command: "ctxt feed delete https://example.com/feed.xml --confirm-token=<sha>"},
	})
	cliconv.WithNextSteps(feedRemoveCmd, []cliconv.NextStep{
		{When: "after delete", Suggest: "ctxt feed list", Reason: "verify the subscription no longer appears"},
	})

	// feed add flags
	feedAddCmd.Flags().Int("backfill", 0, "backfill up to N recent videos for a YouTube channel or playlist")
	feedAddCmd.Flags().String("episodes", "", "selective episode spec (e.g. -10, 10, 1-3,7, 2025-05-12, 7d.., '\"sleep\"')")

	// feed sync flags
	feedSyncCmd.Flags().String("episodes", "", "selective episode spec (e.g. -10, 10, 1-3,7, 2025-05-12, 7d.., '\"sleep\"')")

	// feed list flags
	// NOTE: --output is owned by kit's persistent global flag set; the
	// inherited flag is resolved through cmd.Flags() at read time, so
	// no local re-registration is required (12fcc local-global rule).
	feedListCmd.Flags().String("status", "", "filter by status (active|paused|error)")

	// feed delete flags
}

// feedsPath is the dpkms feed subscription collection.
const feedsPath = "/api/v1/feeds"

// feedResponse represents a single feed returned by the API.
type feedResponse struct {
	ID       string `json:"id"`
	URL      string `json:"url"`
	Status   string `json:"status"`
	LastSync string `json:"last_sync"`
}

func runFeedAdd(cmd *cobra.Command, args []string) error {
	feedURL := args[0]
	backfill, _ := cmd.Flags().GetInt("backfill")
	episodes, _ := cmd.Flags().GetString("episodes")
	episodes = strings.TrimSpace(episodes)
	dryRun := kitcli.IsDryRun(cmd)

	if backfill < 0 {
		return output.UsageError("--backfill must be >= 0")
	}
	if backfill > 0 && episodes != "" {
		return output.UsageError("cannot combine --backfill and --episodes")
	}
	client, err := newDpkmsClient(cmd, 0)
	if err != nil {
		return err
	}

	body := map[string]any{"url": feedURL}
	if settings := feedSettingsBody(cmd); len(settings) > 0 {
		body["settings"] = settings
	}
	if p := explicitProfileName(cmd); p != "" {
		body["profile"] = p
	}
	if backfill > 0 {
		body["backfill"] = backfill
	}
	if episodes != "" {
		body["episodes"] = episodes
	}
	if dryRun {
		body["dry_run"] = true
	}

	var result dpkmsclient.FeedCreateResult
	if err := client.Post(cmd.Context(), feedsPath, body, &result); err != nil {
		return fmt.Errorf("add feed: %w", err)
	}

	formatFlag, _ := cmd.Flags().GetString("format")
	if formatFlag == formatJSON || isJSONOutput() {
		return outputJSON(cmd.OutOrStdout(), result)
	}
	if result.DryRun {
		printEpisodePreview(cmd, result.Matched, result.TotalCandidates, result.DateLookups, result.DateLookupCapped, result.Note)
		return nil
	}

	feedID := ""
	if result.Feed != nil {
		feedID = result.ID
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Feed ID: %s\n", feedID)
	if result.Backfill != nil {
		fmt.Fprintf(cmd.OutOrStdout(), "Backfill: %d enqueued, %d deduplicated (%d total)\n",
			result.Backfill.Enqueued, result.Backfill.Deduplicated, result.Backfill.Total)
	}
	if result.DateLookups > 0 {
		fmt.Fprintf(cmd.OutOrStdout(), "Date lookups: %d\n", result.DateLookups)
	}
	if result.Note != "" {
		fmt.Fprintf(cmd.OutOrStdout(), "Note: %s\n", result.Note)
	}
	return nil
}

func runFeedList(cmd *cobra.Command, args []string) error {
	client, err := newDpkmsClient(cmd, 0)
	if err != nil {
		return err
	}
	statusFilter, _ := cmd.Flags().GetString("status")

	feeds, err := listFeeds(cmd.Context(), client, statusFilter)
	if err != nil {
		return err
	}

	// Read --format from the cobra persistent flag directly (kit owns
	// the flag at the root). isJSONOutput() reads from viper, which
	// callers may have reset between command invocations, but the
	// cobra flag value reflects the parsed command line either way.
	formatFlag, _ := cmd.Flags().GetString("format")
	if formatFlag == formatJSON || isJSONOutput() {
		return outputJSON(cmd.OutOrStdout(), map[string]any{"feeds": feeds})
	}

	fr := make([]feedRow, 0, len(feeds))
	for _, f := range feeds {
		fr = append(fr, feedRow(f))
	}
	if cliformat.Rows() {
		return cliformat.DispatchRows(cmd, cmd.OutOrStdout(), fr)
	}

	headers := []string{"ID", "URL", "STATUS", "LAST SYNC"}
	rows := make([][]string, 0, len(fr))
	for _, f := range fr {
		rows = append(rows, []string{f.ID, f.URL, statusStyle(f.Status), f.LastSync})
	}
	printTable(cmd.OutOrStdout(), headers, rows)
	return nil
}

// feedRow is the row shape `feed list` projects for table, csv and text.
type feedRow struct {
	ID       string `table:"ID"`
	URL      string `table:"URL"`
	Status   string `table:"Status"`
	LastSync string `table:"Last Sync"`
}

func runFeedSync(cmd *cobra.Command, args []string) error {
	client, err := newDpkmsClient(cmd, 0)
	if err != nil {
		return err
	}
	feedID, err := resolveFeedTarget(cmd.Context(), client, args[0])
	if err != nil {
		return err
	}

	episodes, _ := cmd.Flags().GetString("episodes")
	episodes = strings.TrimSpace(episodes)
	dryRun := kitcli.IsDryRun(cmd)

	result, err := client.SyncFeed(cmd.Context(), feedID, dpkmsclient.FeedSyncRequest{
		Episodes: episodes,
		DryRun:   dryRun,
	})
	if err != nil {
		return fmt.Errorf("sync feed %s: %w", feedID, err)
	}

	formatFlag, _ := cmd.Flags().GetString("format")
	if formatFlag == formatJSON || isJSONOutput() {
		return outputJSON(cmd.OutOrStdout(), result)
	}
	if result.DryRun {
		printEpisodePreview(cmd, result.Matched, result.TotalCandidates, result.DateLookups, result.DateLookupCapped, result.Note)
		return nil
	}
	if episodes != "" {
		fmt.Fprintf(cmd.OutOrStdout(), "Selective sync: %d enqueued, %d deduplicated (%d matched of %d)\n",
			result.Enqueued, result.Deduplicated, len(result.Matched), result.TotalCandidates)
		if result.DateLookups > 0 {
			fmt.Fprintf(cmd.OutOrStdout(), "Date lookups: %d\n", result.DateLookups)
		}
		if result.Note != "" {
			fmt.Fprintf(cmd.OutOrStdout(), "Note: %s\n", result.Note)
		}
		return nil
	}
	if result.JobID != "" {
		fmt.Fprintf(cmd.OutOrStdout(), "Sync job: %s\n", result.JobID)
		return nil
	}

	fmt.Fprintf(cmd.OutOrStdout(), "Feed %s sync triggered\n", feedID)
	return nil
}

func printEpisodePreview(cmd *cobra.Command, matched []dpkmsclient.EpisodeMatch, total, dateLookups int, dateCapped bool, note string) {
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "Dry run: %d matched of %d episodes (no feeds or jobs created)\n", len(matched), total)
	if dateLookups > 0 {
		suffix := ""
		if dateCapped {
			suffix = " (cap reached)"
		}
		fmt.Fprintf(out, "Date lookups: %d%s\n", dateLookups, suffix)
	}
	if note != "" {
		fmt.Fprintf(out, "Note: %s\n", note)
	}
	if len(matched) == 0 {
		return
	}
	headers := []string{"TITLE", "PUBLISHED", "SOURCE KEY", "STATUS"}
	const episodeStatusNew = "new"
	rows := make([][]string, 0, len(matched))
	for _, m := range matched {
		st := episodeStatusNew
		if m.AlreadyStored {
			st = "stored"
		}
		rows = append(rows, []string{m.Title, m.Published, m.SourceKey, st})
	}
	printTable(out, headers, rows)
}

func runFeedRemove(cmd *cobra.Command, args []string) error {
	target := args[0]
	client, err := newDpkmsClient(cmd, 0)
	if err != nil {
		return err
	}

	feedID, err := resolveFeedTarget(cmd.Context(), client, target)
	if err != nil {
		return err
	}

	req := dpkmsclient.Request{Method: gohttp.MethodDelete, Path: feedsPath + "/" + url.PathEscape(feedID)}
	if err := client.Do(cmd.Context(), req, nil); err != nil {
		return fmt.Errorf("remove feed %s: %w", feedID, err)
	}

	fmt.Printf("Feed %s removed\n", feedID)
	return nil
}

// listFeeds fetches the feed subscriptions, optionally filtered by
// status. The list arrives bare or wrapped as {"feeds": [...]}.
func listFeeds(ctx context.Context, client *dpkmsclient.Client, status string) ([]feedResponse, error) {
	var q url.Values
	if status != "" {
		q = url.Values{"status": {status}}
	}
	var raw json.RawMessage
	if err := client.Get(ctx, feedsPath, q, &raw); err != nil {
		return nil, fmt.Errorf("list feeds: %w", err)
	}
	var feeds []feedResponse
	if err := json.Unmarshal(raw, &feeds); err != nil {
		var wrapper struct {
			Feeds []feedResponse `json:"feeds"`
		}
		if err2 := json.Unmarshal(raw, &wrapper); err2 != nil {
			return nil, fmt.Errorf("parse feed list: %w", err)
		}
		feeds = wrapper.Feeds
	}
	return feeds, nil
}

// resolveFeedTarget returns the feed ID a <url-or-id> operand names: an
// http(s) URL is looked up among the subscriptions, anything else is the
// ID itself.
func resolveFeedTarget(ctx context.Context, client *dpkmsclient.Client, target string) (string, error) {
	if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
		return resolveFeedID(ctx, client, target)
	}
	return target, nil
}

// resolveFeedID returns the ID of the subscription whose URL is feedURL,
// from the server's feed list; no match is an error.
func resolveFeedID(ctx context.Context, client *dpkmsclient.Client, feedURL string) (string, error) {
	feeds, err := listFeeds(ctx, client, "")
	if err != nil {
		return "", err
	}
	for _, f := range feeds {
		if f.URL == feedURL {
			return f.ID, nil
		}
	}
	return "", fmt.Errorf("no feed found with URL %s", feedURL)
}
