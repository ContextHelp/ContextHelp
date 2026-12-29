package cmd

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	gohttp "net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/huh"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/ideacrafterslabs/ctxt/internal/browser"
	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/federation"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pidfile"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/remind"
	grpcserver "github.com/ideacrafterslabs/ctxt/internal/server/grpc"
	httpserver "github.com/ideacrafterslabs/ctxt/internal/server/http"
	"github.com/ideacrafterslabs/ctxt/internal/server/stack"
	wsserver "github.com/ideacrafterslabs/ctxt/internal/server/ws"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/indexsig"
	"github.com/ideacrafterslabs/ctxt/internal/storage/postgres"
	"github.com/ideacrafterslabs/ctxt/internal/storage/sqlite"
	"github.com/ideacrafterslabs/ctxt/internal/upgrade"

	"hop.top/kit/go/console/output"
	kitbus "hop.top/kit/go/runtime/bus"
)

var serveCmd = &cobra.Command{
	Use:     "serve",
	Aliases: []string{"start"},
	Short:   "Start background worker and API server",
	Long: `Start the dPKMS server which includes:
  - Background job worker for processing ingestion pipelines
  - REST API server for HTTP access
  - gRPC API server for high-performance access

The worker processes jobs enqueued by 'ctxt analyze' and executes
the configured pipelines to create knowledge objects.

SIGHUP reloads the profile section of the configuration ('dpkms reload'
sends it and reports the outcome); it does not stop the server. A serve
started in a terminal keeps running when the terminal closes: use
'dpkms reboot' to restart it and 'dpkms shutdown' (or 'dpkms stop') to
end it. With the pod runner, serve does not watch SIGHUP.

Examples:
  # Start with default settings
  dpkms serve

  # Start as a background daemon
  dpkms serve --daemon

  # Start with custom ports
  dpkms serve --port 8080 --grpc-port 9090

  # Throwaway instance: every listener on an OS-assigned port
  dpkms serve --port 0 --grpc-port 0 --cookie-bridge-port 0

  # Start with more workers
  dpkms serve --workers 8

  # Allow remote connections
  dpkms serve --public

  # Protected instance kept on this computer only
  dpkms serve --bind loopback

  # Use specific profile
  dpkms serve --profile founder

  # Named instance (required when running multiple instances)
  dpkms serve --name work
  dpkms serve --name personal --port 8081`,
	RunE: runServe,
}

func init() {
	rootCmd.AddCommand(serveCmd)

	// Long-running session-bound daemon. Kit refuses --dry-run on this
	// tier with a specific "no batch boundary" diagnostic.
	cliconv.WithSideEffect(serveCmd, cliconv.SideEffectInteractive)

	// Server flags
	serveCmd.Flags().String("name", "", "instance name (URI-safe slug, e.g. 'work'); defaults to DB basename")
	serveCmd.Flags().Int("port", config.DefaultServerPort, "HTTP port (overrides server.port and CH_SERVER_PORT)")
	serveCmd.Flags().Int("grpc-port", config.DefaultGRPCPort, "gRPC port (overrides server.grpc_port and CH_GRPC_PORT)")
	serveCmd.Flags().Int("cookie-bridge-port", config.DefaultCookieBridgePort,
		"browser-extension cookie bridge port, loopback only (overrides server.cookie_bridge_port and CH_COOKIE_BRIDGE_PORT)")
	serveCmd.Flags().Int("workers", config.DefaultServerWorkers,
		"number of worker threads (overrides server.workers and "+config.EnvDPKMSWorkers+")")
	serveCmd.Flags().Bool("public", false, "allow remote connections")
	serveCmd.Flags().String("bind", "",
		"where the HTTP and gRPC listeners bind: loopback or all; all needs a protected or public instance (overrides server.bind and CH_SERVER_BIND)")
	serveCmd.Flags().String("profile", "", "default focus profile (overrides profile.default and "+config.EnvProfile+")")
	serveCmd.Flags().String("steps-path", "", "path to external steps directory (overrides steps.path)")
	serveCmd.Flags().Bool("dev", false, "enable CORS for the Vite dev server at http://localhost:5173 (overrides server.dev)")
	serveCmd.Flags().Duration("reminder-interval", config.DefaultReminderInterval,
		"how often to check for due reminders (overrides server.reminder_interval)")
	serveCmd.Flags().Bool("daemon", false, "run as background daemon (detach from terminal)")
	serveCmd.Flags().Bool("strict-permissions", false,
		"refuse to start a protected or public instance whose database, WAL, sidecars or blob directory other users can read")
	serveCmd.Flags().Bool("strict-sharing", false,
		"answer 500 instead of stripping when the visibility backstop finds data outside a shared viewer's visibility")
	serveCmd.Flags().String("runner", "", "daemon runner: local (default) or pod (overrides daemon.runner)")
	serveCmd.Flags().String("pod", "", "existing pod name for --runner pod (overrides daemon.pod.name)")
	serveCmd.Flags().Bool("stop-on-exit", false, "with --runner pod, shut down the remote dpkms on interrupt instead of leaving it running")

	// No flag is bound to viper: serve reads its settings from cfg, a
	// passed flag overriding (see resolveServeSettings, serveListenSpecs).
}

// Listener bind addresses: loopbackHost for a private instance, the
// cookie bridge and server.bind: loopback; allInterfacesHost for
// server.bind: all, the protected and public default.
const (
	loopbackHost      = "127.0.0.1"
	allInterfacesHost = "0.0.0.0"
)

// serveBindHost is the address the HTTP and gRPC listeners of an
// instance with effective access class access bind. It refuses every
// interface on a private instance, which has no inbound auth.
func serveBindHost(srv config.ServerConfig, access string) (string, error) {
	mode := srv.EffectiveBind(access)
	if err := config.CheckBind(mode, access); err != nil {
		return "", err
	}
	if mode == config.BindAll {
		return allInterfacesHost, nil
	}
	return loopbackHost, nil
}

// resolveServeAccess resolves the effective access class of the
// instance (--public folded in) and the address its HTTP and gRPC
// listeners bind. A passed --bind replaces c.Server.Bind before either
// is resolved; a value other than loopback or all is a usage error.
// It runs before any resource is opened or listener bound.
func resolveServeAccess(flags *pflag.FlagSet, c *config.Config) (access, host string, err error) {
	if flags.Changed("bind") {
		mode, _ := flags.GetString("bind")
		if mode != config.BindLoopback && mode != config.BindAll {
			e := output.UsageError(fmt.Sprintf("unknown --bind %q (want %s or %s)", mode, config.BindLoopback, config.BindAll))
			e.SuggestedFix = "pass --bind loopback or --bind all"
			return "", "", e
		}
		c.Server.Bind = mode
	}
	public, _ := flags.GetBool("public")
	access, err = stack.ResolveInboundAuth(c, public)
	if err != nil {
		return "", "", err
	}
	host, err = serveBindHost(c.Server, access)
	if err != nil {
		return "", "", fmt.Errorf("config: %w", err)
	}
	return access, host, nil
}

func runServe(cmd *cobra.Command, args []string) error {
	// Opt-in pod runner decision runs before --daemon re-exec, storage lock,
	// or listener binding. When runner=local, pod is never probed or invoked.
	if handled, err := maybeRunServePod(cmd, args, defaultDpkmsPodDeps); handled || err != nil {
		return err
	}

	// Opt-in pod job executor preflight (project-layer check + pod detection
	// only when jobs.executor=pod). Runs before locks/listeners so missing pod
	// or forbidden project config fails fast.
	installJobExecutor, err := prepareJobExecutor(cfg, defaultJobExecDeps)
	if err != nil {
		return err
	}

	// --daemon: re-exec self in background, detached from terminal.
	if daemon, _ := cmd.Flags().GetBool("daemon"); daemon {
		return daemonize()
	}

	// SIGHUP reloads the config once the watch below registers; until
	// then it is dropped, never left to end a starting serve.
	holdReloadSignal()

	// Resolve instance name: flag > derive from DB basename.
	instanceName, err := resolveInstanceName(cmd)
	if err != nil {
		return err
	}

	// The start default profile: --profile, else the start picker when
	// the config names none. profile.default itself reloads.
	startProfile := startDefaultProfile(cmd.Flags(), cfg.Profile, isTTY(), pickStartProfile)
	cfgOpts, err := config.LoadOptions(binName, "", cfgPaths, cfgOverrides)
	if err != nil {
		return err
	}

	settings := resolveServeSettings(cmd.Flags(), cfg)
	if err := settings.validate(); err != nil {
		return err
	}
	workers := settings.workers
	public, _ := cmd.Flags().GetBool("public")
	strictSharing, _ := cmd.Flags().GetBool("strict-sharing")
	reminderInterval := settings.reminderInterval

	// Resolve the access class and check server.auth before any
	// resource is initialized: a protected/public instance with a
	// broken auth config refuses to start rather than exposing an open
	// listener. The HTTP and gRPC bind address (--bind, else
	// server.bind, else by access class) is checked against the
	// resolved class here too: every interface needs a protected or
	// public instance. Whether an owner credential exists is checked
	// against the registry once storage is open (stack.Build).
	access, bind, err := resolveServeAccess(cmd.Flags(), cfg)
	if err != nil {
		return err
	}
	if cfg.Server.Access == "" && (public || cfg.Server.Public) {
		fmt.Println("note: --public/server.public is deprecated shorthand for server.access: public; set server.access explicitly")
	}
	if access != config.AccessPrivate {
		fmt.Printf("Inbound auth: %s (%s access)\n", strings.Join(cfg.Server.Auth.EffectiveMethods(), ", "), access)
	}

	// 1. Init storage, under the database lock: held until serve
	// returns (the kernel drops it if the process dies), it refuses a
	// second serve or a restore on this database.
	lockCtx := cmd.Context()
	if lockCtx == nil {
		lockCtx = context.Background()
	}
	dbLock, err := acquireServeLock(lockCtx, cfg, instanceName)
	if err != nil {
		return err
	}
	defer func() { _ = dbLock.Release() }()
	// A protected/public instance records its class beside the
	// database before opening it, so direct opens stay refused once
	// serve stops; then the file-mode preflight.
	if err := recordServeAccess(os.Stderr, cfg, instanceName, access, ""); err != nil {
		return err
	}
	strictPerms, _ := cmd.Flags().GetBool("strict-permissions")
	if err := checkServePermissions(os.Stderr, cfg, access, strictPerms); err != nil {
		return err
	}
	_, dbPath := serveStorageTarget(cfg)
	driver, keyProvider, err := openServeStorageWithKeys(context.Background(), cfg)
	if err != nil {
		return err
	}
	fmt.Println("Storage initialized")

	// 2. Browser automation daemon (optional).
	var browserMgr *browser.Manager
	var browserClient *browser.Client
	if cfg.Browser.Enabled {
		browserMgr = browser.NewManager(cfg.Browser)
		if err := browserMgr.Start(context.Background()); err != nil {
			return fmt.Errorf("browser daemon: %w", err)
		}
		defer func() {
			if err := browserMgr.Stop(); err != nil {
				fmt.Fprintf(os.Stderr, "warning: browser daemon stop: %v\n", err)
			}
		}()
		browserClient = browserMgr.Client()
		fmt.Printf("IBR browser daemon on port %d\n", browserMgr.Port())
	}

	// 3. Cross-process event bus hub. The policy engine subscribes to
	// it, so it exists before the stack. Remote apps (aps, tlc) connect
	// to /ws/bus to share events.
	auth, ok := kitbus.AuthFromEnv("DPKMS_BUS_TOKEN", "BUS_TOKEN")
	if !ok {
		return fmt.Errorf("bus auth: set BUS_TOKEN or DPKMS_BUS_TOKEN env var")
	}
	hubBus := kitbus.New()
	hubNet := kitbus.NewNetworkAdapter(hubBus,
		kitbus.WithAuth(auth),
	)
	defer func() {
		_ = hubNet.Close()
		_ = hubBus.Close(context.Background())
	}()

	// 4. Get steps path.
	stepsPath := settings.stepsPath
	if stepsPath == "" {
		homeDir, _ := os.UserHomeDir()
		stepsPath = homeDir + "/.config/contexthelp/steps"
	}

	// 5. Upgrade-state manager (ADR-070 §5). Its in-memory state feeds
	// /healthz and the upgrade header on /api/v1 responses, which the CLI
	// banners read. It still writes the shadow file next to the pidfiles,
	// though nothing reads it any more; RunDir errors just disable it.
	var upgradeMgr *upgrade.Manager
	if runDir, runDirErr := config.RunDir(dataDir()); runDirErr == nil {
		upgradeMgr = upgrade.NewManager(filepath.Join(runDir, "upgrade-state.json"))
	} else {
		upgradeMgr = upgrade.NewManager("")
	}

	// /healthz reports the binary's compiled version + serve start time.
	healthProbes := httpserver.HealthzProbes{
		Version: version,
		Started: time.Now(),
		Upgrade: func(_ context.Context) *httpserver.UpgradeSnapshot {
			return httpserver.NewUpgradeSnapshot(upgradeMgr.Snapshot())
		},
	}

	// 5a. Init federation worker set. Cycle detection runs here; an
	// invalid topology fails serve before any port is bound (US-0318 AC).
	fedSet, err := federation.New(*cfg, storage.System(driver))
	if err != nil {
		return fmt.Errorf("federation: %w", err)
	}
	if n := fedSet.Len(); n > 0 {
		fmt.Printf("Federation: %d async target(s) configured\n", n)
	}

	// 5b. Bind every listener once, before the stack (the Host
	// allowlist names the port actually bound), the pidfile or any
	// background goroutine, and hand each bound listener to its server.
	// Nothing probes a port and re-binds it later: two instances started
	// together can no longer both be told a port is free. Ports the
	// operator set (flag, CH_* env var or config file) are bound exactly
	// or serve fails; built-in defaults fall back to an OS-assigned port.
	// The deferred close releases every port on an early return; after a
	// server has taken its listener the extra Close is a no-op.
	lns, err := acquireListeners(os.Stderr, serveListenSpecs(cmd.Flags(), cfg.Server, bind))
	if err != nil {
		return err
	}
	defer closeListeners(lns)
	httpLn, grpcLn, cookieLn := lns[0], lns[1], lns[2]
	port, grpcPort := listenerPort(httpLn), listenerPort(grpcLn)
	cookieBridgePort := listenerPort(cookieLn)
	addr := httpLn.Addr().String()
	if err := recordServeAccess(os.Stderr, cfg, instanceName, access, addr); err != nil {
		fmt.Fprintf(os.Stderr, "warning: could not record the daemon address in the access marker: %v\n", err)
	}
	grpcBind := grpcLn.Addr().String()
	cookieBridgeAddr := cookieLn.Addr().String()
	// The bridge binds loopback whatever the access class, so it gets the
	// private rule: loopback names on the port it actually bound, nothing
	// else.
	cookieBridgeHosts, err := stack.HostAllowlist(config.AccessPrivate, cookieBridgePort, nil)
	if err != nil {
		return fmt.Errorf("cookie bridge hosts: %w", err)
	}

	// 6. Request-serving stack: queue, pipeline runtime, search engine,
	// event bus, policy engine, service, watcher manager, security
	// emitter, entitlement gate and HTTP router. The in-process test
	// server builds the same stack.
	embResolver := newEmbeddingResolver()
	st, err := stack.Build(stack.Inputs{
		Config:              cfg,
		Driver:              driver,
		KeyProvider:         keyProvider,
		Access:              access,
		PolicyBus:           hubBus,
		Embeddings:          embResolver,
		Browser:             browserClient,
		StepsPath:           stepsPath,
		ConfigPath:          resolveConfigPath(),
		ConfigOptions:       &cfgOpts,
		Probes:              healthProbes,
		DevCORS:             settings.dev,
		HTTPPort:            port,
		Warnings:            os.Stderr,
		Notes:               os.Stdout,
		StrictSharing:       strictSharing,
		StartDefaultProfile: startProfile,
	})
	if err != nil {
		return err
	}
	defer st.Close()
	queue, pipes, svc, watchMgr := st.Queue, st.Pipelines, st.Service, st.Watcher
	if err := seedDefaultRegistry(cmd.Context(), svc); err != nil {
		return err
	}
	// A pulled encrypted capture's page keeps no plain set note: the
	// service seals it, under the instance's key, before the pull stores
	// the capture.
	fedSet.SetPageNoteSealer(svc.SealPageNotesFor)
	fmt.Println("Job queue initialized")
	fmt.Println("Pipeline runtime initialized (with overrides)")
	reportEmbeddingProvider(os.Stdout, embResolver)

	// 6a. ADR-070 §3: verify the FTS index signature on startup, on either
	// backend. A mismatch logs a warning and emits a bus event; once the
	// worker pool is up, it schedules the re-projection job (10e), which
	// stamps the signature when done. The daemon proceeds meanwhile.
	var (
		sigDB      *sql.DB
		sigDialect indexsig.Dialect
		ftsVerify  *indexsig.VerifyResult
	)
	switch drv := driver.(type) {
	case *sqlite.Driver:
		sigDB, sigDialect = drv.DB(), indexsig.DialectSQLite
	case *postgres.Driver:
		sigDB, sigDialect = drv.DB(), indexsig.DialectPostgres
	}
	if sigDB != nil {
		if res, err := indexsig.VerifyFTS(context.Background(), sigDB, sigDialect); err != nil {
			fmt.Fprintf(os.Stderr, "warning: fts signature verify: %v\n", err)
		} else if !res.Match {
			ftsVerify = res
			if res.FirstBoot {
				fmt.Printf("FTS signature: first-boot stamp %s (inputs: %s)\n",
					shortHash(res.NewHash), res.InputsSummary)
			} else {
				fmt.Fprintf(os.Stderr,
					"warning: FTS signature mismatch: old=%s new=%s inputs=%s — reindex_auto: re-projecting stored objects\n",
					shortHash(res.OldHash), shortHash(res.NewHash), res.InputsSummary,
				)
			}
			_ = st.Bus.Publish(context.Background(), kitbus.NewEvent(
				events.TopicDpkmsUpgradeSignatureMismatch,
				"dpkms.serve",
				events.UpgradeSignatureMismatchPayload{
					SignatureID:   res.SignatureID,
					OldHash:       res.OldHash,
					NewHash:       res.NewHash,
					InputsSummary: res.InputsSummary,
				},
			))
		}
	}

	// On non-private instances the push route takes a peer principal's
	// API key, never any authenticated principal's (ADR-079 §1).
	if access != config.AccessPrivate {
		fmt.Printf("Federation push: accepts the API key of a peer principal (%s access)\n", access)
	}

	// 10. Init worker pool.
	// The worker pool and the upgrade jobs run as the system: they read
	// and write every row, so they name the unscoped driver.
	pool := jobs.NewWorkerPool(queue, pipes, storage.System(driver), workers, svc.Bus, cfg.Jobs)
	// One breaker per paid provider: a run waits while its provider is
	// down instead of spending its retries or completing un-enriched.
	providerBreakers := providers.NewBreakers(providers.BreakersOptions{OnChange: svc.ProviderCircuitChanged})
	defer providerBreakers.Close()
	pool.SetProviderBreakers(providerBreakers)
	pool.SetRunObserver(svc)
	svc.SetRuntimeSources(providerBreakers, pool.RunCounters)
	if installJobExecutor != nil {
		installJobExecutor(pool, pipes)
	}
	if keyProvider != nil {
		pool.SetKeyProvider(keyProvider, nil)
		// The content hash key of encrypted captures is unwrapped now so
		// a failure shows at start; until it can be had, encrypted
		// captures fail and are retried.
		if err := pool.LoadSealHashKey(context.Background()); err != nil {
			fmt.Fprintf(os.Stderr, "warning: content hash key of encrypted captures: %v (encrypted captures are retried until it opens)\n", err)
		}
	}
	handleEmbeddingsMigrate(pool, storage.System(driver), upgradeMgr, svc.Bus, builtins.SharingEnabled(access))
	handleReproject(pool, storage.System(driver), upgradeMgr, svc.Bus, cfg.Storage.Blob.Threshold)
	rederiveJob, rederiveOK := newRederiveJob(driver, svc, pipes, upgradeMgr, svc.Bus, cfg.Upgrade.Rederive)
	if rederiveOK {
		handleRederive(pool, rederiveJob)
	}

	// 10.1 Derivation signatures: stamp the baseline on pre-existing rows
	// once (one flag read on later starts), then record the entries behind
	// every signature the registry can produce, for the re-derive job.
	if ds, ok := storage.System(driver).Objects().(storage.DerivationStore); ok && sigDB != nil {
		if n, err := stampDerivationBaseline(context.Background(), sigDB, sigDialect, ds, pipes); err != nil {
			fmt.Fprintf(os.Stderr, "warning: derivation baseline: %v\n", err)
		} else if n > 0 {
			fmt.Printf("Derivation baseline: stamped %d object(s)\n", n)
		}
		recordDerivationSignatures(context.Background(), driver, pipes)
	}
	handleReprocess(pool, st)

	// A job's source-key lookup and update run as the principal that
	// submitted it, so it reaches only what that principal sees; a job
	// no principal submitted (a watcher, the daemon) runs as the system.
	pool.SetJobScope(svc.JobScope(asSystem))
	// A re-submission under a stored source key that carries a new body
	// replaces it in place and re-derives the object, under the job's
	// viewer.
	pool.SetReplaceBody(svc.ReplaceBodyHook(asSystem))
	// An encrypted capture's page keeps no plain set note: the service
	// seals it, under the instance's key, before the worker stores the
	// capture.
	pool.SetPageNoteSealer(svc.SealPageNotesFor)

	// 10a. Wire fan-out enrichment (bidirectional edges + audit log).
	if cfg.FanOut.Enabled {
		pool.SetFanOut(func(ctx context.Context, objectID string) error {
			_, err := svc.FanOut(asSystem(ctx), objectID)
			return err
		})
	}

	router := st.Router
	router.Handle("/ws/bus", hubNet.Handler())

	httpSrv := &gohttp.Server{
		Addr:              addr,
		Handler:           router,
		ReadHeaderTimeout: 30 * time.Second,
	}
	// Reflection advertises the API surface; keep it for private
	// instances only.
	grpcSrv := grpcserver.New(grpcBind, svc,
		grpcserver.WithAuth(st.RouteAuth),
		grpcserver.WithSecurity(st.Security),
		grpcserver.WithEntitlements(st.Entitlements),
		grpcserver.WithReflection(access == config.AccessPrivate),
		grpcserver.WithStrictSharing(st.StrictSharing),
		grpcserver.WithAudit(st.Audit),
	)

	// 10c. Write pidfile so dpkms ps can discover this instance.
	// Deferred removal covers both clean shutdown and error paths.
	runDir, err := config.RunDir(dataDir())
	if err != nil {
		return fmt.Errorf("run dir: %w", err)
	}
	if err := pidfile.CheckNameConflict(runDir, instanceName); err != nil {
		return err
	}
	// The reload watch and its recorded state come before the pidfile:
	// a command that finds the pidfile finds an instance that takes
	// SIGHUP as reload and records the outcome beside it.
	reloadCtx, stopReload := context.WithCancel(context.Background())
	defer stopReload()
	if watchConfigReload(reloadCtx, st.Config) {
		stopRecord, err := recordReloads(runDir, port, st.Bus)
		if err != nil {
			fmt.Fprintf(os.Stderr, "warning: could not record reload state (config reload commands will not signal this instance): %v\n", err)
		}
		defer stopRecord()
	}
	// Absolute, so dpkms profile run from another directory finds the
	// instance reading the file it edits.
	configPath := cfgFile
	if configPath != "" {
		configPath = absPath(configPath)
	}
	var browserPort int
	if browserMgr != nil {
		browserPort = browserMgr.Port()
	}
	if err := pidfile.Write(runDir, pidfile.Info{
		PID:              os.Getpid(),
		Name:             instanceName,
		ConfigPath:       configPath,
		Port:             port,
		GRPCPort:         grpcPort,
		CookieBridgePort: cookieBridgePort,
		BrowserPort:      browserPort,
		DBPath:           dbPath,
		Access:           access,
		StartedAt:        time.Now(),
	}); err != nil {
		// Non-fatal: ps won't show this instance but serve still works.
		fmt.Fprintf(os.Stderr, "warning: could not write pidfile: %v\n", err)
	}
	defer func() {
		// A pidfile that was never written is not a removal failure.
		if err := pidfile.Remove(runDir, port); err != nil && !errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(os.Stderr, "warning: could not remove pidfile: %v\n", err)
		}
	}()

	// 10d. Crash recovery: reset any jobs left in "running" state from a
	// previous crash back to "pending" so they are picked up immediately.
	if n, err := queue.RecoverStale(context.Background(), 0); err != nil {
		return fmt.Errorf("crash recovery: %w", err)
	} else if n > 0 {
		fmt.Printf("Crash recovery: reset %d stale job(s) to pending\n", n)
	}

	// 10e. ADR-070 reindex_auto: a stale FTS signature schedules the
	// re-projection of stored objects (resumes a pending run instead).
	scheduleReproject(context.Background(), os.Stdout, queue, ftsVerify, svc.Bus)

	// 10f. Objects whose derivation signature is stale (a step version or
	// a model changed) are re-derived in the background, local work only.
	if rederiveOK {
		scheduleRederive(context.Background(), os.Stdout, queue, rederiveJob)
	}

	// Drain timeout: how long components get to stop after a signal or
	// a component failure before serve exits regardless.
	drainTimeout := cfg.Jobs.DrainTimeout
	if drainTimeout == 0 {
		drainTimeout = 30 * time.Second
	}

	// Reminder checker.
	reminderBackend := &remind.ServiceBackend{
		ListDue: func(ctx context.Context, now time.Time) ([]*remind.DueReminder, error) {
			objs, err := svc.ListDueReminders(asSystem(ctx), now)
			if err != nil {
				return nil, err
			}
			dues := make([]*remind.DueReminder, 0, len(objs))
			for _, o := range objs {
				var title string
				if len(o.Summaries) > 0 {
					title = o.Summaries[0]
					if len(title) > 60 {
						title = title[:57] + "..."
					}
				} else {
					title = o.ID
				}
				dues = append(dues, &remind.DueReminder{
					ID:       o.ID,
					Title:    title,
					RemindAt: *o.RemindAt,
				})
			}
			return dues, nil
		},
		MarkDone: func(ctx context.Context, id string, now time.Time) error {
			return svc.MarkReminded(asSystem(ctx), id, now)
		},
	}
	checker := remind.NewChecker(reminderBackend, reminderInterval)
	expirySweeper := &service.ExpirySweeper{
		Interval: reminderInterval,
		Sweep: func(ctx context.Context, now time.Time) error {
			_, err := svc.SweepExpired(asSystem(ctx), now, 100)
			return err
		},
	}

	// Event outbox retention (server.events_retention): prune rows past
	// the window now and hourly.
	components := []component(nil)
	if op, ok := driver.(interface{ Outbox() storage.OutboxStore }); ok {
		retention := cfg.Server.EventsRetention
		if retention <= 0 {
			retention = config.DefaultEventsRetention
		}
		pruner := &events.Pruner{Store: op.Outbox(), Retention: retention}
		components = append(components, component{name: "events-prune", run: pruner.Run})
	}

	// Cookie bridge (for browser extension).
	cookieBridge := wsserver.NewCookieBridgeServer(wsserver.NewCookieCache(), cookieBridgeHosts)

	// 11. Run every component as one unit: the first failure, or a
	// shutdown signal, stops all of them (HTTP included) and serve exits
	// within the drain timeout. A failure exits non-zero so a supervisor
	// (launchd KeepAlive, systemd Restart=always) restarts the daemon.
	fmt.Printf("HTTP server listening on %s\n", addr)
	fmt.Printf("gRPC server listening on %s\n", grpcBind)
	fmt.Printf("Cookie bridge listening on ws://%s\n", cookieBridgeAddr)
	fmt.Printf("Worker pool started (%d workers)\n", workers)
	fmt.Println("Watcher manager started")
	fmt.Printf("Reminder checker started (interval: %s)\n", reminderInterval)
	runner := &componentRunner{
		components: []component{
			httpComponent("http", httpSrv, httpLn, drainTimeout),
			{name: "grpc", run: func(ctx context.Context) error { return grpcSrv.Serve(ctx, grpcLn) }},
			{name: "cookie-bridge", run: func(ctx context.Context) error { return cookieBridge.Serve(ctx, cookieLn) }},
			{name: "workers", run: pool.Start},
			{name: "watcher", run: watchMgr.Start},
			{name: "reminders", run: checker.Run},
			{name: "expiry", run: expirySweeper.Run},
			{name: "dedup-keys", run: func(ctx context.Context) error { return svc.RunDedupKeySweep(ctx) }},
			// Federation async workers (US-0319): one goroutine per async
			// target; Stop drains them within its own bound.
			{name: "federation", run: func(ctx context.Context) error {
				fedSet.Start(ctx)
				<-ctx.Done()
				stopCtx, stopCancel := context.WithTimeout(context.Background(), 6*time.Second)
				defer stopCancel()
				if err := fedSet.Stop(stopCtx); err != nil {
					fmt.Fprintf(os.Stderr, "warning: federation workers stop: %v\n", err)
				}
				return nil
			}},
		},
		drain: drainTimeout,
		log:   os.Stderr,
	}
	runner.components = append(runner.components, components...)

	// The signal channel is read for the runner's whole lifetime and
	// released right after, so a signal is never parked on a channel
	// nobody reads: during cleanup below it takes its default action.
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, stopSignals...)
	runner.signals = sigCh

	fmt.Println()
	fmt.Println("dPKMS is ready. Press Ctrl+C to stop.")

	runErr := runner.run(context.Background())
	signal.Stop(sigCh)

	// Cleanup: stack first (it drains the queued security audit rows),
	// then the store.
	closeServeStack(os.Stderr, st, driver, drainTimeout)
	fmt.Println("Storage closed")

	return runErr
}

// serveSettings are serve's settings other than its listeners.
type serveSettings struct {
	workers          int
	dev              bool
	reminderInterval time.Duration
	stepsPath        string
}

// validate rejects settings the server cannot run with. A pool of zero
// or fewer workers accepts jobs it never runs.
func (s serveSettings) validate() error {
	if s.workers < 1 {
		return fmt.Errorf("invalid worker count %d: server.workers (--workers, %s) must be at least 1",
			s.workers, config.EnvDPKMSWorkers)
	}
	return nil
}

// resolveServeSettings returns c's serve settings (env var over config
// file over built-in default, as Load resolved them), each replaced by
// its flag when passed.
func resolveServeSettings(flags *pflag.FlagSet, c *config.Config) serveSettings {
	s := serveSettings{
		workers:          c.Server.Workers,
		dev:              c.Server.Dev,
		reminderInterval: c.Server.ReminderInterval,
		stepsPath:        c.Steps.Path,
	}
	if flags.Changed("workers") {
		s.workers, _ = flags.GetInt("workers")
	}
	if flags.Changed("dev") {
		s.dev, _ = flags.GetBool("dev")
	}
	if flags.Changed("reminder-interval") {
		s.reminderInterval, _ = flags.GetDuration("reminder-interval")
	}
	if flags.Changed("steps-path") {
		s.stepsPath, _ = flags.GetString("steps-path")
	}
	return s
}

// serveListenSpecs lists the listeners serve binds, in order: HTTP and
// gRPC on bind, then the cookie bridge, which stays on loopback whatever
// the access class. Each port is its flag when passed, else srv's value
// (CH_* env var over config file over built-in default). A port the
// operator set, by any of the three, is explicit: bound exactly or serve
// fails. Only an untouched built-in default falls back when busy. Port 0
// binds an OS-assigned port.
func serveListenSpecs(flags *pflag.FlagSet, srv config.ServerConfig, bind string) []listenSpec {
	spec := func(name, bind, flag string, port int, set bool) listenSpec {
		if flags.Changed(flag) {
			port, _ = flags.GetInt(flag)
			set = true
		}
		return listenSpec{name: name, bind: bind, port: port, explicit: set}
	}
	return []listenSpec{
		spec("HTTP", bind, "port", srv.Port, srv.PortSet()),
		spec("gRPC", bind, "grpc-port", srv.GRPCPort, srv.GRPCPortSet()),
		spec("cookie bridge", loopbackHost, "cookie-bridge-port", srv.CookieBridgePort, srv.CookieBridgePortSet()),
	}
}

// resolveInstanceName returns the instance name for this serve invocation.
// Priority: --name flag > derive from DB basename.
// Validates the name is URI-safe (lowercase alphanumeric + hyphens).
func resolveInstanceName(cmd *cobra.Command) (string, error) {
	name, _ := cmd.Flags().GetString("name")
	if name == "" {
		// Derive from DB path: strip directory and known extensions, then slugify.
		dbPath := cfg.Storage.Path
		if dbPath == "" {
			dbPath = fallbackDBPath
		}
		name = instanceNameFromDBPath(dbPath)
	}
	if !pidfile.ValidateName(name) {
		return "", fmt.Errorf(
			"instance name %q is invalid: use lowercase letters, digits, and hyphens (e.g. 'work', 'my-project')",
			name,
		)
	}
	return name, nil
}

// instanceNameFromDBPath derives a URI-safe instance name from a DB file path.
// e.g. "/data/work.db" → "work", "dpkms.sqlite" → "dpkms", "my_work.db" → "my-work".
func instanceNameFromDBPath(dbPath string) string {
	base := filepath.Base(dbPath)
	// Strip known extensions.
	for _, ext := range []string{".sqlite3", ".sqlite", ".db"} {
		if strings.HasSuffix(base, ext) {
			base = strings.TrimSuffix(base, ext)
			break
		}
	}
	// Slugify: lowercase, replace non-alphanumeric runs with hyphens, trim hyphens.
	var b strings.Builder
	prevHyphen := false
	for _, r := range strings.ToLower(base) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevHyphen = false
		} else if !prevHyphen && b.Len() > 0 {
			b.WriteByte('-')
			prevHyphen = true
		}
	}
	name := strings.TrimRight(b.String(), "-")
	if name == "" {
		return "default"
	}
	return name
}

// daemonize re-executes the current binary in the background without the
// --daemon flag, redirecting stdin/stdout/stderr to /dev/null, then returns
// immediately so the calling process (the user's terminal) exits.
func daemonize() error {
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("daemon: resolve executable: %w", err)
	}

	// Build args: all os.Args except the --daemon flag itself.
	args := slices.DeleteFunc(os.Args[1:], func(s string) bool {
		return s == "--daemon" || s == "-daemon"
	})

	devNull, err := os.Open(os.DevNull)
	if err != nil {
		return fmt.Errorf("daemon: open /dev/null: %w", err)
	}
	defer devNull.Close()

	// #nosec G204,G702 -- self is os.Executable(): the daemon
	// re-execs this very binary to detach. args are assembled from
	// parsed flags, never from request or captured content.
	c := exec.Command(self, args...)
	c.Stdin = devNull
	c.Stdout = devNull
	c.Stderr = devNull
	c.SysProcAttr = detachedProcAttr()

	if err := c.Start(); err != nil {
		return fmt.Errorf("daemon: start: %w", err)
	}

	fmt.Printf("dpkms started (pid %d)\n", c.Process.Pid)
	return nil
}

// startDefaultProfile returns the default profile the operator chose
// at start, held until restart, or nil to leave it to the config
// (profile.default from the file or CTXT_PROFILE, else the one profile
// marked default: true, else the only profile), which a reload can
// change. The choice is, in order:
//  1. --profile, even empty (no default profile);
//  2. with no default in the config and several profiles, the profile
//     picked at the start prompt (interactive only; "(none)" picks no
//     default, cancelling leaves it to the config).
func startDefaultProfile(flags *pflag.FlagSet, pc config.ProfileConfig, interactive bool, pick profilePicker) *string {
	if flags.Changed("profile") {
		flag, _ := flags.GetString("profile")
		return &flag
	}
	if pc.EffectiveDefault() != "" || len(pc.Profiles) < 2 || !interactive {
		return nil
	}
	names := make([]string, 0, len(pc.Profiles))
	for name := range pc.Profiles {
		names = append(names, name)
	}
	sort.Strings(names)
	selected, ok := pick(names, pc.Profiles)
	if !ok {
		return nil
	}
	return &selected
}

// profilePicker asks the operator for a default profile among names;
// ok is false when they decline.
type profilePicker func(names []string, profiles map[string]config.FocusProfile) (name string, ok bool)

// pickStartProfile is the terminal prompt for startDefaultProfile.
func pickStartProfile(names []string, profiles map[string]config.FocusProfile) (string, bool) {
	opts := make([]huh.Option[string], 0, len(names)+1)
	for _, name := range names {
		label := name
		if d := profiles[name].Description; d != "" {
			label = name + " — " + d
		}
		opts = append(opts, huh.NewOption(label, name))
	}
	opts = append(opts, huh.NewOption("(none)", ""))

	var selected string
	form := huh.NewForm(
		huh.NewGroup(
			huh.NewSelect[string]().
				Title("No default profile set. Choose one:").
				Options(opts...).
				Value(&selected),
		),
	)
	// Cancelling (Ctrl+C / Esc) is a valid answer, not a startup
	// failure: the default stays with the config.
	if err := form.Run(); err != nil {
		return "", false
	}
	return selected, true
}

// isTTY reports whether stdin is an interactive terminal.
func isTTY() bool {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}
