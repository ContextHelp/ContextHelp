package cmd

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/claimlink"
	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

var claimCmd = &cobra.Command{
	Use:   "claim",
	Short: "List and show the claims quoted from your knowledge",
	Long: `A claim is one atomic statement an object makes, kept with the exact
passage that states it. The passage (the quote) is copied from the object's
text and its position in that text is recorded, so a claim can always be
traced back to where it was written, in the language it was written in.

Claims are extracted when an object is analysed, from the whole text up to
a cap, and only when a model is configured. They are visible only with the
object they come from.`,
}

var claimListCmd = &cobra.Command{
	Use:   "list",
	Short: "List claims",
	Long: `List claims with their language, kind, date, the entities they are about
and the quote. Without filters, the claims of the most recent objects.

  --object   only the claims of this object
  --entity   only claims about this entity (slug, @mention or URI)
  --lang     only claims whose passage is in this language (fr, en, ...)
  --kind     only fact, event, decision, open_question or commitment
  --limit    at most this many (default 50)

Exit codes:
  0   listed (possibly nothing)
  2   usage error (unknown kind)
  3   the object does not exist`,
	Args: cobra.NoArgs,
	RunE: runClaimList,
}

var claimShowCmd = &cobra.Command{
	Use:   "show <claim-id>",
	Short: "Show one claim with its quote and where it sits in the text",
	Long: `Show a claim by ID (<object-id>/claim/<n>): the proposition, the verbatim
quote with its start and end offsets (characters) in the object's text,
language, kind, the date it holds and where that date came from, and the
entities it is about. When the object's text is readable, source_verified
says whether the quote is the text at those offsets.

Exit codes:
  0   shown
  2   usage error (not a claim ID)
  3   the claim does not exist, or its object is not visible to you`,
	Args: cobra.ExactArgs(1),
	RunE: runClaimShow,
}

var claimLinksCmd = &cobra.Command{
	Use:   "links <object-id | claim-id>",
	Short: "List the links between claims: duplicates, complements, supersedes, contradicts",
	Long: `List how the claims of an object (or one claim) relate to claims of other
objects, in any language. A background job judges each pair of claims that are
about the same entity, once, with a local model:

  duplicates   the same statement, possibly translated
  complements  each adds to the other, with no conflict
  supersedes   the newer statement replaces the older; only when both claims
               carry dates that order them, shown newer first
  contradicts  they cannot both be true; order_unknown means the model saw an
               update but the dates did not say which is newer

Each link shows the two claims, the model's confidence and reason, who found
it and when. Links appear only when you can see both objects. A link flagged
number_mismatch joins two quotes whose figures differ.

  --type    only duplicates, complements, supersedes or contradicts
  --limit   at most this many (default 100)

An object whose pairs were cut by the per-object bounds carries link_truncated
in its metadata.

Exit codes:
  0   listed (possibly nothing)
  2   usage error (unknown type, not an object or claim ID)
  3   the object or claim does not exist, or is not visible to you`,
	Args: cobra.ExactArgs(1),
	RunE: runClaimLinks,
}

func init() {
	rootCmd.AddCommand(claimCmd)
	claimCmd.AddCommand(claimListCmd, claimShowCmd, claimLinksCmd)

	claimLinksCmd.Flags().String("type", "", "only this link type: duplicates, complements, supersedes, contradicts")
	claimLinksCmd.Flags().Int("limit", 0, "at most this many links (default 100)")
	cliconv.WithSideEffect(claimLinksCmd, cliconv.SideEffectRead)
	cliconv.WithIdempotency(claimLinksCmd, cliconv.IdempotencyYes)
	cliconv.WithExamples(claimLinksCmd, []cliconv.Example{
		{Title: "How an object's claims relate to others", Command: "ctxt claim links obj_01H"},
		{Title: "Where one claim is contradicted", Command: "ctxt claim links obj_01H/claim/2 --type contradicts"},
	})
	cliconv.WithNextSteps(claimLinksCmd, []cliconv.NextStep{
		{Suggest: "ctxt claim show <claim-id>", Reason: "read the quote behind either side of a link"},
	})

	claimListCmd.Flags().String("object", "", "only the claims of this object")
	claimListCmd.Flags().String("entity", "", "only claims about this entity (slug, @mention or URI)")
	claimListCmd.Flags().String("lang", "", "only claims whose passage is in this language")
	claimListCmd.Flags().String("kind", "", "only this kind: "+strings.Join(storage.ClaimKinds, ", "))
	claimListCmd.Flags().Int("limit", 0, "at most this many claims (default 50)")

	for _, c := range []*cobra.Command{claimListCmd, claimShowCmd} {
		cliconv.WithSideEffect(c, cliconv.SideEffectRead)
		cliconv.WithIdempotency(c, cliconv.IdempotencyYes)
	}
	cliconv.WithExamples(claimListCmd, []cliconv.Example{
		{Title: "Claims of one object", Command: "ctxt claim list --object obj_01H"},
		{Title: "What the French passages say about an entity", Command: "ctxt claim list --entity concept/allemagne --lang fr"},
		{Title: "Open questions, as JSON", Command: "ctxt claim list --kind open_question --format json"},
	})
	cliconv.WithExamples(claimShowCmd, []cliconv.Example{
		{Title: "One claim and its quote", Command: "ctxt claim show obj_01H/claim/0"},
	})
	cliconv.WithNextSteps(claimListCmd, []cliconv.NextStep{
		{Suggest: "ctxt claim show <claim-id>", Reason: "see the quote and its offsets in the text"},
	})
}

func runClaimList(cmd *cobra.Command, _ []string) error {
	var q dpkmsclient.ClaimQuery
	q.Object, _ = cmd.Flags().GetString("object")
	q.Entity, _ = cmd.Flags().GetString("entity")
	q.Lang, _ = cmd.Flags().GetString("lang")
	q.Kind, _ = cmd.Flags().GetString("kind")
	q.Limit, _ = cmd.Flags().GetInt("limit")
	if q.Kind != "" && !validClaimKind(q.Kind) {
		return output.UsageError(fmt.Sprintf("claim list: kind %q, want one of %s", q.Kind, strings.Join(storage.ClaimKinds, ", ")))
	}
	client, err := newEntityClient(cmd)
	if err != nil {
		return err
	}
	claims, err := client.ListClaims(cmd.Context(), q)
	if err != nil {
		return fmt.Errorf("claim list: %w", err)
	}
	if claims == nil {
		claims = []storage.ClaimView{}
	}
	if isJSONOutput() {
		return outputJSON(cmd.OutOrStdout(), claims)
	}
	rows := make([][]string, 0, len(claims))
	for _, c := range claims {
		rows = append(rows, []string{c.ID, c.Lang, c.Kind, c.AsOf, strings.Join(c.Entities, ", "), oneLine(c.Quote, 70)})
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Claims (%d)\n\n", len(claims))
	printTable(cmd.OutOrStdout(), []string{"Claim", "Lang", "Kind", "As of", "Entities", "Quote"}, rows)
	return nil
}

func runClaimShow(cmd *cobra.Command, args []string) error {
	ref, err := storage.ParseNodeID(args[0])
	if err != nil || ref.NodeType != storage.NodeTypeClaim {
		return output.UsageError(fmt.Sprintf("claim show: %q is not a claim ID (<object-id>/claim/<n>)", args[0]))
	}
	client, err := newEntityClient(cmd)
	if err != nil {
		return err
	}
	c, err := client.GetClaim(cmd.Context(), ref.ObjectID, ref.Ordinal)
	if err != nil {
		return fmt.Errorf("claim show: %w", err)
	}
	if isJSONOutput() {
		return outputJSON(cmd.OutOrStdout(), c)
	}
	w := cmd.OutOrStdout()
	fmt.Fprintf(w, "Claim        %s\nObject       %s\nProposition  %s\n", c.ID, c.ObjectID, c.Proposition)
	fmt.Fprintf(w, "Quote        %s\nOffsets      %d-%d (characters)\n", c.Quote, c.QuoteStart, c.QuoteEnd)
	fmt.Fprintf(w, "Language     %s\nKind         %s\n", orDash(c.Lang), orDash(c.Kind))
	if c.AsOf != "" {
		fmt.Fprintf(w, "As of        %s (%s)\n", c.AsOf, c.AsOfBasis)
	}
	if len(c.Entities) > 0 {
		fmt.Fprintf(w, "About        %s\n", strings.Join(c.Entities, ", "))
	}
	if c.SourceVerified != nil {
		fmt.Fprintf(w, "Verified     %s\n", strconv.FormatBool(*c.SourceVerified))
	}
	return nil
}

func validClaimKind(k string) bool {
	for _, v := range storage.ClaimKinds {
		if v == k {
			return true
		}
	}
	return false
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// oneLine is s on one line, cut to max characters with an ellipsis.
func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}

func runClaimLinks(cmd *cobra.Command, args []string) error {
	var q dpkmsclient.ClaimLinkQuery
	q.Type, _ = cmd.Flags().GetString("type")
	q.Limit, _ = cmd.Flags().GetInt("limit")
	if q.Type != "" && !validClaimLinkType(q.Type) {
		return output.UsageError(fmt.Sprintf("claim links: type %q, want one of duplicates, complements, supersedes, contradicts", q.Type))
	}
	if ref, err := storage.ParseNodeID(args[0]); err == nil {
		if ref.NodeType != storage.NodeTypeClaim {
			return output.UsageError(fmt.Sprintf("claim links: %q is not an object or claim ID", args[0]))
		}
		q.Claim = args[0]
	} else {
		q.Object = args[0]
	}
	client, err := newEntityClient(cmd)
	if err != nil {
		return err
	}
	links, err := client.ListClaimLinks(cmd.Context(), q)
	if err != nil {
		return fmt.Errorf("claim links: %w", err)
	}
	if links == nil {
		links = []claimlink.LinkView{}
	}
	if isJSONOutput() {
		return outputJSON(cmd.OutOrStdout(), links)
	}
	w := cmd.OutOrStdout()
	fmt.Fprintf(w, "Claim links (%d)\n", len(links))
	for _, l := range links {
		flags := ""
		if l.OrderUnknown {
			flags += " order_unknown"
		}
		if l.NumberMismatch {
			flags += " number_mismatch"
		}
		fmt.Fprintf(w, "\n%s%s  confidence %.2f\n", l.Type, flags, l.Confidence)
		for _, e := range []claimlink.LinkEnd{l.From, l.To} {
			fmt.Fprintf(w, "  %s [%s %s] %s\n", e.ClaimID, orDash(e.Lang), orDash(e.AsOf), oneLine(e.Proposition, 90))
		}
		if l.Reason != "" {
			fmt.Fprintf(w, "  why: %s\n", oneLine(l.Reason, 120))
		}
		if l.DetectedBy != "" {
			fmt.Fprintf(w, "  by %s (%s) %s\n", l.DetectedBy, orDash(l.Model), l.DetectedAt)
		}
	}
	return nil
}

func validClaimLinkType(t string) bool {
	switch t {
	case "duplicates", "complements", "supersedes", "contradicts":
		return true
	}
	return false
}
