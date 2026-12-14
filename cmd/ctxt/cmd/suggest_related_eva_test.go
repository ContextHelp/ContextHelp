package cmd

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
)

// The suggest and related commands' JSON, as the owner and as a
// restricted principal get it, is recorded as extra fixtures of the
// route contracts (<contract>.cli-owner.json, .cli-restricted.json), so
// make eva checks the CLI's output too.
func TestSuggestRelatedCLIEvaFixtures(t *testing.T) {
	f := newRelatedCmdFixture(t, dpkmstest.WithKeys())
	run := func(stdin string, args ...string) string {
		t.Helper()
		out, stderr, err := f.execIO(t, stdin, append(append([]string{"--offline"}, args...), "--format", "json")...)
		require.NoError(t, err, out+stderr)
		return out
	}
	q := tempText(t, "q.txt", "orb")
	draft := []string{"related", "--draft", "--url", relatedPageURL, "--stdin", "--mention", "@person.ada"}

	f.useRole(t, dpkmstest.RoleAdmin)
	checkCLIFixture(t, "suggest-tags.cli-owner.json", run("", "suggest", "tags", "--q-file", q))
	checkCLIFixture(t, "suggest-mentions.cli-owner.json", run(suggestDraftText, "suggest", "mentions", "--draft", "--stdin"))
	checkCLIFixture(t, "related.cli-owner.json", run(suggestDraftText, draft...))

	f.useRole(t, dpkmstest.RoleReader)
	checkCLIFixture(t, "suggest-tags.cli-restricted.json", run("", "suggest", "tags", "--q-file", q))
	checkCLIFixture(t, "related.cli-restricted.json", run(suggestDraftText, draft...))
}
