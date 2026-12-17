package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/cli/jobstats"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/service"
)

var jobStatsCmd = &cobra.Command{
	Use:   "stats",
	Short: "Show the job queue and what admission refused (owner only)",
	Long: `Show the instance's job counts, its pending queue against the limit,
the provider breakers, and the last hour of admission: work admitted,
repeats answered with their first job, and requests refused for rate or
queue size. The busiest principals and URL hosts are listed too.

Stats cover every tenant, so only the instance owner is answered; any
other caller is refused (exit 5).

Examples:
  ctxt job stats
  ctxt job stats --format json`,
	Args: cobra.NoArgs,
	RunE: runJobStats,
}

func init() {
	jobCmd.AddCommand(jobStatsCmd)
	cliconv.WithSideEffect(jobStatsCmd, cliconv.SideEffectRead)
	cliconv.WithIdempotency(jobStatsCmd, cliconv.IdempotencyYes)
	cliconv.WithExamples(jobStatsCmd, []cliconv.Example{
		{Title: "Show job and admission stats", Command: "ctxt job stats"},
	})
	cliconv.WithNextSteps(jobStatsCmd, []cliconv.NextStep{
		{When: "if jobs failed", Suggest: "ctxt job list --state failed", Reason: "see which ones and why"},
	})
}

func runJobStats(cmd *cobra.Command, _ []string) error {
	client, err := newDpkmsClient(cmd, dpkmsclient.DefaultTimeout)
	if err != nil {
		return err
	}
	var stats service.JobStats
	if err := client.JobStats(cmd.Context(), &stats); err != nil {
		return fmt.Errorf("job stats: %w", err)
	}
	if isJSONOutput() {
		return outputJSON(cmd.OutOrStdout(), stats)
	}
	jobstats.Write(cmd.OutOrStdout(), stats)
	return nil
}
