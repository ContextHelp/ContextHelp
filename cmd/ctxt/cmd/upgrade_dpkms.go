// ctxt upgrade {status,plan,run} is the operator-facing surface for
// ADR-070 dpkms bucket upgrades (ADR-070 Phase 2).
//
// These subcommands are SEPARATE from `ctxt upgrade {check,install,snooze,
// notes}` (defined in upgrade.go) which handle binary self-update via
// hop.top/kit/go/core/upgrade. Both groups share the `upgrade` parent
// because they are conceptually adjacent (operator updates):
//
//	ctxt upgrade check    — is a newer ctxt binary available?
//	ctxt upgrade install  — replace this binary
//	ctxt upgrade status   — what is dpkms doing right now? (this file)
//	ctxt upgrade plan     — what would 'ctxt upgrade run' do?      (this file)
//	ctxt upgrade run      — execute pending bucket-2 work           (this file)
//
// status talks to the configured dpkms instance via HTTP /healthz; the
// daemon owns the upgrade state machine (internal/upgrade.Manager). plan
// and run work in-process against the local store (storage.path or
// --instance), so they take no --server.
//
// Output rules mirror `ctxt status`:
//   - Human-readable table by default.
//   - --format json emits the daemon's upgrade envelope verbatim.
//   - --watch loops until state goes idle (or the user interrupts).
//   - status exits 1 when state == "failed", 70 when the daemon is
//     unreachable.

package cmd

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/sqlite"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/upgrade"
	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"
)

// upgradeEnvelope is a thin reflection of the upgrade sub-object on the
// /healthz envelope. Duplicated here (rather than imported from the
// server package) so the CLI binary doesn't transitively pull the server
// package; same pattern as statusEnvelope in status.go.
type upgradeEnvelope struct {
	State      string  `json:"state"`
	Bucket     string  `json:"bucket,omitempty"`
	Target     string  `json:"target,omitempty"`
	Progress   float64 `json:"progress,omitempty"`
	Done       int     `json:"done,omitempty"`
	Total      int     `json:"total,omitempty"`
	Failed     int     `json:"failed,omitempty"`
	EtaSeconds int     `json:"eta_seconds,omitempty"`
	StartedAt  string  `json:"started_at,omitempty"`
	LastError  string  `json:"last_error,omitempty"`
	// Deferred and Skipped are what the automatic re-derive left as
	// stored: pipelines whose work would not stay on this machine, and
	// counts by reason of the skips held for the current targets.
	Deferred []upgradeDeferred `json:"deferred,omitempty"`
	Skipped  map[string]int    `json:"skipped,omitempty"`
	// Stopped are the groups the latest re-derive stopped on the way.
	Stopped []upgradeStopped `json:"stopped,omitempty"`
	// Knowledge is what the claim-link, entity-merge and stale-entity
	// steps after a re-derive did.
	Knowledge *upgrade.Knowledge `json:"knowledge,omitempty"`
}

// upgradeStopped is one pipeline group a re-derive stopped, and why.
type upgradeStopped struct {
	Pipeline string `json:"pipeline"`
	Kind     string `json:"kind"`
	Cause    string `json:"cause"`
	Groups   int    `json:"groups,omitempty"`
}

// upgradeDeferred is one pipeline an automatic re-derive did not process.
type upgradeDeferred struct {
	Pipeline string `json:"pipeline"`
	Objects  int    `json:"objects"`
	Reason   string `json:"reason"`
}

// upgradeHealthzPayload matches just the fields ctxt upgrade reads from
// /healthz. Other top-level fields are accepted and ignored.
type upgradeHealthzPayload struct {
	Health  string           `json:"health"`
	Upgrade *upgradeEnvelope `json:"upgrade,omitempty"`
}

var upgradeStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show in-flight dpkms upgrade state",
	Long: `Calls GET /healthz on the configured dpkms instance and renders the
upgrade envelope. With --format json the daemon response is passed
through unchanged.

Exit codes:
  0   server reports state idle, in_progress, or awaiting_consent
  1   server reports state failed
  70  server unreachable (nothing answered at the resolved URL)

Examples:
  ctxt upgrade status
  ctxt upgrade status --format json
  ctxt upgrade status --watch                 # refresh every 2s, exit at idle
  ctxt upgrade status --watch --interval 5    # refresh every 5s
  ctxt upgrade status --server http://localhost:8081`,
	RunE: runUpgradeStatus,
}

var upgradePlanCmd = &cobra.Command{
	Use:   "plan",
	Short: "Preview what 'ctxt upgrade run' would do (read-only)",
	Long: `plan first reads the store's schema version read-only and compares it
with the latest this binary migrates to. When migrations are pending it
reports them, and where the next open snapshots the database, then stops:
the buckets below read the migrated schema, and plan never migrates.

With the schema current, plan summarises pending work across the three
ADR-070 buckets:

  reindex_auto        based on the current FTS signature comparison
  reingest_selective  count of objects below the current pipeline @vN
  reingest_all        only populated when an embedding model swap is queued

This command is read-only and never mutates the database. --dry-run is
accepted as a no-op alias (plan is always a dry-run).

The selective re-ingest section iterates the pipeline registry and counts
objects whose stored pipeline stamp parses to a version older than the
registry's currently-installed version. Each pending family transition is
listed alongside the exact 'ctxt upgrade run --filter ...' command that
would clear it.`,
	RunE: runUpgradePlan,
}

var upgradeRunCmd = &cobra.Command{
	Use:   "run",
	Short: "Execute pending dpkms upgrade work",
	Long: `run executes the pending bucket-2 (reingest_selective) work, or, with
--all and --i-understand-the-cost, the bucket-3 (reingest_all) work.

Flags:
  --dry-run                    parse + plan but do not mutate
  --filter K=V                 narrow the affected object set (e.g. pipeline=text.short@v0)
  --where PRED                 SQL WHERE escape hatch (e.g. graph_json IS NULL AND ...)
  --rate-limit N               cap re-ingests per second (default unbounded)
  --budget USD                 cap cumulative model cost (llm, vision, summarization, embedding); abort if exceeded (refuses unpriced models and installed steps)
  --all                        opt in to a full-corpus re-ingest (not yet implemented)
  --i-understand-the-cost SHA  required with --all; SHA must match the release-notes value

The selective form requires either --filter or --where. A refused object is
skipped and a failed object is recorded; the run goes on. It prints how many
objects were processed, failed and skipped (JSON: selector, processed,
failed, skipped) and exits non-zero when any object failed. A run that stops
early (cancelled, over budget) prints the counts it reached; in JSON the
document has stopped=true and the error. With browser.enabled, a selector
matching objects of a pipeline that needs the browser (url.authenticated,
url.interactive) is refused before anything runs: only the daemon starts
the browser, so only the daemon re-derives them. --budget charges each
model call (llm, vision, summarization, embedding) the tokens it used at
the model catalog's price, a vision call's image tokens as input; a local
model is free. With --budget, where each selected pipeline's calls go is
read from config (providers.llm, providers.vision,
providers.summarization and the pipeline overrides; for embedding, each
populating embedding model's registry entry under config and env; nothing
is built or probed); when one is a hosted model the catalog is fetched first if
missing or stale, the dry run too (written to the XDG cache). --offline
fetches nothing; a catalog left missing or stale (offline, or a failed
fetch) is warned about and the cached one used. A hosted model a fresh
catalog does not list makes one forced fetch, in case it is newer than
the cache. A run whose selected objects would call a model no price is
known for (a hosted model the catalog does not list, an openai-compatible
or Ollama server off this network) is refused before anything runs,
naming each role, model and pipeline with its steps, the dry run too: exit
70 when the catalog could not be fetched, 2 otherwise. A selection whose
pipelines run an installed step (dpkms pipeline step install, inserted by
insert_steps) is refused under --budget the same way, exit 2, naming the
step and pipeline: it runs out of process and its cost cannot be known;
drop --budget to run it. A call that still turns out unpriced (a hosted
reply with no usage among them) stops the run at that object. Without --budget such a
model is logged once per run and its calls are not counted. --all is reserved
for a future reingest_all worker (ADR-070 §1) and currently refuses with
a pointer to the relevant ADR section.`,
	RunE: runUpgradeRun,
}

func init() {
	// Hang the new subcommands off the existing upgradeCmd defined in
	// upgrade.go (binary self-update group). See file header for why both
	// groups share the same parent.
	upgradeCmd.AddCommand(upgradeStatusCmd, upgradePlanCmd, upgradeRunCmd)

	// status flags — mirror ctxt status.
	upgradeStatusCmd.Flags().Bool("watch", false, "refresh every --interval seconds until idle")
	upgradeStatusCmd.Flags().Int("interval", 2, "seconds between refreshes when --watch is set")

	// plan takes no flags of its own. --dry-run is inherited from the kit
	// global persistent flag (plan is read-only anyway; the flag is
	// silently accepted).

	// run flags. --dry-run is inherited from the kit global persistent flag.
	upgradeRunCmd.Flags().String("filter", "", "narrow affected objects (e.g. pipeline=text.short@v0)")
	upgradeRunCmd.Flags().String("where", "", "SQL WHERE escape hatch (compiles to where:<predicate>)")
	upgradeRunCmd.Flags().Int("rate-limit", 0, "max re-ingests per second (0 = unbounded)")
	upgradeRunCmd.Flags().Float64("budget", 0, "cumulative model cost ceiling in USD: llm, vision, summarization, embedding calls (0 = unbounded)")
	upgradeRunCmd.Flags().Bool("all", false, "execute a bucket-3 full-corpus re-ingest")
	upgradeRunCmd.Flags().String("i-understand-the-cost", "", "consent SHA from release notes (required with --all)")

	cliconv.WithSideEffect(upgradeStatusCmd, cliconv.SideEffectRead)
	cliconv.WithIdempotency(upgradeStatusCmd, cliconv.IdempotencyYes)
	cliconv.WithExamples(upgradeStatusCmd, []cliconv.Example{
		{Title: "Show dpkms upgrade state", Command: "ctxt upgrade status"},
		{Title: "Watch until idle", Command: "ctxt upgrade status --watch --interval 5"},
	})

	cliconv.WithSideEffect(upgradePlanCmd, cliconv.SideEffectRead)
	cliconv.WithIdempotency(upgradePlanCmd, cliconv.IdempotencyYes)
	cliconv.WithExamples(upgradePlanCmd, []cliconv.Example{
		{Title: "Preview pending re-ingest work", Command: "ctxt upgrade plan"},
		{Title: "Emit plan as JSON", Command: "ctxt upgrade plan --format json"},
	})

	cliconv.WithSideEffect(upgradeRunCmd, cliconv.SideEffectWrite)
	cliconv.WithIdempotency(upgradeRunCmd, cliconv.IdempotencyConditional)
	cliconv.WithExamples(upgradeRunCmd, []cliconv.Example{
		{Title: "Selective re-ingest by pipeline filter", Command: "ctxt upgrade run --filter pipeline=text.short@v0"},
		{Title: "Preview before running", Command: "ctxt upgrade run --filter pipeline=text.short@v0 --dry-run"},
	})
	cliconv.WithNextSteps(upgradeRunCmd, []cliconv.NextStep{
		{Suggest: "ctxt upgrade status", Reason: "track progress while the worker runs (or pair with --watch)"},
		{Suggest: "ctxt upgrade plan", Reason: "confirm the targeted family transition cleared after the run"},
	})
}

// runUpgradeStatus implements `ctxt upgrade status` (+ --watch).
func runUpgradeStatus(cmd *cobra.Command, _ []string) error {
	client, err := newDpkmsClient(cmd, statusTimeout)
	if err != nil {
		return err
	}
	watch, _ := cmd.Flags().GetBool("watch")
	interval, _ := cmd.Flags().GetInt("interval")
	if interval < 1 {
		interval = 2
	}

	if !watch {
		return upgradeStatusOnce(cmd, client)
	}

	ticker := time.NewTicker(time.Duration(interval) * time.Second)
	defer ticker.Stop()
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		fmt.Fprint(cmd.OutOrStdout(), "\033[H\033[2J")
		err := upgradeStatusOnce(cmd, client)

		// Exit cleanly when the upgrade returns to idle so --watch is
		// usable in scripts ("wait until upgrade is done").
		env, ferr := fetchUpgradeHealthz(ctx, client)
		if ferr == nil && (env.Upgrade == nil || env.Upgrade.State == string(upgrade.StateIdle)) {
			return nil
		}
		if err != nil {
			fmt.Fprintf(cmd.ErrOrStderr(), "warning: %v\n", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// upgradeStatusOnce performs one /healthz fetch and renders just the
// upgrade envelope. Returns an error (non-zero exit) only when the
// envelope reports state=failed or the request itself fails.
func upgradeStatusOnce(cmd *cobra.Command, client *dpkmsclient.Client) error {
	env, err := fetchUpgradeHealthz(cmd.Context(), client)
	if err != nil {
		return fmt.Errorf("healthcheck %s: %w", client.URL(), err)
	}

	if isJSONOutput() {
		// JSON mode emits the upgrade sub-envelope directly so jq
		// pipelines can target it without indexing into .upgrade.
		// Idle is represented as {"state":"idle"} for shape stability.
		payload := env.Upgrade
		if payload == nil {
			payload = &upgradeEnvelope{State: string(upgrade.StateIdle)}
		}
		if err := outputJSON(cmd.OutOrStdout(), payload); err != nil {
			return err
		}
	} else {
		renderUpgradeStatus(cmd.OutOrStdout(), env.Upgrade)
	}

	// GENERIC by construction: the daemon answered, the upgrade failed.
	// last_error is free text from the worker (often a provider's
	// "connection refused"), so it must not reach the message classifier.
	if env.Upgrade != nil && env.Upgrade.State == string(upgrade.StateFailed) {
		return output.GenericError("upgrade failed: " + env.Upgrade.LastError)
	}
	return nil
}

// renderUpgradeStatus prints the human-readable view per the upgrade-status spec.
func renderUpgradeStatus(w io.Writer, up *upgradeEnvelope) {
	if up == nil || up.State == string(upgrade.StateIdle) || up.State == "" {
		fmt.Fprintln(w, "Upgrade state: idle")
		if up != nil {
			renderRederiveLeftovers(w, up)
		}
		return
	}
	fmt.Fprintf(w, "Upgrade state: %s\n", up.State)
	if up.Bucket != "" {
		fmt.Fprintf(w, "  Bucket:    %s\n", up.Bucket)
	}
	if up.Target != "" {
		fmt.Fprintf(w, "  Target:    %s\n", up.Target)
	}
	if up.State == string(upgrade.StateInProgress) && up.Total > 0 {
		pct := int(up.Progress*100 + 0.5)
		fmt.Fprintf(w, "  Progress:  %d/%d (%d%%)\n", up.Done, up.Total, pct)
		fmt.Fprintf(w, "  ETA:       %ds\n", up.EtaSeconds)
		if up.StartedAt != "" {
			fmt.Fprintf(w, "  Started:   %s\n", up.StartedAt)
		}
	}
	if up.State == string(upgrade.StateFailed) && up.Total > 0 {
		fmt.Fprintf(w, "  Progress:  %d/%d\n", up.Done, up.Total)
	}
	if up.Failed > 0 {
		fmt.Fprintf(w, "  Failed:    %d objects\n", up.Failed)
	}
	if up.State == string(upgrade.StateFailed) && up.LastError != "" {
		fmt.Fprintf(w, "  Last error: %s\n", up.LastError)
	}
	renderRederiveLeftovers(w, up)
}

// renderRederiveLeftovers prints what the automatic re-derive left as
// stored: the deferred pipelines (with the reason) and the skips held for
// the current targets by reason, in a stable order.
func renderRederiveLeftovers(w io.Writer, up *upgradeEnvelope) {
	if len(up.Deferred) > 0 {
		fmt.Fprintln(w, "  Deferred (work would not stay on this machine):")
		for _, d := range up.Deferred {
			fmt.Fprintf(w, "    %s: %d objects: %s\n", d.Pipeline, d.Objects, d.Reason)
		}
	}
	if len(up.Stopped) > 0 {
		fmt.Fprintln(w, "  Stopped (five tries in a row; the rest waits for a later start):")
		for _, st := range up.Stopped {
			groups := ""
			if st.Groups > 1 {
				groups = fmt.Sprintf(" (%d groups)", st.Groups)
			}
			fmt.Fprintf(w, "    %s%s: %s: %s\n", st.Pipeline, groups, st.Kind, st.Cause)
		}
	}
	renderKnowledgeStatus(w, up.Knowledge)
	if len(up.Skipped) > 0 {
		reasons := make([]string, 0, len(up.Skipped))
		for r := range up.Skipped {
			reasons = append(reasons, r)
		}
		sort.Strings(reasons)
		fmt.Fprintln(w, "  Skipped:")
		for _, r := range reasons {
			fmt.Fprintf(w, "    %s: %d\n", r, up.Skipped[r])
		}
	}
}

// renderKnowledgeStatus prints the knowledge steps that follow a re-derive:
// the claim-link jobs, the entity merge pass and the stale entities.
func renderKnowledgeStatus(w io.Writer, k *upgrade.Knowledge) {
	if k == nil {
		return
	}
	l := k.Links
	fmt.Fprintf(w, "  Claim links: %d linked, %d queued for the daemon, %d pending, %d failed\n", l.Linked, l.Queued, l.Pending, l.Failed)
	for _, n := range l.Notes {
		fmt.Fprintf(w, "    note: %s\n", n)
	}
	if m := k.Merge; m != nil {
		fmt.Fprintf(w, "  Entity merge: %d merged, %d in the review queue, %d ruled out, %d model calls\n", m.Merged, m.Pending, m.Distinct, m.ModelCalls)
		for _, n := range m.Notes {
			fmt.Fprintf(w, "    note: %s\n", n)
		}
	}
	if k.StaleEntities > 0 {
		fmt.Fprintf(w, "  Entities no document mentions any more: %d (old namespace; never merged across namespaces)\n", k.StaleEntities)
	}
}

// runUpgradePlan implements `ctxt upgrade plan` — the predicate-driven
// preview of pending work (ADR-070 §1).
//
// For each pipeline registered in the in-process registry, plan parses every
// `pipeline` value in the `objects` table and counts rows whose version is
// strictly older than the registry's currently-installed version for the
// same family. Each pending family transition surfaces as a row plus the
// concrete `ctxt upgrade run --filter` invocation that would clear it.
//
// reindex_auto and reingest_all are summarised at a glance: reindex_auto is
// driven by signature comparison (handled out-of-band by signature detection and the
// daemon's startup path); reingest_all is reserved for embedding-model
// swaps and out of scope here.
func runUpgradePlan(cmd *cobra.Command, _ []string) error {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	out := cmd.OutOrStdout()

	// The schema check runs before anything opens the store: a normal
	// open (newService) applies pending migrations, so plan reads the
	// version read-only and stops at the schema section when one is
	// pending. The re-ingest buckets read the migrated schema.
	schema, err := previewSchema(ctx)
	if err != nil {
		return fmt.Errorf("upgrade plan: %w", err)
	}
	if schema.Pending() {
		if isJSONOutput() {
			return outputJSON(out, map[string]any{"schema": schema})
		}
		fmt.Fprintln(out, "Upgrade plan:")
		renderSchemaPreview(out, schema)
		fmt.Fprintln(out, "  reindex_auto, reingest_selective, reingest_all:")
		fmt.Fprintln(out, "    not computed until the schema migration runs (plan never migrates)")
		return nil
	}

	svc, cleanup, err := newService(cmd)
	if err != nil {
		return fmt.Errorf("upgrade plan: %w", err)
	}
	defer cleanup()

	db, err := upgradeServiceDB(svc)
	if err != nil {
		return err
	}

	plan, total, err := computeReingestSelectivePlan(ctx, db, svc.Pipes)
	if err != nil {
		return fmt.Errorf("upgrade plan: %w", err)
	}

	if isJSONOutput() {
		// JSON shape mirrors the human-readable layout so jq pipelines can
		// pluck either the per-bucket sub-tree or just the total.
		payload := map[string]any{
			"schema": schema,
			"reindex_auto": map[string]any{
				"summary": "objects_fts: signature ok (no rebuild needed)",
			},
			"reingest_selective": map[string]any{
				"transitions":   plan,
				"total_objects": total,
			},
			"reingest_all": map[string]any{
				"summary": "none",
			},
			"total_objects_pending": total,
		}
		return outputJSON(out, payload)
	}

	fmt.Fprintln(out, "Upgrade plan:")
	renderSchemaPreview(out, schema)
	fmt.Fprintln(out, "  reindex_auto:")
	fmt.Fprintln(out, "    objects_fts: signature ok (no rebuild needed)")
	fmt.Fprintln(out, "  reingest_selective:")
	if len(plan) == 0 {
		fmt.Fprintln(out, "    none")
	} else {
		// Deterministic ordering for human-readable output: sort by the
		// "from→to" key so successive `ctxt upgrade plan` runs produce the
		// same line order and operators can diff them.
		keys := make([]string, 0, len(plan))
		for k := range plan {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			row := plan[k]
			fmt.Fprintf(out, "    %s: %d objects\n", k, row.Count)
			fmt.Fprintf(out, "      Run: ctxt upgrade run --filter pipeline=%s\n", row.From)
		}
	}
	fmt.Fprintln(out, "  reingest_all:")
	fmt.Fprintln(out, "    none")
	fmt.Fprintln(out)
	fmt.Fprintf(out, "Total objects pending: %d\n", total)
	return nil
}

// schemaPreview is the schema section of `ctxt upgrade plan`: the
// configured store's schema version against the latest this binary
// migrates to, read without migrating.
type schemaPreview struct {
	Backend string `json:"backend"`
	storage.SchemaStatus
	// Pending mirrors SchemaStatus.Pending for JSON consumers.
	PendingFlag bool `json:"pending"`
	// SnapshotDir is where the next open writes its pre-migration
	// snapshot; empty when it writes none (nothing pending, new
	// database, Postgres, or storage.migrate_snapshot=false).
	SnapshotDir string `json:"snapshot_dir,omitempty"`
}

// previewSchema reads the configured store's schema version read-only
// (storageutil.CheckSchema), resolving the store the way newService
// does.
func previewSchema(ctx context.Context) (schemaPreview, error) {
	typ := cfg.Storage.Type
	if typ == "" {
		typ = storageTypeSQLite
	}
	path, err := resolveStoragePath()
	if err != nil {
		return schemaPreview{}, err
	}
	if path == "" {
		return schemaPreview{}, errors.New("storage path not configured")
	}
	st, err := storageutil.CheckSchema(ctx, typ, path)
	if err != nil {
		return schemaPreview{}, err
	}
	p := schemaPreview{Backend: typ, SchemaStatus: st, PendingFlag: st.Pending()}
	if typ == storageTypeSQLite && st.Pending() && !st.New && cfg.Storage.MigrateSnapshot {
		p.SnapshotDir = sqlite.SnapshotDir(path)
	}
	return p, nil
}

// renderSchemaPreview prints the schema section of the human plan.
func renderSchemaPreview(w io.Writer, p schemaPreview) {
	fmt.Fprintln(w, "  schema:")
	switch {
	case p.Pending() && p.New:
		fmt.Fprintf(w, "    new database; next open creates schema v%d\n", p.Target)
	case p.Pending():
		next := "next open will snapshot to " + p.SnapshotDir
		switch {
		case p.Backend == "postgres":
			next = "next open migrates without a snapshot (Postgres: take a pg_dump first)"
		case p.SnapshotDir == "":
			next = "next open migrates without a snapshot (storage.migrate_snapshot=false)"
		}
		fmt.Fprintf(w, "    v%d → v%d pending; %s\n", p.Current, p.Target, next)
	case p.Ahead():
		fmt.Fprintf(w, "    v%d is newer than this binary's v%d; upgrade ctxt\n", p.Current, p.Latest)
	default:
		fmt.Fprintf(w, "    v%d current\n", p.Current)
	}
}

// reingestSelectiveRow is one (from→to) transition in the upgrade plan.
type reingestSelectiveRow struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Count int    `json:"count"`
}

// computeReingestSelectivePlan iterates the `objects` table once, parses
// each `pipeline` stamp, and groups rows by (family, currentVersion). For
// each (family, oldVer) where oldVer < currentVer, emits a row keyed
// "<from>→<to>".
//
// One pass over the table avoids N+1 queries when the registry has many
// families. Cost: ~O(rows × registries) for the per-row family lookup,
// trivially cheap for any operator-scale corpus.
func computeReingestSelectivePlan(ctx context.Context, db *sql.DB, reg pipeline.Registry) (map[string]reingestSelectiveRow, int, error) {
	rows, err := db.QueryContext(ctx, "SELECT pipeline, COUNT(*) FROM objects WHERE pipeline IS NOT NULL AND pipeline != '' GROUP BY pipeline")
	if err != nil {
		return nil, 0, fmt.Errorf("plan: scan pipelines: %w", err)
	}
	defer rows.Close()

	out := map[string]reingestSelectiveRow{}
	total := 0
	for rows.Next() {
		var stamp string
		var count int
		if err := rows.Scan(&stamp, &count); err != nil {
			return nil, 0, fmt.Errorf("plan: scan row: %w", err)
		}
		family, ver, ok := pipeline.ParseVersionedName(stamp)
		if !ok {
			continue
		}
		curVer, known := service.CurrentVersionForFamily(reg, family)
		if !known || ver >= curVer {
			continue
		}
		from := pipeline.FormatVersionedName(family, ver)
		to := pipeline.FormatVersionedName(family, curVer)
		key := from + " → " + to
		out[key] = reingestSelectiveRow{From: from, To: to, Count: count}
		total += count
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("plan: rows: %w", err)
	}
	return out, total, nil
}

// upgradeServiceDB extracts the underlying *sql.DB from an in-process
// *service.Service. Returns an error when the configured storage backend is
// not the SQLite driver — the in-process upgrade flow only supports SQLite
// (S3 / future remote backends will go through the daemon's gRPC endpoint).
func upgradeServiceDB(svc *service.Service) (*sql.DB, error) {
	if svc == nil {
		return nil, errors.New("upgrade: service has no storage")
	}
	d, ok := svc.Store(asOwner(context.Background())).(*sqlite.Driver)
	if !ok {
		return nil, errors.New("upgrade: only SQLite storage supports in-process upgrade run")
	}
	return d.DB(), nil
}

// runUpgradeRun executes the reingest_selective worker against a parsed
// selector (ADR-070 §1). The bucket-3 (`--all`) form is reserved
// for an embedding-model-swap worker that lands in a future task; for now
// this command refuses with a pointer to ADR-070.
//
// Flow:
//  1. Parse --filter/--where into a Selector. --filter compiles to
//     `pipeline=<value>` and refuses bare values without a `@vN` suffix.
//     --where compiles to `where:<predicate>` and runs through SQLite's
//     EXPLAIN QUERY PLAN to validate before iteration starts.
//  2. Open the in-process service through `newPipelineService()`: its
//     registry is the daemon's, with the per-pipeline overrides and
//     installed steps (no daemon round-trip needed for SQLite).
//  3. Wire upgrade.Manager to the same shadow-state file dpkms uses so
//     the banner middleware and `ctxt upgrade status` see live progress
//     across processes.
//  4. Worker.Run blocks until done, ctx-cancelled, or budget exceeded.
//
// refuseDaemonOnlyPipelines refuses, before anything runs, a selector
// matching objects of a pipeline that needs the browser while
// browser.enabled is set: the daemon starts the browser and re-derives
// those, this process has none and would refuse every one of them as
// unavailable. With the browser disabled the daemon lacks it too, and
// both refuse those objects alike.
func refuseDaemonOnlyPipelines(ctx context.Context, db *sql.DB, sel *upgrade.Selector) error {
	if cfg == nil || !cfg.Browser.Enabled {
		return nil
	}
	stamps, err := sel.MatchingPipelines(ctx, db)
	if err != nil {
		return fmt.Errorf("upgrade run: %w", err)
	}
	defs := builtins.Defs()
	var families []string
	for _, stamp := range stamps {
		family, _, ok := pipeline.ParseVersionedName(stamp)
		if !ok {
			family = stamp
		}
		if slices.Contains(defs[family].Providers, "browser") && !slices.Contains(families, family) {
			families = append(families, family)
		}
	}
	if len(families) == 0 {
		return nil
	}
	e := output.UsageError(fmt.Sprintf(
		"upgrade run: selector %q matches %s objects, which need the browser: a daemon-only capability, so ctxt cannot re-derive them",
		sel.Raw(), strings.Join(families, ", ")))
	e.SuggestedFix = "let the daemon re-derive them (dpkms serve with browser.enabled), or narrow the selector to other pipelines"
	return e
}

// upgradeReanalyzer is what `upgrade run` re-analyzes objects with: the
// service. Tests substitute a wrapper.
var upgradeReanalyzer = func(svc *service.Service) interface {
	ReanalyzeObject(ctx context.Context, id string) (string, float64, error)
} {
	return svc
}

func runUpgradeRun(cmd *cobra.Command, _ []string) error {
	all, _ := cmd.Flags().GetBool("all")
	consent, _ := cmd.Flags().GetString("i-understand-the-cost")
	dryRun, _ := cmd.Flags().GetBool("dry-run")
	filter, _ := cmd.Flags().GetString("filter")
	whereExpr, _ := cmd.Flags().GetString("where")
	rateLimit, _ := cmd.Flags().GetInt("rate-limit")
	budget, _ := cmd.Flags().GetFloat64("budget")

	// Bucket-3 refusal. Keep the consent-guard message ahead of the
	// out-of-scope message so operators who type `--all
	// --i-understand-the-cost ...` still see the right error.
	if all {
		if consent == "" {
			return errors.New("--all requires --i-understand-the-cost <sha> (the consent SHA appears in the release notes)")
		}
		return errors.New("upgrade run: --all (reingest_all bucket) is not implemented; the embedding-model-swap worker lands in a future release (see ADR-070 §Decision item 1)")
	}

	if filter == "" && whereExpr == "" {
		return errors.New("upgrade run: --filter <selector> or --where <predicate> required (or --all --i-understand-the-cost <sha> for full re-ingest)")
	}

	// --filter and --where are aliases at the user level: --filter
	// compiles via parsePipelineFilter, --where via parseWhereSelector.
	// They mutually exclude — passing both is operator error.
	if filter != "" && whereExpr != "" {
		return errors.New("upgrade run: pass --filter OR --where, not both")
	}
	selectorStr := filter
	if whereExpr != "" {
		selectorStr = "where:" + whereExpr
	}

	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	svc, cleanup, err := newPipelineService(cmd)
	if err != nil {
		return fmt.Errorf("upgrade run: %w", err)
	}
	defer cleanup()

	db, err := upgradeServiceDB(svc)
	if err != nil {
		return err
	}

	sel, err := upgrade.ParseSelectorWithDB(selectorStr, db)
	if err != nil {
		return fmt.Errorf("upgrade run: %w", err)
	}

	// Wire the same shadow file dpkms writes (and `ctxt upgrade status`
	// reads). When the daemon is also running, only one of the two
	// processes will hold the in-progress state at a time; the other
	// observes via /healthz or the shadow file. Cross-process locking
	// (e.g. flock on the shadow path) is a follow-up — for now the
	// worker's Manager.Start guard is single-process.
	shadowPath := ""
	if runDir, runErr := config.RunDir(dataDir()); runErr == nil {
		shadowPath = filepath.Join(runDir, "upgrade-state.json")
	}
	mgr := upgrade.NewManager(shadowPath)

	worker := upgrade.NewWorker(db, upgradeReanalyzer(svc), mgr, svc.Bus)

	// The run reads and rewrites every matching object whoever owns it,
	// as the daemon's re-derive does; a context with no viewer is refused.
	ctx = asOwner(ctx)

	if err := refuseDaemonOnlyPipelines(ctx, db, sel); err != nil {
		return err
	}
	if budget > 0 {
		if err := refuseUnpricedModels(ctx, cmd.ErrOrStderr(), db, sel); err != nil {
			return err
		}
	}

	out := cmd.OutOrStdout()
	if dryRun {
		count, err := sel.CountMatching(ctx, db)
		if err != nil {
			return fmt.Errorf("upgrade run --dry-run: %w", err)
		}
		if isJSONOutput() {
			return outputJSON(out, map[string]any{
				"dry_run":  true,
				"selector": sel.Raw(),
				"matches":  count,
			})
		}
		fmt.Fprintf(out, "Dry run: selector %q matches %d objects.\n", sel.Raw(), count)
		fmt.Fprintln(out, "(no changes made; remove --dry-run to execute)")
		// Still emit the plan-computed event so downstream subscribers
		// (audit log, telemetry) see the planning step.
		_ = worker.Run(ctx, sel, upgrade.WorkerOpts{DryRun: true})
		return nil
	}

	runErr := worker.Run(ctx, sel, upgrade.WorkerOpts{
		RateLimit: rateLimit,
		BudgetUSD: budget,
	})
	sum, ran := worker.LastRun()
	if runErr != nil {
		if !ran {
			return fmt.Errorf("upgrade run: %w", runErr)
		}
		// An interrupted or over-budget run reports what it reached.
		if isJSONOutput() {
			if err := outputJSON(out, map[string]any{
				"selector":  sel.Raw(),
				"stopped":   true,
				"error":     runErr.Error(),
				"processed": sum.Processed,
				"failed":    sum.Failed,
				"skipped":   sum.Skipped,
			}); err != nil {
				return err
			}
		} else {
			fmt.Fprintf(out, "Re-ingest stopped for selector %q: %d processed, %d failed, %d skipped.\n",
				sel.Raw(), sum.Processed, sum.Failed, sum.Skipped)
		}
		return fmt.Errorf("upgrade run: %w", runErr)
	}
	if isJSONOutput() {
		if err := outputJSON(out, map[string]any{
			"selector":  sel.Raw(),
			"processed": sum.Processed,
			"failed":    sum.Failed,
			"skipped":   sum.Skipped,
		}); err != nil {
			return err
		}
	} else {
		fmt.Fprintf(out, "Re-ingest complete for selector %q: %d processed, %d failed, %d skipped.\n",
			sel.Raw(), sum.Processed, sum.Failed, sum.Skipped)
	}
	if sum.Failed > 0 {
		return fmt.Errorf("upgrade run: %d objects failed (left as stored)", sum.Failed)
	}
	return nil
}

// fetchUpgradeHealthz issues GET /healthz and decodes only the fields
// `ctxt upgrade` cares about. Other top-level fields pass through
// silently. A 503 (a failed health check) still carries the upgrade
// sub-envelope, so its body is decoded like a 200's.
func fetchUpgradeHealthz(ctx context.Context, client *dpkmsclient.Client) (upgradeHealthzPayload, error) {
	var env upgradeHealthzPayload
	err := client.Get(ctx, "/healthz", nil, &env)
	if body, ok := unavailableBody(err); ok {
		if jerr := json.Unmarshal(body, &env); jerr != nil {
			return upgradeHealthzPayload{}, err
		}
		return env, nil
	}
	return env, err
}
