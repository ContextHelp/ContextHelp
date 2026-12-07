package cmd

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// collectionInteractive reports whether stdin is attached to an interactive
// terminal. Tests override it to exercise both TTY confirmation and non-TTY
// refusal deterministically.
var collectionInteractive = func() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) // #nosec G115 -- file descriptor fits in int
}

// resolveCollectionTarget resolves a collection name or ID via REST API:
//   - Exact IDs (col_...) return immediately without an extra list request.
//   - Exact case/joiner-folded name matches within profile return immediately.
//   - A single close fuzzy/prefix/edit-distance match prompts for confirmation
//     when attached to a TTY, or refuses loudly naming the suggestion when
//     non-interactive.
//   - Multiple exact or close matches list all matching names and IDs and refuse.
func resolveCollectionTarget(cmd *cobra.Command, client *dpkmsclient.Client, nameOrID, profile string) (string, error) {
	query := strings.TrimSpace(nameOrID)
	if query == "" {
		return "", fmt.Errorf("collection name or ID is required")
	}
	if strings.HasPrefix(query, "col_") {
		return query, nil
	}

	cols, err := client.ListCollections(cmd.Context(), dpkmsclient.CollectionQuery{
		Profile: strings.TrimSpace(profile),
	})
	if err != nil {
		return "", fmt.Errorf("list collections: %w", err)
	}

	res := service.MatchCollection(query, cols)
	switch res.Status {
	case service.CollectionMatchExact:
		return res.Match.ID, nil
	case service.CollectionMatchClose:
		if !collectionInteractive() {
			return "", &service.CollectionResolutionError{
				Query:      query,
				Suggestion: res.Match,
			}
		}
		if !confirmCollectionSuggestion(cmd, res.Match.Name) {
			return "", fmt.Errorf("canceled: collection %q not confirmed", res.Match.Name)
		}
		return res.Match.ID, nil
	case service.CollectionMatchAmbiguous:
		return "", &service.CollectionResolutionError{
			Query:      query,
			Candidates: res.Candidates,
		}
	default:
		return "", fmt.Errorf("collection %q not found", query)
	}
}

func confirmCollectionSuggestion(cmd *cobra.Command, suggestedName string) bool {
	fmt.Fprintf(cmd.ErrOrStderr(), "Did you mean %q? [y/N] ", suggestedName)
	reader := bufio.NewReader(cmd.InOrStdin())
	line, err := reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return false
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "y" || ans == confirmYes
}
