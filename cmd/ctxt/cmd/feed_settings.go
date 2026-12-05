package cmd

import (
	"fmt"
	gohttp "net/http"
	"net/url"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
)

var feedSetCmd = &cobra.Command{
	Use:   "set <url-or-id>",
	Short: "Change a feed's collection settings",
	Long: `Change the settings of a feed's collection: the pipeline each item runs
and the language hint passed to downstream steps. A setting you leave out
keeps its value; an empty string clears it (--pipeline "" goes back to the
default item pipeline).`,
	Args: cobra.ExactArgs(1),
	RunE: runFeedSet,
}

// addFeedSettingsFlags registers the collection setting flags shared by
// `feed add` and `feed set`.
func addFeedSettingsFlags(c *cobra.Command) {
	f := c.Flags()
	f.String("pipeline", "", "pipeline each item of the feed runs (default: by content)")
	f.String("language", "", "BCP-47 language hint for items of the feed")
}

// feedSettingsBody is the request body of the settings flags the user gave,
// keyed as the API names them. A flag left out is absent; an empty string
// clears the setting.
func feedSettingsBody(cmd *cobra.Command) map[string]any {
	f := cmd.Flags()
	body := map[string]any{}
	for _, name := range []string{"pipeline", "language"} {
		if f.Changed(name) {
			v, _ := f.GetString(name)
			body[name] = v
		}
	}
	return body
}

func runFeedSet(cmd *cobra.Command, args []string) error {
	body := feedSettingsBody(cmd)
	if len(body) == 0 {
		return output.UsageError("nothing to change: give at least one of --pipeline, --language")
	}
	client, err := newDpkmsClient(cmd, 0)
	if err != nil {
		return err
	}
	feedID, err := resolveFeedTarget(cmd.Context(), client, args[0])
	if err != nil {
		return err
	}

	var result map[string]any
	req := dpkmsclient.Request{
		Method: gohttp.MethodPatch,
		Path:   feedsPath + "/" + url.PathEscape(feedID) + "/settings",
		Body:   body,
	}
	if err := client.Do(cmd.Context(), req, &result); err != nil {
		return fmt.Errorf("update feed %s settings: %w", feedID, err)
	}

	fmt.Fprintf(cmd.OutOrStdout(), "Feed %s settings updated\n", feedID)
	return nil
}

func init() {
	feedCmd.AddCommand(feedSetCmd)
	addFeedSettingsFlags(feedSetCmd)
	addFeedSettingsFlags(feedAddCmd)

	cliconv.WithSideEffect(feedSetCmd, cliconv.SideEffectWrite)
	cliconv.WithIdempotency(feedSetCmd, cliconv.IdempotencyYes)
	cliconv.WithExamples(feedSetCmd, []cliconv.Example{
		{Title: "Run every item through one pipeline", Command: "ctxt feed set feed_12345678 --pipeline text.short"},
		{Title: "Set a feed language hint", Command: "ctxt feed set feed_12345678 --language fr-CA"},
		{Title: "Go back to the default item pipeline", Command: `ctxt feed set feed_12345678 --pipeline ""`},
	})
	cliconv.WithNextSteps(feedSetCmd, []cliconv.NextStep{
		{When: "on success", Suggest: "ctxt feed sync <feed-id>", Reason: "sync the feed so new items use the settings"},
	})
}
