package cmd

import (
	"fmt"
	"os"
	"sort"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/cli/cliformat"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"
)

var profileCmd = &cobra.Command{
	Use:   "profile",
	Short: "Read focus profiles and pick this client's default",
	Long: `Read the focus profiles of the dpkms instance and pick the one this
client uses by default.

Focus profiles tailor ContextHelp's behavior to specific roles or
projects (e.g., Founder, Engineer, Research). The instance holds the
definitions: ctxt reads them over the API and keeps no copy. Reading
them takes the instance owner's credentials. The operator edits them on
the instance with dpkms profile create|rm and dpkms profile schema.

Examples:
  # List the instance's profiles
  ctxt profile list

  # View profile details
  ctxt profile view founder

  # Make a profile this client's default
  ctxt profile set founder

  # Clear this client's default profile
  ctxt profile unset founder`,
}

var profileListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the instance's profiles",
	Long: `List every focus profile the dpkms instance defines (GET /profiles),
its default, and this client's default. --format json prints the
instance's answer as served. Owner-only on the instance: another
principal gets exit 5. Read-only.`,
	RunE: runProfileList,
}

var profileViewCmd = &cobra.Command{
	Use:   "view <profile>",
	Short: "View profile details",
	Long: `Display one focus profile as the instance defines it: description,
tags, mention namespaces, rerank boosts, search strategy and schema.
--format json prints the instance's row as served. Exit 3 when the
instance defines no such profile; exit 5 for a principal other than the
owner. Read-only.`,
	Args: cobra.ExactArgs(1),
	RunE: runProfileView,
}

var profileCreateCmd = &cobra.Command{
	Use:   "create <profile>",
	Short: "Moved: dpkms profile create",
	Long: `Profile definitions live on the instance. This command writes
nothing and exits 2, naming the dpkms command to run there.`,
	Args: cobra.ExactArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		return movedToInstance("create " + args[0])
	},
}

var profileRmCmd = &cobra.Command{
	Use:   "rm <profile>",
	Short: "Moved: dpkms profile rm",
	Long: `Profile definitions live on the instance. This command writes
nothing and exits 2, naming the dpkms command to run there.`,
	Args: cobra.ExactArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		return movedToInstance("rm " + args[0])
	},
}

var profileSetCmd = &cobra.Command{
	Use:   "set <profile>",
	Short: "Set this client's default profile",
	Long: `Pin the named profile as this client's default for filtering and
reranking (profile.default in ctxt's config file). The instance must
define the profile: exit 3 when it does not, exit 5 for a principal
other than the owner. The instance's own default is unchanged.

Use 'ctxt profile unset <profile>' to clear the default again.`,
	Args: cobra.ExactArgs(1),
	RunE: runProfileSet,
}

var profileUnsetCmd = &cobra.Command{
	Use:   "unset <profile>",
	Short: "Clear this client's default profile",
	Long: `Clear this client's default focus profile. The profile name is
required and must be the one currently pinned as default: naming it
keeps the invocation self-documenting in scripts and turns a stale
command into an error instead of silently clearing a default somebody
else moved.

Only this client's pointer is cleared; nothing is asked of the
instance, whose profiles are untouched.`,
	Args: cobra.ExactArgs(1),
	RunE: runProfileUnset,
}

// movedToInstance is the answer of a ctxt verb that used to write a
// profile definition: USAGE (exit 2), nothing written, one line naming
// the dpkms command (dpkmsArgs after "dpkms profile").
func movedToInstance(dpkmsArgs string) error {
	return output.UsageError("profile definitions live on the instance: run dpkms profile " + dpkmsArgs)
}

func init() {
	rootCmd.AddCommand(profileCmd)

	profileCmd.AddCommand(profileListCmd)
	profileCmd.AddCommand(profileViewCmd)
	profileCmd.AddCommand(profileCreateCmd)
	profileCmd.AddCommand(profileRmCmd)
	profileCmd.AddCommand(profileSetCmd)
	profileCmd.AddCommand(profileUnsetCmd)

	cliconv.WithSideEffect(profileListCmd, cliconv.SideEffectRead)
	cliconv.WithExamples(profileListCmd, []cliconv.Example{
		{Title: "List all profiles", Command: "ctxt profile list"},
		{Title: "List profiles as JSON", Command: "ctxt profile list --format json"},
	})

	cliconv.WithSideEffect(profileViewCmd, cliconv.SideEffectRead)
	// "view" is absent from kit's default idempotency table (which knows
	// list/show/get/...), so the read class has to be stated outright.
	cliconv.WithIdempotency(profileViewCmd, cliconv.IdempotencyYes)
	cliconv.WithExamples(profileViewCmd, []cliconv.Example{
		{Title: "View a profile's details", Command: "ctxt profile view founder"},
		{Title: "View a profile as JSON", Command: "ctxt profile view founder --format json"},
	})

	// create and rm write nothing any more: they point at dpkms.
	cliconv.WithSideEffect(profileCreateCmd, cliconv.SideEffectRead)
	cliconv.WithIdempotency(profileCreateCmd, cliconv.IdempotencyYes)
	cliconv.WithExamples(profileCreateCmd, []cliconv.Example{
		{Title: "Create a profile on the instance instead", Command: "dpkms profile create myproject"},
	})
	cliconv.WithSideEffect(profileRmCmd, cliconv.SideEffectRead)
	cliconv.WithIdempotency(profileRmCmd, cliconv.IdempotencyYes)
	cliconv.WithExamples(profileRmCmd, []cliconv.Example{
		{Title: "Remove a profile on the instance instead", Command: "dpkms profile rm myproject --confirm-token=<sha>"},
	})

	cliconv.WithSideEffect(profileSetCmd, cliconv.SideEffectWrite)
	// "set"/"unset" are absent from kit's default idempotency table.
	// Both converge on a fixed end state, so replay is safe.
	cliconv.WithIdempotency(profileSetCmd, cliconv.IdempotencyYes)
	cliconv.WithExamples(profileSetCmd, []cliconv.Example{
		{Title: "Pin a profile as default", Command: "ctxt profile set founder"},
		{Title: "Pin then confirm", Command: "ctxt profile set research && ctxt profile list"},
	})
	cliconv.WithNextSteps(profileSetCmd, []cliconv.NextStep{
		{Suggest: "ctxt profile list", Reason: "confirm the default marker moved (* prefix)"},
		{Suggest: "ctxt profile view <profile>", Reason: "review the now-active profile's schema and boosts"},
	})

	cliconv.WithSideEffect(profileUnsetCmd, cliconv.SideEffectWrite)
	cliconv.WithIdempotency(profileUnsetCmd, cliconv.IdempotencyYes)
	cliconv.WithExamples(profileUnsetCmd, []cliconv.Example{
		{Title: "Clear the default profile", Command: "ctxt profile unset founder"},
		{Title: "Clear then confirm", Command: "ctxt profile unset founder && ctxt profile list"},
	})
	cliconv.WithNextSteps(profileUnsetCmd, []cliconv.NextStep{
		{Suggest: "ctxt profile list", Reason: "confirm no profile carries the default (* prefix) marker"},
		{Suggest: "ctxt profile set <profile>", Reason: "pin a different profile as the new default"},
	})
}

// configPath is the file config-changing commands write: the last
// `-c <path>` when one was given, else the user config file.
func configPath() string {
	if cfgFile != "" {
		return cfgFile
	}
	return config.GetConfigPath(binName)
}

// editConfig applies edit to the write target's own layer and saves it.
// The merged cfg is for validation only: writing it would copy other
// files, -c overrides, env values and defaults into the target.
func editConfig(edit func(*config.Layer) error) error {
	return config.EditLayer(configPath(), edit)
}

// errNotInLayer reports an entry that is visible in the merged config but
// set by a file other than the one this command writes.
func errNotInLayer(kind, name, path string) error {
	return fmt.Errorf("%s %q is not defined in %s (another config layer sets it); edit that file instead",
		kind, name, path)
}

func runProfileList(cmd *cobra.Command, _ []string) error {
	profiles, err := instanceProfiles(cmd)
	if err != nil {
		return err
	}
	if isJSONOutput() {
		return outputJSON(os.Stdout, profiles)
	}

	// csv/text/table project from profileRow's tags. The instance default
	// travels as a DEFAULT column rather than the human view's "*"
	// prefix: a marker glued onto the name would corrupt the name field
	// for anything parsing it.
	if cliformat.Rows() {
		return cliformat.DispatchRows(cmd, cmd.OutOrStdout(), profileRows(profiles))
	}

	fmt.Println("Focus Profiles (instance):")
	fmt.Println()
	instanceDefault := "(none)"
	for _, p := range profiles {
		if p.Default {
			instanceDefault = p.Slug
		}
	}
	fmt.Printf("  Instance default: %s\n", instanceDefault)
	fmt.Printf("  This client's default: %s\n", clientDefaultLabel())
	fmt.Println()

	if len(profiles) == 0 {
		fmt.Println("  No profiles defined.")
	}
	for _, p := range profiles {
		prefix := "  "
		if p.Default {
			prefix = "* "
		}
		fmt.Printf("%s%s", prefix, p.Slug)
		if p.Description != "" {
			fmt.Printf(" - %s", p.Description)
		}
		fmt.Println()
	}

	fmt.Println()
	fmt.Println("  The instance holds the definitions: dpkms profile create|rm edits them there.")
	return nil
}

// clientDefaultLabel is this client's default profile, or "(none)".
func clientDefaultLabel() string {
	if cfg == nil || cfg.Profile.Default == "" {
		return "(none)"
	}
	return cfg.Profile.Default
}

// Tabular views spell a boolean this way, and have since before the
// non-human formats existed; the constants keep the two spellings in
// one place.
const (
	tabularYes = "yes"
	tabularNo  = "no"
)

// yesNo renders a boolean in that spelling.
func yesNo(b bool) string {
	if b {
		return tabularYes
	}
	return tabularNo
}

// profileRow is the row shape the tabular formats project from.
type profileRow struct {
	Name        string `table:"NAME"`
	Default     string `table:"DEFAULT"`
	Description string `table:"DESCRIPTION"`
}

// profileRows projects the instance's profiles (already sorted by slug)
// onto the row shape.
func profileRows(profiles []dpkmsclient.Profile) []profileRow {
	rows := make([]profileRow, 0, len(profiles))
	for _, p := range profiles {
		rows = append(rows, profileRow{Name: p.Slug, Default: yesNo(p.Default), Description: p.Description})
	}
	return rows
}

func runProfileView(cmd *cobra.Command, args []string) error {
	name := args[0]
	p, ok, err := instanceProfile(cmd, name)
	if err != nil {
		return err
	}
	if !ok {
		return profileNotFound(name)
	}
	if isJSONOutput() {
		return outputJSON(os.Stdout, p)
	}

	fmt.Printf("Profile: %s\n", name)
	if p.Default {
		fmt.Println("  (instance default)")
	}
	if cfg != nil && cfg.Profile.Default == name {
		fmt.Println("  (this client's default)")
	}
	if p.Description != "" {
		fmt.Printf("  Description: %s\n", p.Description)
	}
	if len(p.Tags) > 0 {
		fmt.Printf("  Tags: %v\n", p.Tags)
	}
	if len(p.MentionNamespaces) > 0 {
		fmt.Printf("  Mention Namespaces: %v\n", p.MentionNamespaces)
	}
	if len(p.RerankBoosts) > 0 {
		fmt.Println("  Rerank Boosts:")
		keys := make([]string, 0, len(p.RerankBoosts))
		for k := range p.RerankBoosts {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Printf("    %s: %.2f\n", k, p.RerankBoosts[k])
		}
	}
	if ss := p.SearchStrategy; ss != (dpkmsclient.ProfileSearchStrategy{}) {
		fmt.Println("  Search Strategy:")
		fmt.Printf("    mode: %q  rrf: k=%d fts_weight=%g vector_weight=%g\n",
			ss.Mode, ss.RRF.K, ss.RRF.FTSWeight, ss.RRF.VectorWeight)
		fmt.Printf("    candidate_pool: fts=%d vector=%d  min_score: %g\n",
			ss.CandidatePool.FTS, ss.CandidatePool.Vector, ss.MinScore)
	}
	if p.Schema.Version > 0 {
		fmt.Printf("  Schema: version %d (ctxt profile schema show %s)\n", p.Schema.Version, name)
	}
	return nil
}

func runProfileSet(cmd *cobra.Command, args []string) error {
	name := args[0]
	_, ok, err := instanceProfile(cmd, name)
	if err != nil {
		return err
	}
	if !ok {
		return profileNotFound(name)
	}
	return writeDefaultProfile(name)
}

// runProfileUnset clears this client's default pointer. The named
// profile must be the one currently pinned: a mismatch means the
// caller's assumption about the config is stale, and clearing anyway
// would silently discard a default they never meant to touch. Only the
// client's own pointer is compared; the instance is not asked.
func runProfileUnset(_ *cobra.Command, args []string) error {
	name := args[0]
	current := ""
	if cfg != nil {
		current = cfg.Profile.Default
	}
	if current != name {
		if current == "" {
			return fmt.Errorf(
				"profile %s is not the default: no default profile is set", name)
		}
		return fmt.Errorf(
			"profile %s is not the default: the default is %s",
			name, current)
	}
	return writeDefaultProfile("")
}

// writeDefaultProfile persists profile.default and reports the change.
// An empty name clears the default.
func writeDefaultProfile(name string) error {
	err := editConfig(func(l *config.Layer) error {
		return l.Set(name, "profile", "default")
	})
	if err != nil {
		return fmt.Errorf("failed to set default profile: %w", err)
	}

	// The resulting selection travels on the same `default` field the
	// list view reports it on, so a reconciler can re-assert and
	// compare the answer without knowing which verb produced it. The
	// cleared case is the empty string rather than an omitted field:
	// "no default" is an answer, and dropping the key would make it
	// indistinguishable from a command that reported nothing.
	if isJSONOutput() {
		return outputJSON(os.Stdout, map[string]any{
			"default": name,
		})
	}

	if name == "" {
		fmt.Println("Cleared default profile")
	} else {
		fmt.Printf("Set default profile to: %s\n", name)
	}
	return nil
}
