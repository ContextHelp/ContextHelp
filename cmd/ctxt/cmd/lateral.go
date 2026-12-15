// Package cmd hosts the ctxt CLI. lateral.go adds the `ctxt lateral`
// subcommand tree, the daemon entrypoint for the lateral discovery
// substrate.
//
// Subcommands:
//
//	ctxt lateral start         long-running daemon process
//	ctxt lateral status        not yet wired (returns daemon.ErrNotWired)
//	ctxt lateral config show   render the effective lateral.* config block
//
// The default action is `start` so `ctxt lateral` alone runs the daemon
// in the foreground.
package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	lateral "github.com/ideacrafterslabs/ctxt/internal/lateral"
	adapterbus "github.com/ideacrafterslabs/ctxt/internal/lateral/adapters/bus"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/apistore"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/authorx"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/autopromote"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/daemon"
	lateralfollow "github.com/ideacrafterslabs/ctxt/internal/lateral/follow"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/identity"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/materialize"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/strategies/identitykey"
	"github.com/ideacrafterslabs/ctxt/internal/safefetch"
)

// errLateralNotWired re-exports daemon.ErrNotWired so subcommand stubs
// surface the same sentinel CLI consumers grep on.
var errLateralNotWired = daemon.ErrNotWired

var lateralCmd = &cobra.Command{
	Use:   "lateral",
	Short: "Lateral discovery substrate (daemon)",
	Long: `lateral runs the lateral discovery substrate as a long-running
daemon. It subscribes to capture-pipeline events, dispatches strategies
through the registry, and emits candidates downstream.

The substrate is opt-in: each strategy is gated by config. Operators
turn families on via the strategies.<name>.enabled keys in the layered
config (system/user/project). See docs/ctxt/cli-lateral.md for the full
reference.

When invoked with no subcommand, ctxt lateral defaults to 'start'.`,
	RunE: runLateralStart,
}

var lateralStartCmd = &cobra.Command{
	Use:   "start",
	Short: "Start the lateral discovery daemon",
	Long: `start launches the lateral substrate in the foreground:
loads config, builds the strategy registry, wires kit collaborators
(bus, breaker, job engine), subscribes to capture events, and drives
the cold-cycle reaper. Stops on SIGINT / SIGTERM.

By default (--follow, default true) it follows a dpkms instance's event
stream for live captures and records author profiles on it, so an
instance must be configured the way every ctxt command finds one
(--server, config or ctxt instance); with --follow=false it runs with no
feed and needs none. A refused credential stops the daemon with exit 5;
an instance without an event stream is an error, not a retry loop.

Note: the daemon ships with stub adapters, wired only when the
corresponding strategy is gated on. Production deployments also wire
real LLM, GitHub, and platform clients via the lateral config.`,
	RunE: runLateralStart,
}

var lateralStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Query a running lateral daemon",
	Long: `status reports on a running daemon: registered strategies,
breaker state, recent reaper-cycle stats. Reads via the bus; the
daemon must be running. Currently returns daemon.ErrNotWired —
status reporting is part of the operational slice (P5 follow-on).`,
	RunE: runLateralStatus,
}

var lateralConfigCmd = &cobra.Command{
	Use:   "config",
	Short: "Inspect lateral configuration",
}

var lateralConfigShowCmd = &cobra.Command{
	Use:   "show",
	Short: "Print the effective lateral.* config block",
	Long: `show resolves the layered config (system/user/project + extras)
and prints the merged result. Useful for debugging gate decisions
("why isn't strategy X firing?").`,
	RunE: runLateralConfigShow,
}

func init() {
	rootCmd.AddCommand(lateralCmd)
	// `ctxt lateral` (no subcommand) defaults to `lateral start` — a
	// long-running foreground daemon. Mark the depth-1 leaf interactive
	// so the validator accepts it; deeper subcommands (start/status/
	// config show) are owned by a sibling subtree.
	cliconv.WithSideEffect(lateralCmd, cliconv.SideEffectInteractive)
	cliconv.WithExamples(lateralCmd, []cliconv.Example{
		{Title: "Run the daemon in the foreground", Command: "ctxt lateral"},
		{Title: "Run with an extra config layer", Command: "ctxt lateral start --lateral-config ./lateral.yaml"},
	})
	cliconv.WithNextSteps(lateralCmd, []cliconv.NextStep{
		{When: "to inspect the resolved config", Suggest: "ctxt lateral config show", Reason: "verify which strategies are gated on"},
		{When: "to query a running daemon", Suggest: "ctxt lateral status", Reason: "see registered strategies and breaker state"},
	})
	// "lateral" is not in kit's defaultIdempotency table; the daemon
	// holds open subscriptions and a poller loop, which is not a
	// replay-safe operation.
	cliconv.WithIdempotency(lateralCmd, cliconv.IdempotencyNo)

	// start: long-running foreground daemon; not replay-safe.
	cliconv.WithSideEffect(lateralStartCmd, cliconv.SideEffectInteractive)
	cliconv.WithIdempotency(lateralStartCmd, cliconv.IdempotencyNo)
	cliconv.WithExamples(lateralStartCmd, []cliconv.Example{
		{Title: "Start the lateral daemon", Command: "ctxt lateral start"},
		{Title: "Start with extra config", Command: "ctxt lateral start --lateral-config ./lateral.local.yaml"},
	})
	cliconv.WithNextSteps(lateralStartCmd, []cliconv.NextStep{
		{When: "in another shell", Suggest: "ctxt lateral status", Reason: "query the running daemon for registered strategies"},
		{When: "to inspect config", Suggest: "ctxt lateral config show", Reason: "see the merged config the daemon is using"},
	})
	// status: read-only query against a running daemon.
	cliconv.WithSideEffect(lateralStatusCmd, cliconv.SideEffectRead)
	cliconv.WithIdempotency(lateralStatusCmd, cliconv.IdempotencyYes)
	cliconv.WithExamples(lateralStatusCmd, []cliconv.Example{
		{Title: "Query a running daemon", Command: "ctxt lateral status"},
	})
	// config: intermediate group; mark hierarchical so the shape
	// validator accepts the depth-3 leaf below.
	cliconv.MarkHierarchical(lateralConfigCmd)
	// config show: read-only config resolution.
	cliconv.WithSideEffect(lateralConfigShowCmd, cliconv.SideEffectRead)
	cliconv.WithExamples(lateralConfigShowCmd, []cliconv.Example{
		{Title: "Print the effective config", Command: "ctxt lateral config show"},
		{Title: "Layer an extra config file", Command: "ctxt lateral config show --lateral-config ./lateral.local.yaml"},
	})

	lateralCmd.AddCommand(lateralStartCmd)
	lateralCmd.AddCommand(lateralStatusCmd)
	lateralCmd.AddCommand(lateralConfigCmd)
	lateralConfigCmd.AddCommand(lateralConfigShowCmd)

	// Stable flag surface; documented in docs/ctxt/cli-lateral.md.
	for _, c := range []*cobra.Command{lateralStartCmd, lateralConfigShowCmd} {
		c.Flags().String("lateral-config", "", "extra config file, the highest file layer; environment and flags win")
	}
	lateralStartCmd.Flags().String("worker-id", "", "worker identifier for the cold-cycle poller (default: lateral-daemon-default)")
	lateralStartCmd.Flags().Bool("follow", true, "follow the instance's event stream for live captures (--follow=false runs the daemon without a feed)")
	lateralStartCmd.Flags().Duration("poll-interval", 0, "cold-cycle poll interval (default: 5s)")
}

// loadOptionsFromCmd extracts the daemon LoadOptions from cobra
// flags. The single --lateral-config flag is appended as an extra
// layer (highest priority). System/User/Project paths come from
// the kit/cli-managed XDG resolution; for now we leave them empty
// and let extras + defaults drive behaviour.
func loadOptionsFromCmd(cmd *cobra.Command) daemon.LoadOptions {
	opts := daemon.LoadOptions{
		EnvPrefix: "CTXT_LATERAL",
	}
	if extra, _ := cmd.Flags().GetString("lateral-config"); extra != "" {
		opts.ExtraConfigPaths = []string{extra}
	}
	return opts
}

// newLateralBus builds the daemon's in-memory bus with kit's default
// topic enforcement (warn): a publish on a topic that breaks kit's
// grammar still goes out, and report is told about it.
func newLateralBus(report bus.ErrFunc) bus.Bus {
	return bus.New(bus.WithInvalidTopicReporter(report))
}

// runLateralStart is the daemon entrypoint. Loads config, builds an
// in-memory bus + registry (no adapters wired in v1 — they're plumbed
// per-strategy by operators), starts the lifecycle layer, and runs
// the cold-cycle poller until SIGINT/SIGTERM.
//
// Production wiring (LLM, GitHub, platforms) is delegated to operator
// configuration: each strategy panics loud at boot if its required
// deps aren't supplied. v1 ships with all strategies disabled by
// default so a fresh `ctxt lateral start` returns immediately on the
// poller loop without doing anything dangerous.
func runLateralStart(cmd *cobra.Command, _ []string) error {
	cfg, err := daemon.LoadConfig(loadOptionsFromCmd(cmd))
	if err != nil {
		return fmt.Errorf("lateral start: load config: %w", err)
	}

	// In-memory bus is the v1 default. Operators wiring kit's
	// network adapter, sqlite adapter, etc. extend cmd/ctxt/cmd/
	// lateral_wiring.go (P5 follow-on).
	b := newLateralBus(func(err error) {
		fmt.Fprintf(cmd.ErrOrStderr(), "lateral: invalid bus topic: %v\n", err)
	})
	defer func() { _ = b.Close(context.Background()) }()
	pub := adapterbus.New(b)

	// Build the registry. v1 default config = all strategies disabled
	// at registration time (jit cfg.Enabled=false; github default-on
	// requires an APIClient operators haven't wired); the resulting
	// registry is empty until adapters land.
	deps := daemon.Deps{Publisher: pub}
	if cfg.AuthorLookup {
		// Opt-in network fallback for authors a capture did not carry;
		// the guarded client refuses private-network destinations.
		deps.AuthorResolver = &authorx.HTTPResolver{Client: safefetch.Default().Client(15 * time.Second)}
	}
	if cfg.GitHub.EnableParent {
		// Operators must provide an APIClient via a custom build —
		// v1 daemon doesn't inject one. Fall back to disabling github
		// rather than panicking.
		cfg.GitHub.EnableParent = false
		cfg.GitHub.EnableGist = false
		cfg.GitHub.EnableSecurityAdvisory = false
		fmt.Fprintln(cmd.ErrOrStderr(),
			"lateral: github strategies disabled — APIClient wiring is a v1 follow-on")
	}
	reg, snap := daemon.Build(cfg, deps)
	fmt.Fprintf(cmd.OutOrStdout(),
		"lateral: registered strategies — github=%d roster=%d jit=%v\n",
		snap.GitHub, snap.Roster, snap.JIT)

	worker, _ := cmd.Flags().GetString("worker-id")
	pollIntv, _ := cmd.Flags().GetDuration("poll-interval")
	// With an event feed, candidates are recorded on the instance through
	// its API: an author already an entity becomes an edge, a new one a
	// probationary candidate. Only author profiles are recorded, as there
	// is no scoring stage yet.
	// The daemon logs its promotion decisions, retries and sweep failures
	// to its own stderr.
	dlog := slog.New(slog.NewTextHandler(cmd.ErrOrStderr(), nil))
	var sink lateral.CandidateSink
	var client *dpkmsclient.Client
	follow, _ := cmd.Flags().GetBool("follow")
	if follow {
		var cerr error
		if client, cerr = newDpkmsClient(cmd, dpkmsclient.DefaultTimeout); cerr != nil {
			return cerr
		}
		sink = materialize.NewSink(identity.NewResolver(apistore.Graph{C: client}), materialize.New(apistore.Store{C: client, PromoteAfter: cfg.Substrate.Lifecycle.PromoteAfterDiscoveries, Log: dlog})).
			WithFilter(func(c lateral.Candidate) bool { return identitykey.IsProfile(c.IdentityKey) })
	}
	// A promotion the add path could not finish (the instance was down) is
	// retried by a sweep on the poller's cadence.
	var sweep func(context.Context) error
	if client != nil {
		sweeper := &autopromote.Sweeper{Client: client, Threshold: cfg.Substrate.Lifecycle.PromoteAfterDiscoveries, Log: dlog}
		sweep = func(ctx context.Context) error { _, err := sweeper.Sweep(ctx); return err }
	}
	lc, err := daemon.NewLifecycle(daemon.LifecycleOptions{
		Sweep:        sweep,
		Log:          dlog,
		Bus:          b,
		Registry:     reg,
		Publisher:    pub,
		Sink:         sink,
		WorkerID:     worker,
		PollInterval: pollIntv,
	})
	if err != nil {
		return fmt.Errorf("lateral start: lifecycle: %w", err)
	}

	// Apply per-strategy gate + sampler from initial config.
	// Operators flip strategies live by editing the YAML
	// and sending SIGHUP; the goroutine below re-reads + re-applies
	// on each signal.
	lc.ApplyGate(cfg)
	lc.ApplySampler(cfg)

	ctx, cancel := signal.NotifyContext(cmdContext(cmd), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	// SIGHUP → reload + re-apply gate. Keeps the daemon's
	// per-strategy enable / kill-switch flags responsive.
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-hup:
				newCfg, lerr := daemon.LoadConfig(loadOptionsFromCmd(cmd))
				if lerr != nil {
					fmt.Fprintf(cmd.ErrOrStderr(), "lateral: SIGHUP reload failed: %v\n", lerr)
					continue
				}
				lc.ApplyGate(newCfg)
				lc.ApplySampler(newCfg)
				fmt.Fprintln(cmd.OutOrStdout(), "lateral: SIGHUP reload applied")
			}
		}
	}()

	if err := lc.Start(ctx); err != nil {
		return fmt.Errorf("lateral start: subscribe: %w", err)
	}
	defer lc.Stop()

	// Live captures arrive over the instance's event stream, the one
	// `ctxt events --follow` reads; the same endpoint and credential
	// selection as every other command applies.
	followErr := make(chan error, 1)
	if follow {
		go func() {
			if ferr := lateralfollow.Run(ctx, lateralfollow.Config{Source: client, Publish: b.Publish}); ferr != nil {
				fmt.Fprintf(cmd.ErrOrStderr(), "lateral: event stream: %v\n", ferr)
				followErr <- ferr
				cancel()
			}
		}()
	}

	fmt.Fprintln(cmd.OutOrStdout(), "lateral: daemon running — Ctrl-C to stop")
	runErr := lc.Run(ctx)
	// A feed that ended on an error (a refused credential, no event
	// stream) ends the daemon with that error and its exit code.
	select {
	case ferr := <-followErr:
		return ferr
	default:
	}
	if runErr != nil && !errors.Is(runErr, context.Canceled) {
		return fmt.Errorf("lateral start: poller: %w", runErr)
	}
	return nil
}

// runLateralStatus stays a stub — operational reads are P5 work.
func runLateralStatus(_ *cobra.Command, _ []string) error {
	return errLateralNotWired
}

// runLateralConfigShow renders the merged config block as JSON for
// operator triage. Uses the same loader the daemon uses, so what you
// see is what `lateral start` would consume.
func runLateralConfigShow(cmd *cobra.Command, _ []string) error {
	cfg, err := daemon.LoadConfig(loadOptionsFromCmd(cmd))
	if err != nil {
		return fmt.Errorf("lateral config show: %w", err)
	}
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	if err := enc.Encode(cfg); err != nil {
		return fmt.Errorf("lateral config show: encode: %w", err)
	}
	return nil
}
