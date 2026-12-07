package integration

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	ctxtcmd "github.com/ideacrafterslabs/ctxt/cmd/ctxt/cmd"
)

const (
	storySchemaHeader = "# yaml-language-server: $schema=https://raw.githubusercontent.com/hop-top/kit/main/contracts/story-schema.json"
	storyBinaryCtxt   = "ctxt"
)

type storyFixture struct {
	SchemaVersion string            `yaml:"schema_version"`
	StoryID       string            `yaml:"story_id"`
	Title         string            `yaml:"title"`
	Binary        string            `yaml:"binary"`
	Intent        string            `yaml:"intent"`
	Steps         []storyStepRecord `yaml:"steps"`
}

type storyStepRecord struct {
	ID      string   `yaml:"id"`
	Intent  string   `yaml:"intent"`
	Invoke  []string `yaml:"invoke"`
	Capture []string `yaml:"capture"`
}

func TestPodcastComposeStoriesYAMLValid(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok)
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", ".."))
	root := ctxtcmd.RootCommand()
	require.NotNil(t, root)

	cases := []struct {
		relPath     string
		wantStoryID string
		minSteps    int
	}{
		{
			relPath:     filepath.Join("e2e", "stories", "capture-podcast-subscribe-sync.story.yaml"),
			wantStoryID: "ctxt.capture.podcast-youtube-subscribe-sync",
			minSteps:    6,
		},
		{
			relPath:     filepath.Join("e2e", "stories", "compose-collection-citations.story.yaml"),
			wantStoryID: "ctxt.compose.collection-scoped-citations",
			minSteps:    5,
		},
	}

	for _, tc := range cases {
		t.Run(tc.wantStoryID, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(repoRoot, tc.relPath))
			require.NoError(t, err)
			text := string(raw)
			assert.True(t, strings.HasPrefix(text, storySchemaHeader+"\n"),
				"%s must start with the story schema header", tc.relPath)
			assert.NotContains(t, text, "\t", "%s must not contain tabs", tc.relPath)

			var doc storyFixture
			require.NoError(t, yaml.Unmarshal(raw, &doc))
			assert.Equal(t, "1", doc.SchemaVersion)
			assert.Equal(t, tc.wantStoryID, doc.StoryID)
			assert.NotEmpty(t, strings.TrimSpace(doc.Title))
			assert.Equal(t, storyBinaryCtxt, doc.Binary)
			assert.NotEmpty(t, strings.TrimSpace(doc.Intent))
			require.GreaterOrEqual(t, len(doc.Steps), tc.minSteps)

			seenIDs := map[string]bool{}
			for _, step := range doc.Steps {
				assertStoryStepValid(t, root, step, seenIDs)
			}
		})
	}
}

func assertStoryStepValid(t *testing.T, root *cobra.Command, step storyStepRecord, seenIDs map[string]bool) {
	t.Helper()
	require.NotEmpty(t, strings.TrimSpace(step.ID))
	assert.False(t, seenIDs[step.ID], "duplicate step id %q", step.ID)
	seenIDs[step.ID] = true

	assert.NotEmpty(t, strings.TrimSpace(step.Intent), "step %s missing intent", step.ID)
	require.GreaterOrEqual(t, len(step.Invoke), 2, "step %s invoke too short: %v", step.ID, step.Invoke)
	assert.Equal(t, storyBinaryCtxt, step.Invoke[0], "step %s must invoke ctxt", step.ID)
	assert.NotEmpty(t, step.Capture, "step %s missing capture", step.ID)
	assert.Contains(t, step.Capture, "exit_code", "step %s must capture exit_code", step.ID)

	cmd, rest := resolveStoryCommand(root, step.Invoke[1:])
	require.NotNil(t, cmd, "step %s could not resolve subcommand in %v", step.ID, step.Invoke)
	require.NotEqual(t, root, cmd, "step %s resolved to root instead of a subcommand: %v", step.ID, step.Invoke)
	assert.True(t, cmd.Runnable(), "step %s target %q is not runnable", step.ID, cmd.CommandPath())

	positionals := validateStoryFlags(t, root, cmd, step.ID, rest)
	if cmd.Args != nil {
		require.NoError(t, cmd.Args(cmd, positionals),
			"step %s positional args %v rejected by %s", step.ID, positionals, cmd.CommandPath())
	}
}

func resolveStoryCommand(root *cobra.Command, args []string) (*cobra.Command, []string) {
	cur := root
	idx := 0
	for idx < len(args) && !strings.HasPrefix(args[idx], "-") {
		next := findChildCommand(cur, args[idx])
		if next == nil {
			break
		}
		cur = next
		idx++
	}
	return cur, args[idx:]
}

func findChildCommand(parent *cobra.Command, token string) *cobra.Command {
	for _, child := range parent.Commands() {
		if child.Name() == token || slices.Contains(child.Aliases, token) {
			return child
		}
	}
	return nil
}

func validateStoryFlags(t *testing.T, root, cmd *cobra.Command, stepID string, rest []string) []string {
	t.Helper()
	var positionals []string
	for i := 0; i < len(rest); i++ {
		tok := rest[i]
		if !strings.HasPrefix(tok, "--") {
			positionals = append(positionals, tok)
			continue
		}
		flagName, _, hasEq := strings.Cut(strings.TrimPrefix(tok, "--"), "=")
		f := lookupStoryFlag(root, cmd, flagName)
		require.NotNil(t, f, "step %s uses unknown flag --%s on %s", stepID, flagName, cmd.CommandPath())
		if !hasEq && f.Value.Type() != "bool" {
			require.Less(t, i+1, len(rest), "step %s flag --%s missing value", stepID, flagName)
			i++
		}
	}
	return positionals
}

func lookupStoryFlag(root, cmd *cobra.Command, name string) *pflag.Flag {
	if f := cmd.Flags().Lookup(name); f != nil {
		return f
	}
	if f := cmd.InheritedFlags().Lookup(name); f != nil {
		return f
	}
	return root.PersistentFlags().Lookup(name)
}
