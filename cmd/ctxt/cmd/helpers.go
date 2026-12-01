package cmd

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/table"
	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/cli/cliformat"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/directopen"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings"
	embregistry "github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/github"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pidfile"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/projection"
	"github.com/ideacrafterslabs/ctxt/internal/registry"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/secrets"
	"github.com/ideacrafterslabs/ctxt/internal/server/stack"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/steps"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	kitcli "hop.top/kit/go/console/cli"
	"hop.top/kit/go/console/output"
	kitstyles "hop.top/kit/go/console/tui/styles"
	"hop.top/kit/go/storage/secret"
)

// storageTypeSQLite is the storage.type value naming the SQLite backend,
// the default when the config leaves it empty.
const storageTypeSQLite = "sqlite"

// Output format names: --format, compose.export and import payloads.
const (
	formatJSON     = output.JSON
	formatMarkdown = "markdown"
)

// asOwner returns ctx carrying the unrestricted viewer: a ctxt command
// that opens the store directly runs at the owner's terminal and reads
// it unscoped (ADR-080 §4). Everything else reaches dpkms over the API,
// where the transport attaches the caller's viewer.
func asOwner(ctx context.Context) context.Context {
	return sharing.WithViewer(ctx, sharing.Unrestricted)
}

// directLabel names a ctxt command in the database lock body.
const directLabel = "ctxt cli"

// newService creates a Service wired to the configured storage backend,
// opened for cmd through the direct-open gates (internal/directopen), as
// dpkms opens it: refused on a protected or public instance (the
// stricter of server.access and the access marker); read-only, with no
// lock and no migration, for a command that declares the read side
// effect or runs with --dry-run; under the database lock, migrated, for
// anything else. A lock the daemon holds refuses the write at once. Returns the service and a
// cleanup function that must be deferred; it closes the store and
// releases the lock.
//
// Instance resolution order:
//  1. --instance flag (or CTXT_INSTANCE env var, bound via viper)
//  2. current-instance state file (written by `ctxt instance use`)
//  3. config storage.path
func newService(cmd *cobra.Command) (*service.Service, func(), error) {
	return openService(cmd, readOnlyFor(cmd), os.Stderr)
}

// readOnlyFor reports whether cmd opens the store read-only: it declares
// the read side effect, or runs with --dry-run.
func readOnlyFor(cmd *cobra.Command) bool {
	return cliconv.ReadsOnly(cmd) || (cmd != nil && kitcli.IsDryRun(cmd))
}

// openStore opens the store for cmd through the direct-open gates, on the
// read-only path when readOnly; close the handle to release the lock.
func openStore(cmd *cobra.Command, readOnly bool) (*directopen.Handle, error) {
	storagePath, err := resolveStoragePath()
	if err != nil {
		return nil, err
	}
	t := directopen.Target{
		Type:            cfg.Storage.Type,
		Path:            storagePath,
		Blob:            cfg.Storage.Blob,
		MigrateSnapshot: cfg.Storage.MigrateSnapshot,
		Label:           directLabel,
		Access:          cfg.Server.EffectiveAccess(),
	}
	open := directopen.Write
	if readOnly {
		open = directopen.Read
	}
	h, err := open(context.Background(), t)
	if err != nil {
		return nil, explainDaemonHeld(err, cmd, storagePath)
	}
	return h, nil
}

// openService is newService with the read/write class given: readOnly
// takes the read-only path whatever cmd declares. cmd names the command
// in refusals; warnings (detectors, embedding registry, close) go to
// warn. Long-running commands (tui, ingest --every) open the write path
// per operation so they never hold the lock between operations.
func openService(cmd *cobra.Command, readOnly bool, warn io.Writer) (*service.Service, func(), error) {
	return openServiceWith(cmd, readOnly, warn, false)
}

// newPipelineService is newService for a command that re-runs pipelines
// on stored objects: its registry carries the per-pipeline overrides and
// installed steps the daemon's does (pipelineRegistry).
func newPipelineService(cmd *cobra.Command) (*service.Service, func(), error) {
	return openServiceWith(cmd, readOnlyFor(cmd), os.Stderr, true)
}

// pipelineRegistry builds the registry cmd's service runs. Without
// overrides, or on a read-only open, it is the plain one: no per-pipeline
// config, no installed steps and, read-only, no provider factory, which
// is all a command that only looks pipelines up needs (upgrade run
// --dry-run only counts matching objects). With overrides on a write
// open it is the daemon's (stack.RegistryWithOverrides) over the same
// wiring.
func pipelineRegistry(ctx context.Context, driver storage.StorageDriver, warn io.Writer, readOnly, overrides bool) (pipeline.Registry, error) {
	opts := registryBuildOptsTo(driver, warn, readOnly)
	if !overrides || readOnly || cfg == nil {
		return builtins.ConfiguredRegistryWithOpts(opts)
	}
	return stack.RegistryWithOverrides(ctx, driver, opts, cfg, steps.DefaultRunners())
}

// openServiceWith is openService; overrides builds the registry through
// pipelineRegistry with the per-pipeline overrides.
func openServiceWith(cmd *cobra.Command, readOnly bool, warn io.Writer, overrides bool) (*service.Service, func(), error) {
	return openServiceFor(cmd, readOnly, readOnly, warn, overrides)
}

// openServiceFor is openServiceWith with the registry's wiring chosen apart
// from the store's mode: a command that only reads the store but must judge
// where a pipeline's provider calls go (upgrade rederive --dry-run) opens
// the store read-only (storeReadOnly) and builds the registry with its
// providers (registryReadOnly false).
func openServiceFor(cmd *cobra.Command, storeReadOnly, registryReadOnly bool, warn io.Writer, overrides bool) (*service.Service, func(), error) {
	return openServiceWithOpts(cmd, storeReadOnly, registryReadOnly, warn, overrides, nil)
}

// openServiceWithOpts is openServiceFor with service options built from
// the opened driver (the models of the knowledge steps, say).
func openServiceWithOpts(cmd *cobra.Command, storeReadOnly, registryReadOnly bool, warn io.Writer, overrides bool, extra func(storage.StorageDriver) []service.Option) (*service.Service, func(), error) {
	readOnly := storeReadOnly
	h, err := openStore(cmd, readOnly)
	if err != nil {
		return nil, nil, err
	}
	ctx := context.Background()
	driver := h.Driver

	queue := jobs.NewQueue(driver.Jobs())
	pipes, err := pipelineRegistry(ctx, driver, warn, registryReadOnly, overrides)
	if err != nil {
		if cerr := h.Close(context.Background()); cerr != nil {
			fmt.Fprintf(warn, "Warning: failed to close storage: %v\n", cerr)
		}
		return nil, nil, err
	}
	engine := search.NewEngine(driver)

	// Wire pipeline preflight validation into the queue.
	queue.SetPipelineValidator(func(name string) error {
		_, err := pipes.Get(name)
		return err
	})

	// Load persisted detectors into the pipeline registry.
	if err := loadDetectors(ctx, driver, pipes); err != nil {
		fmt.Fprintf(warn, "Warning: failed to load detectors: %v\n", err)
	}

	// Registry requests carry the token `ctxt registry login` stored.
	svcOpts := []service.Option{service.WithRegistryTokens(registry.KeychainTokens())}
	if extra != nil {
		svcOpts = append(svcOpts, extra(driver)...)
	}
	svc := service.NewWithOptions(driver, queue, pipes, engine, "", nil, svcOpts, *cfg)
	cleanup := func() {
		if err := h.Close(context.Background()); err != nil {
			fmt.Fprintf(warn, "Warning: failed to close storage: %v\n", err)
		}
	}

	// Caching the bundled default registry writes; a read command leaves it.
	if !readOnly {
		if err := svc.EnsureDefaultRegistry(asOwner(ctx)); err != nil {
			fmt.Fprintf(warn, "Warning: failed to load default registry: %v\n", err)
		}
	}

	return svc, cleanup, nil
}

// resolveStoragePath returns the DB path to open, applying instance routing.
// Resolution order: --instance flag / CTXT_INSTANCE env > state file > config.
func resolveStoragePath() (string, error) {
	instanceTarget := activeInstanceName()
	if instanceTarget != "" {
		path, err := dbPathForInstance(instanceTarget)
		if err != nil {
			return "", err
		}
		return path, nil
	}
	return cfg.Storage.Path, nil
}

// activeInstanceName returns the active instance selector, if any.
// Priority: --instance flag (or CTXT_INSTANCE env, bound in root.go) > state file.
func activeInstanceName() string {
	if v := viper.GetString("instance"); v != "" {
		return v
	}
	return currentInstance()
}

// dbPathForInstance resolves a DB path from an instance name or port string.
// Scans live pidfiles; returns an error if no matching instance is found.
func dbPathForInstance(nameOrPort string) (string, error) {
	runDir, err := config.RunDirPath(dataDir())
	if err != nil {
		return "", fmt.Errorf("instance routing: run dir: %w", err)
	}
	infos, err := pidfile.Scan(runDir)
	if err != nil {
		return "", fmt.Errorf("instance routing: scan pidfiles: %w", err)
	}
	for _, info := range infos {
		if info.Name == nameOrPort || fmt.Sprintf("%d", info.Port) == nameOrPort {
			return info.DBPath, nil
		}
	}
	if path, err := localEntryDB(nameOrPort, infos); path != "" || err != nil {
		return path, err
	}
	// A declared dependency ctxt could not reach: the instance is named
	// and routable, nothing is listening. kit's PREREQUISITE (exit 70)
	// is the class — the invocation was correct and ctxt's own logic
	// never ran, so the caller repairs the environment and re-runs the
	// identical command rather than backing off or changing the input.
	// The recovery command moves out of the prose and into the
	// envelope's SuggestedFix, where a machine reader can act on it.
	e := output.PrerequisiteError(fmt.Sprintf("no running dpkms instance named %q", nameOrPort))
	e.SuggestedFix = "run `dpkms ps` to list running instances, or start one with `dpkms serve`"
	return "", e
}

// localEntryDB resolves a server.urls entry name for a command that opens
// the store directly. An entry at a loopback URL whose port a running
// local instance serves is that instance: its database. Any other entry
// is a remote endpoint with no store on this machine, refused with a
// usage error (exit 2): the invocation is wrong for the command, not the
// environment, so it is not the local-instance PREREQUISITE. A name that
// is no entry returns "" and nil.
func localEntryDB(name string, infos []pidfile.Info) (string, error) {
	if cfg == nil {
		return "", nil
	}
	for _, e := range cfg.Server.URLs {
		if e.Name != name {
			continue
		}
		if port := loopbackPort(e.URL); port != 0 {
			for _, info := range infos {
				if info.Port == port {
					return info.DBPath, nil
				}
			}
		}
		err := output.UsageError(fmt.Sprintf(
			"endpoint %q (%s) is remote: this command needs direct store access on the host that runs it", name, e.URL))
		err.SuggestedFix = "run it on that host, or select the local store: `ctxt instance use -`, " +
			"unset CTXT_INSTANCE, drop --instance"
		return "", err
	}
	return "", nil
}

// loopbackPort returns the port of a loopback http(s) URL, or 0.
func loopbackPort(raw string) int {
	u, err := url.Parse(raw)
	if err != nil {
		return 0
	}
	switch u.Hostname() {
	case "127.0.0.1", "localhost", "::1":
	default:
		return 0
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		return 0
	}
	return port
}

// registryBuildOpts is the direct-store pipeline registry's wiring, as
// serve's (stack.New): the embedding write path plus the driver's blob
// store and storage.blob.threshold, without which externalize_content
// is pruned.
func registryBuildOpts(driver storage.StorageDriver) builtins.BuildOpts {
	return registryBuildOptsTo(driver, os.Stderr, false)
}

// registryBuildOptsTo is registryBuildOpts with its warning sent to warn.
// A read-only open builds no provider factory: a read command runs no
// pipeline, so it neither probes media providers nor fails on their config.
// The wiring is the daemon's (stack.RegistryBuildOpts) over this
// process's inputs: the CLI's embedding resolver and secrets backend, and
// no browser client, which only the daemon runs (browser.enabled starts
// it with dpkms serve).
func registryBuildOptsTo(driver storage.StorageDriver, warn io.Writer, readOnly bool) builtins.BuildOpts {
	c := cfg
	if c == nil {
		c = &config.Config{}
	}
	opts := stack.RegistryBuildOpts(stack.RegistryInputs{
		Driver:     driver,
		Config:     c,
		Embeddings: newEmbeddingResolver(),
		Secrets:    secretStore(warn),
		Access:     c.Server.EffectiveAccess(),
		Warnings:   warn,
	})
	// No config, no factory: no media provider runs.
	if readOnly || cfg == nil {
		opts.Factory = nil
	}
	return opts
}

// secretStore opens the configured secrets backend, once per registry
// build. A backend that fails to open is reported on warn and leaves the
// environment as the source of keys and tokens (nil store).
func secretStore(warn io.Writer) secret.Store {
	if cfg == nil {
		return nil
	}
	store, err := secrets.New(cfg.Secrets)
	if err != nil {
		fmt.Fprintf(warn, "Warning: secrets backend unavailable; API keys and tokens read from the environment: %v\n", err)
		return nil
	}
	return store
}

// githubClient builds the GitHub REST client from github.* config, its
// token secrets read through the configured secrets backend.
func githubClient(warn io.Writer) *github.Client {
	return githubClientWith(secretStore(warn))
}

// githubClientWith is githubClient over an opened store (nil: environment).
func githubClientWith(store secret.Store) *github.Client {
	if cfg == nil {
		return nil
	}
	if store == nil {
		return github.NewClientFromConfig(cfg.GitHub, nil)
	}
	return github.NewClientFromConfig(cfg.GitHub, secrets.Getter(store))
}

// embeddingBuildOpts wires the embedding write path into the pipeline
// registry: the populate set from the driver's model registry, each
// model's provider through one resolver built from config, -c and env, and
// the driver's per-model vector index. Without a readable registry, ingest
// writes no vectors. The duplicates config rides along for dedup, which
// runs on those vectors.
func embeddingBuildOpts(driver storage.StorageDriver) builtins.BuildOpts {
	return embeddingBuildOptsTo(driver, os.Stderr)
}

// embeddingBuildOptsTo is embeddingBuildOpts with its warning sent to warn.
func embeddingBuildOptsTo(driver storage.StorageDriver, warn io.Writer) builtins.BuildOpts {
	opts := builtins.BuildOpts{
		Resolver:   embeddings.NewProviderResolver(newEmbeddingResolver()),
		Embeddings: driver.Embeddings(),
		Audit:      driver.AuditLog(),
	}
	if cfg != nil {
		opts.Duplicates = cfg.Duplicates
	}
	reg, err := embregistry.ForDriver(driver)
	if err != nil {
		fmt.Fprintf(warn, "Warning: embedding model registry unavailable; ingest writes no vectors: %v\n", err)
		return opts
	}
	opts.Models = reg
	return opts
}

// loadDetectors reads enabled detectors from the DB and registers them with the registry.
func loadDetectors(ctx context.Context, driver storage.StorageDriver, pipes interface {
	RegisterDetector(d pipeline.Detector)
},
) error {
	t := true
	records, _, err := driver.Detectors().List(ctx, storage.DetectorFilter{Enabled: &t})
	if err != nil {
		return err
	}

	// Sort by priority ascending (lower number = higher priority).
	sort.Slice(records, func(i, j int) bool {
		return records[i].Priority < records[j].Priority
	})

	for _, rec := range records {
		switch rec.Kind {
		case storage.DetectorKindExtension:
			pipes.RegisterDetector(pipeline.NewExtensionDetector(map[string]string{
				rec.Pattern: rec.PipelineName,
			}))
		case storage.DetectorKindURLPattern:
			pat, err := regexp.Compile(rec.Pattern)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Warning: detector %s has invalid pattern %q: %v\n", rec.ID, rec.Pattern, err)
				continue
			}
			pipes.RegisterDetector(pipeline.NewURLPatternDetector(rec.PipelineName, pat))
		}
	}
	return nil
}

// isJSONOutput returns true when --format asks for a machine-readable
// document (json or yaml) rather than the human table.
//
// The name is historical: every call site branches "structured vs
// human", and the branch is now honored for yaml too instead of
// falling through to the table. Pair it with outputJSON, which renders
// in whichever of the two the caller actually asked for.
func isJSONOutput() bool {
	return cliformat.Structured()
}

// outputJSON writes v to w in the active machine format (json or yaml),
// normalising empty collections so they serialize as [] rather than
// null.
func outputJSON(w io.Writer, v any) error {
	// EncodeTo rather than Encode: -o names a destination file, and
	// every caller here passes os.Stdout, so encoding straight to w
	// would print the document and leave the requested file uncreated.
	// nil cmd resolves to the command Bind recorded for this run.
	return cliformat.EncodeTo(nil, w, v)
}

// printTable writes a text table with headers and rows to w.
var (
	tableHeaderStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("#FFFFFF")).
				Background(lipgloss.Color("#5C5CFF")).
				Padding(0, 1)

	tableCellStyle = lipgloss.NewStyle().Padding(0, 1)
)

func printTable(w io.Writer, headers []string, rows [][]string) {
	if len(rows) == 0 {
		emptyStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
		fmt.Fprintf(w, "%s\n", emptyStyle.Render("No results"))
		return
	}

	borderColor := lipgloss.Color("238")
	t := table.New().
		Headers(headers...).
		Rows(rows...).
		Border(lipgloss.RoundedBorder()).
		BorderStyle(lipgloss.NewStyle().Foreground(borderColor)).
		StyleFunc(func(row, col int) lipgloss.Style {
			if row == table.HeaderRow {
				return tableHeaderStyle
			}
			return tableCellStyle
		})

	fmt.Fprintln(w, t.Render())
}

// koLabel returns a short display label for a KO. Uses DocumentProjection.Title when
// available, then falls back to the first summary, then the object ID.
// maxLen caps the label length; truncation appends "...".
func koLabel(ko *storage.KnowledgeObject) string {
	const maxLen = 60
	docProj := projection.ProjectDocument(ko)
	label := docProj.Title
	if label == "" && len(ko.Summaries) > 0 {
		label = ko.Summaries[0]
	}
	if label == "" {
		return ko.ID
	}
	out := fmt.Sprintf("%s  %s", ko.ID, label)
	if len(out) > maxLen+len(ko.ID)+2 {
		label = label[:maxLen-3] + "..."
		out = fmt.Sprintf("%s  %s", ko.ID, label)
	}
	return out
}

// statusStyle renders a job/feed status string with kit's semantic palette.
// Mapping: completed→Success, failed→Error, running/processing→Accent,
// pending→Muted, fallback→Secondary.
func statusStyle(status string) string {
	st := kitstyles.NewStyles(root.Theme)
	switch strings.ToLower(status) {
	case string(storage.JobCompleted):
		return st.Success.Render(status)
	case string(storage.JobFailed):
		return st.Error.Render(status)
	case string(storage.JobRunning), "processing":
		return st.Accent.Render(status)
	case string(storage.JobPending):
		return st.Muted.Render(status)
	default:
		return st.Secondary.Render(status)
	}
}

// truncate clips s to n runes, appending "..." if truncated.
func truncate(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	if n <= 3 {
		return string(runes[:n])
	}
	return string(runes[:n-3]) + "..."
}

// markFlagsRequired marks each named flag on cmd required. Cobra only
// fails here when no such flag is defined, which is a wiring bug in the
// command's init — so it panics at startup instead of silently leaving
// the flag optional.
func markFlagsRequired(cmd *cobra.Command, names ...string) {
	for _, name := range names {
		if err := cmd.MarkFlagRequired(name); err != nil {
			panic(fmt.Sprintf("%s: mark --%s required: %v", cmd.CommandPath(), name, err))
		}
	}
}
