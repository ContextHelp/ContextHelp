package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
)

var obligationCmd = &cobra.Command{
	Use:   "obligation",
	Short: "Apply data obligations (erase, hold, release) to the instance",
	Long: `Apply bos.obligations/v1 obligation documents to the dpkms instance: the
erase, hold and release orders an authority sends a peer, applied here by
the owner.`,
}

var obligationApplyCmd = &cobra.Command{
	Use:   "apply <file|->",
	Short: "Apply an obligation document (erase, hold or release)",
	Long: `Apply one bos.obligations/v1 obligation document, read from file (- for
stdin): {"id", "kind" (erase, hold or release), "subjects" (source keys),
"effective_at" (RFC 3339), and "hold" for hold and release}. The instance
applies it as the owner and answers its status document; with --format
json the command prints that document as the instance answers it.

What it does is the operator's: the holds it places and releases, and
its erasures (tombstone and audit), are recorded with source and actor
"operator", never as the access authority's. Its ids are the owner's
own: an id the authority used is free here and the other way round. A
release of a hold the authority placed is refused and nothing is
released (exit 4).

Applied: prints what it acted on and the receipt's subject digest.
Sending the same document again replays the stored status; the same id
with another body is refused (exit 4).

An erase is all-or-nothing. While the instance's key is unavailable and
a sealed page set note is stored, it erases nothing: the obligation is
accepted and pending, with no receipt (HTTP 202), and the command exits
70. Nothing retries it: run the same command with the same document again
once the key is back, and the erase runs again. A subject under an
active hold is refused and nothing is erased (exit 4).

The command is destructive: kit's gate requires --confirm-token, the
token it prints when run without one. The document goes through POST
/api/v1/obligations (delete:objects, owner only; never a browser
session).`,
	Args: cobra.ExactArgs(1),
	RunE: runObligationApply,
}

func init() {
	rootCmd.AddCommand(obligationCmd)
	obligationCmd.AddCommand(obligationApplyCmd)
	cliconv.WithSideEffect(obligationApplyCmd, cliconv.SideEffectDestructive)
	cliconv.WithDestructiveToken(obligationApplyCmd)
	cliconv.WithIdempotency(obligationApplyCmd, cliconv.IdempotencyYes)
	cliconv.WithExamples(obligationApplyCmd, []cliconv.Example{
		{Title: "Apply an erase obligation from a file", Command: "ctxt obligation apply erase.json --confirm-token=<sha>"},
		{Title: "Apply an obligation from stdin", Command: "cat hold.json | ctxt obligation apply - --confirm-token=<sha>"},
	})
	cliconv.WithNextSteps(obligationApplyCmd, []cliconv.NextStep{
		{When: "when an erase is pending", Suggest: "ctxt obligation apply <same file> --confirm-token=<sha>", Reason: "run it again once the instance's key is back"},
		{When: "after a hold or release", Suggest: "ctxt hold list", Reason: "confirm the holds in force"},
	})
}

func runObligationApply(cmd *cobra.Command, args []string) error {
	doc, err := readObligationDoc(cmd, args[0])
	if err != nil {
		return err
	}
	client, err := newDpkmsClient(cmd, dpkmsclient.DefaultTimeout)
	if err != nil {
		return err
	}
	raw, st, err := client.ApplyObligation(cmd.Context(), doc)
	if err != nil {
		return err
	}
	w := cmd.OutOrStdout()
	if isJSONOutput() {
		if err := outputServed(w, raw); err != nil {
			return err
		}
	} else {
		printObligationStatus(w, st)
	}
	if st.State == dpkmsclient.ObligationAccepted {
		e := output.WrapError(fmt.Errorf("obligation %s is pending, not applied: %s", st.ID, st.Message), output.CodePrerequisite, output.ExitPrerequisite)
		e.SuggestedFix = "restore the dpkms instance's key provider, then run the same command with the same document again: nothing retries it"
		return e
	}
	return nil
}

// readObligationDoc reads the obligation document from path, or stdin
// for "-", and checks it is one JSON value; the instance validates it.
func readObligationDoc(cmd *cobra.Command, path string) (json.RawMessage, error) {
	var (
		raw []byte
		err error
	)
	if path == "-" {
		raw, err = io.ReadAll(cmd.InOrStdin())
	} else {
		raw, err = os.ReadFile(path) // #nosec G304 -- operator-named document
	}
	if err != nil {
		return nil, output.UsageError(fmt.Sprintf("read obligation document: %v", err))
	}
	raw = []byte(strings.TrimSpace(string(raw)))
	if len(raw) == 0 || !json.Valid(raw) {
		return nil, output.UsageError("the obligation document is not JSON: want {\"id\", \"kind\", \"subjects\", \"effective_at\"}")
	}
	return raw, nil
}

func printObligationStatus(w io.Writer, st dpkmsclient.ObligationStatus) {
	switch {
	case st.State == dpkmsclient.ObligationApplied && st.Receipt != nil:
		rc := st.Receipt
		fmt.Fprintf(w, "Applied obligation %s: %d object(s)", st.ID, rc.Counts.Objects)
		if len(rc.Absent) > 0 {
			fmt.Fprintf(w, ", %d subject(s) absent", len(rc.Absent))
		}
		fmt.Fprintf(w, "\nReceipt digest %s\n", rc.Digest)
	case st.State == dpkmsclient.ObligationAccepted:
		fmt.Fprintf(w, "Obligation %s accepted, not applied\n", st.ID)
	default:
		fmt.Fprintf(w, "Obligation %s: %s\n", st.ID, st.State)
	}
}
