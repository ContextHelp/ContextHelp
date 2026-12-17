package cmd

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/cli/jobstats"
	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// jobStatsLiveTimeout bounds the ask to the running server; past it the
// command answers from the store alone.
const jobStatsLiveTimeout = 3 * time.Second

var jobsStatsCmd = &cobra.Command{
	Use:   "stats",
	Short: "Show the job queue and what admission refused",
	Long: `Show job counts, the pending queue against its limit, the provider
breakers and the last hour of admission.

Breakers and the hour's counts live in the running server's memory: the
command asks the configured server (--server-url, server.urls) for them.
When no server answers, it prints what the store holds and says
"live counters: no running server" (JSON: "live": false).

Examples:
  dpkms job stats
  dpkms job stats --format json`,
	Args: cobra.NoArgs,
	RunE: runJobsStats,
}

func init() {
	jobsCmd.AddCommand(jobsStatsCmd)
	cliconv.WithSideEffect(jobsStatsCmd, cliconv.SideEffectRead)
}

func runJobsStats(cmd *cobra.Command, _ []string) error {
	stats, err := jobStatsLiveOrStore(cmd)
	if err != nil {
		return err
	}
	if isJSONOutput() {
		return outputJSON(cmd.OutOrStdout(), stats)
	}
	jobstats.Write(cmd.OutOrStdout(), stats)
	return nil
}

// jobStatsLiveOrStore is the running server's stats when one answers,
// else the store's, not live.
func jobStatsLiveOrStore(cmd *cobra.Command) (service.JobStats, error) {
	parent := cmd.Context()
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, jobStatsLiveTimeout)
	defer cancel()
	stats, answered, err := newEndpointClient(serverEndpoint()).JobStats(ctx)
	if answered {
		if err != nil {
			return service.JobStats{}, fmt.Errorf("job stats: %w", err)
		}
		return stats, nil
	}
	svc, cleanup, err := newService(cmd)
	if err != nil {
		return service.JobStats{}, err
	}
	defer cleanup()
	stats, err = svc.JobStats(asSystem(context.Background()))
	if err != nil {
		return service.JobStats{}, fmt.Errorf("job stats: %w", err)
	}
	return stats, nil
}
