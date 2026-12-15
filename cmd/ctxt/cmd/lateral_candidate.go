package cmd

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/autopromote"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/daemon"
)

var lateralCandidateCmd = &cobra.Command{
	Use:   "candidate",
	Short: "Record lateral discovery outcomes on the instance",
}

var lateralCandidateAddCmd = &cobra.Command{
	Use:   "add",
	Short: "Record a lateral candidate, or a known identity, found from a captured object",
	Long: `Record what lateral discovery found from a captured object (--parent).

With --url, --type and --expires-at the candidate is new: the instance stores it as a
probationary lateral_candidate object with a discovered_by edge to the
parent. Giving the same --identity-key again stores nothing new and
prints the existing candidate.

With --refers-to <entity slug> the identity was already known: no
candidate is stored, the parent gets a refers_to_canonical edge to that
entity. Give --url/--type or --refers-to, not both.

Owner only: any other principal is refused (exit 5). An unknown parent or
entity exits 3. JSON output (--format json) is the instance's answer:
candidate_id, edge and existing.`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) > 0 {
			return output.UsageError("ctxt lateral candidate add takes no arguments; use flags")
		}
		return nil
	},
	RunE: runLateralCandidateAdd,
}

var lateralCandidatePromoteCmd = &cobra.Command{
	Use:   "promote <candidate-id>",
	Short: "Promote a lateral candidate to an entity carrying its identity key",
	Long: `Promote a probationary lateral candidate: the instance creates an entity
(slug from the candidate's identity key, namespace the candidate type) and
records the key on it, so lateral discovery treats that identity as known
from then on; the candidate is marked promoted. Promoting again changes
nothing.

Owner only (exit 5 otherwise). An unknown candidate exits 3; a candidate
without an identity key is refused (exit 2). JSON output (--format json)
is entity_slug and existing.`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 1 {
			return output.UsageError("give one candidate: ctxt lateral candidate promote <candidate-id>")
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		client, err := newDpkmsClient(cmd, dpkmsclient.DefaultTimeout)
		if err != nil {
			return err
		}
		res, err := client.PromoteLateralCandidate(cmd.Context(), args[0])
		if err != nil {
			return err
		}
		if isJSONOutput() {
			return outputJSON(os.Stdout, res)
		}
		verb := "Promoted"
		if res.Existing {
			verb = "Already promoted"
		}
		fmt.Fprintf(cmd.OutOrStdout(), "%s %s to entity %s\n", verb, args[0], res.EntitySlug)
		return nil
	},
}

func init() {
	lateralCmd.AddCommand(lateralCandidateCmd)
	lateralCandidateCmd.AddCommand(lateralCandidateAddCmd, lateralCandidatePromoteCmd, lateralCandidateListCmd)
	cliconv.WithSideEffect(lateralCandidatePromoteCmd, cliconv.SideEffectWrite)
	cliconv.WithIdempotency(lateralCandidatePromoteCmd, cliconv.IdempotencyYes)
	cliconv.WithExamples(lateralCandidatePromoteCmd, []cliconv.Example{
		{Title: "Promote a candidate", Command: "ctxt lateral candidate promote <candidate-id>"},
	})
	cliconv.WithNextSteps(lateralCandidatePromoteCmd, []cliconv.NextStep{
		{When: "to see the entity", Suggest: "ctxt entity show <entity_slug>", Reason: "read the promoted entity"},
	})
	cliconv.MarkHierarchical(lateralCandidateCmd)
	cliconv.WithExamples(lateralCandidateListCmd, []cliconv.Example{
		{Title: "Candidates ready to promote", Command: "ctxt lateral candidate list --state probationary --min-discoveries 2"},
	})
	cliconv.WithNextSteps(lateralCandidateListCmd, []cliconv.NextStep{
		{When: "to promote one", Suggest: "ctxt lateral candidate promote <candidate_id>", Reason: "turn the candidate into an entity"},
	})
	cliconv.WithSideEffect(lateralCandidateListCmd, cliconv.SideEffectRead)
	cliconv.WithIdempotency(lateralCandidateListCmd, cliconv.IdempotencyYes)
	lf := lateralCandidateListCmd.Flags()
	lf.String("state", "", "only candidates in this lifecycle state, e.g. probationary")
	lf.Int("min-discoveries", 0, "only candidates discovered by at least this many distinct posts")
	lf.Int("limit", 0, "most candidates to list (default 100, at most 500)")
	lf.String("after", "", "continue after this cursor, as printed by a previous call")
	cliconv.WithSideEffect(lateralCandidateAddCmd, cliconv.SideEffectWrite)
	cliconv.WithIdempotency(lateralCandidateAddCmd, cliconv.IdempotencyYes)
	cliconv.WithExamples(lateralCandidateAddCmd, []cliconv.Example{
		{Title: "A new candidate", Command: "ctxt lateral candidate add --parent <object-id> --url https://x.com/jack --type x_profile --strategy XStrategy --identity-key x/profile/jack --expires-at 2027-06-01T00:00:00Z"},
		{Title: "An identity already known", Command: "ctxt lateral candidate add --parent <object-id> --refers-to x.profile.jack"},
	})
	cliconv.WithNextSteps(lateralCandidateAddCmd, []cliconv.NextStep{
		{When: "to see what was stored", Suggest: "ctxt show <candidate_id>", Reason: "read the probationary candidate"},
	})
	f := lateralCandidateAddCmd.Flags()
	f.String("parent", "", "the captured object the candidate was discovered from (required)")
	f.String("url", "", "the candidate's URL (a new candidate)")
	f.String("title", "", "the candidate's title")
	f.String("type", "", "the candidate type, e.g. x_profile (a new candidate)")
	f.String("strategy", "", "the strategy that emitted it")
	f.String("identity-key", "", "the candidate's identity key, e.g. x/profile/jack")
	f.String("preview", "", "strategy preview fields as a JSON object")
	f.String("expires-at", "", "when the probationary candidate expires, RFC 3339 (required for a new candidate: the caller owns the lifecycle policy)")
	f.String("discovered-at", "", "when it was discovered, RFC 3339 (default: now)")
	f.String("refers-to", "", "slug of the existing entity the identity already belongs to")
	f.Bool("auto-promote", false, "promote the candidate when enough distinct posts discovered it (the rule lateral start applies)")
	f.String("lateral-config", "", "extra lateral config file, the highest file layer; environment and flags win (read for --auto-promote's default)")
	f.Int("promote-after", 0, "distinct discovering posts that promote with --auto-promote (1 promotes on the first add) (default: lifecycle.promote_after_discoveries of the lateral config, 2; 0 turns it off)")
}

// lateralAddOutput is the add answer plus, with --auto-promote, what the
// promotion rule did.
type lateralAddOutput struct {
	*dpkmsclient.LateralCandidateResult
	AutoPromoted        bool   `json:"auto_promoted,omitempty"`
	EntitySlug          string `json:"entity_slug,omitempty"`
	AutoPromoteConflict bool   `json:"auto_promote_conflict,omitempty"`
	AutoPromoteError    string `json:"auto_promote_error,omitempty"`
}

func runLateralCandidateAdd(cmd *cobra.Command, _ []string) error {
	f := cmd.Flags()
	get := func(name string) string { v, _ := f.GetString(name); return strings.TrimSpace(v) }
	req := dpkmsclient.LateralCandidate{
		ParentID: get("parent"), URL: get("url"), Title: get("title"), CandidateType: get("type"),
		Strategy: get("strategy"), IdentityKey: get("identity-key"), RefersToEntity: get("refers-to"),
	}
	if req.ParentID == "" {
		return output.UsageError("--parent is required")
	}
	if n, _ := f.GetInt("promote-after"); f.Changed("promote-after") && n < 0 {
		return output.UsageError("--promote-after must be 0 (off) or a positive number")
	}
	if p := get("preview"); p != "" {
		if err := json.Unmarshal([]byte(p), &req.Preview); err != nil {
			return output.UsageError("--preview must be a JSON object: " + err.Error())
		}
	}
	if req.URL != "" {
		disc := get("discovered-at")
		if disc == "" {
			disc = time.Now().UTC().Format(time.RFC3339)
		}
		if get("expires-at") == "" {
			return output.UsageError("--expires-at is required for a new candidate")
		}
		req.Lifecycle = &dpkmsclient.LateralLifecycle{State: dpkmsclient.LateralStateProbationary, DiscoveredAt: disc, ExpiresAt: get("expires-at")}
	}
	// Settle the threshold before anything is written: a bad flag or
	// config value must not leave a candidate behind.
	auto, _ := f.GetBool("auto-promote")
	after, _ := f.GetInt("promote-after")
	if auto && !f.Changed("promote-after") {
		lcfg, lerr := daemon.LoadConfig(loadOptionsFromCmd(cmd))
		if lerr != nil {
			return output.UsageError(lerr.Error())
		}
		after = lcfg.Substrate.Lifecycle.PromoteAfterDiscoveries
	}
	client, err := newDpkmsClient(cmd, dpkmsclient.DefaultTimeout)
	if err != nil {
		return err
	}
	res, err := client.AddLateralCandidate(cmd.Context(), req)
	if err != nil {
		return err
	}
	out := lateralAddOutput{LateralCandidateResult: res}
	var promoteErr error
	if auto {
		o, perr := autopromote.Apply(cmd.Context(), client, res, req.IdentityKey, after, slog.New(slog.NewTextHandler(cmd.ErrOrStderr(), nil)))
		switch {
		case perr != nil:
			promoteErr = perr
			out.AutoPromoteError = perr.Error()
		case o.Conflict:
			promoteErr = o.Err
			out.AutoPromoteConflict, out.AutoPromoteError = true, o.Err.Error()
		default:
			out.AutoPromoted, out.EntitySlug = o.Promoted, o.EntitySlug
		}
	}
	// The add succeeded: its answer is printed whatever the promotion did.
	if isJSONOutput() {
		if err := outputJSON(os.Stdout, out); err != nil {
			return err
		}
	} else {
		switch {
		case res.CandidateID == "":
			fmt.Fprintf(cmd.OutOrStdout(), "Linked %s to entity %s (%s)\n", req.ParentID, req.RefersToEntity, res.Edge)
		case res.Existing:
			fmt.Fprintf(cmd.OutOrStdout(), "Candidate %s already recorded\n", res.CandidateID)
		default:
			fmt.Fprintf(cmd.OutOrStdout(), "Recorded candidate %s (%s from %s)\n", res.CandidateID, res.Edge, req.ParentID)
		}
		if out.AutoPromoted {
			fmt.Fprintf(cmd.OutOrStdout(), "Auto-promoted %s to entity %s (%d discoveries)\n", res.CandidateID, out.EntitySlug, res.Discoveries)
		}
	}
	if promoteErr != nil {
		return fmt.Errorf("auto-promote candidate %s: %w", res.CandidateID, promoteErr)
	}
	return nil
}

var lateralCandidateListCmd = &cobra.Command{
	Use:   "list",
	Short: "List lateral candidates with their state and distinct discoveries",
	Long: `List lateral candidates, oldest first, with the facts a promotion policy
reads: the lifecycle state and the number of distinct posts that discovered
the candidate. --state and --min-discoveries narrow the list; --limit bounds it
(default 100, at most 500). One call reads at most 200 candidates, oldest
first; when more remain it prints a cursor to pass as --after.

Owner only: any other principal is refused (exit 5).`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) > 0 {
			return output.UsageError("ctxt lateral candidate list takes no arguments; use flags")
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, _ []string) error {
		f := cmd.Flags()
		state, _ := f.GetString("state")
		minD, _ := f.GetInt("min-discoveries")
		limit, _ := f.GetInt("limit")
		if minD < 0 || limit < 0 {
			return output.UsageError("--min-discoveries and --limit must not be negative")
		}
		client, err := newDpkmsClient(cmd, dpkmsclient.DefaultTimeout)
		if err != nil {
			return err
		}
		after, _ := f.GetString("after")
		list, next, err := client.ListLateralCandidates(cmd.Context(), dpkmsclient.LateralCandidateQuery{State: strings.TrimSpace(state), MinDiscoveries: minD, Limit: limit, After: strings.TrimSpace(after)})
		if err != nil {
			return err
		}
		if isJSONOutput() {
			return outputJSON(os.Stdout, map[string]any{"data": list, "next": next})
		}
		w := cmd.OutOrStdout()
		fmt.Fprintln(w, "CANDIDATE\tSTATE\tIDENTITY KEY\tDISCOVERIES")
		for _, c := range list {
			fmt.Fprintf(w, "%s\t%s\t%s\t%d\n", c.CandidateID, c.State, c.IdentityKey, c.Discoveries)
		}
		if next != "" {
			fmt.Fprintf(w, "more: --after %s\n", next)
		}
		return nil
	},
}
