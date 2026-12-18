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
the instance with dpkms profile and dpkms profile schema; the owner also
creates, edits and removes them over the API with ctxt profile
create|edit|rm (scope admin:profiles).

Examples:
  # List the instance's profiles
  ctxt profile list

  # View profile details
  ctxt profile view founder

  # Create, edit and remove a profile on the instance
  ctxt profile create research --description "Research notes" --tag papers
  ctxt profile edit research --tag reading --default
  ctxt profile rm research --confirm-token=<sha>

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

// profileWriteHelp is the paragraph every profile write verb's Long
// carries.
const profileWriteHelp = `Writes the instance's own config file over the API (the instance
reloads it at once): needs a key holding admin:profiles, which only the
admin role holds and no capture key or browser session does, and the
instance owner (exit 5 otherwise). Only a profile's name (at create),
description, tags and default are written; its other settings are
edited on the instance (dpkms profile, or the file).

A tag is one typed tag: a leading "#" is dropped, a hyphen or
underscore joining words is stored as a space, repeats are dropped,
and a blank tag, one holding a space, a comma or a control character,
or more than 100 tags exit 2. A description is one line without
control characters (exit 2).

The instance refuses, writing nothing: a profile another of its config
files defines (exit 4, edit that file on the instance), a default
another config source overrules (exit 4), a change its reload refuses
(exit 4; the file stays as it was), and a config file it cannot write
(exit 6).`

var profileCreateCmd = &cobra.Command{
	Use:   "create <profile>",
	Short: "Create a profile on the instance",
	Long: `Create a focus profile on the dpkms instance (POST /profiles).
--description labels it (default: a placeholder), --tag adds a default
tag (repeatable), --default makes it the instance default. The name
follows the instance's profile name rule (exit 2 otherwise) and is
fixed once created. A name the instance already defines exits 4.
--format json prints the created row as served.

` + profileWriteHelp,
	Args: cobra.ExactArgs(1),
	RunE: runProfileCreate,
}

var profileEditCmd = &cobra.Command{
	Use:   "edit <profile>",
	Short: "Change a profile's description, tags or default on the instance",
	Long: `Change the description, default tags or default status of a focus
profile on the dpkms instance (PATCH /profiles/{slug}). Only the fields
a flag names change.

  --description <text>  replace the description ("" removes it)
  --tag <tag>           add a tag (repeatable; one already there is kept)
  --untag <tag>         remove a tag (repeatable; one not there exits 3)
  --tags <a,b>          replace the whole tag set ("" removes every tag);
                        not with --tag or --untag
  --default             make it the instance default
  --default=false       stop it being the default

The command reads the profile, then writes against the version it
read: when the profile changed in between (another client edited it),
nothing is written and it exits 4; run it again. --if-match <version>
writes only when the profile is at that version (the etag of
ctxt profile view --format json). At least one field flag is needed
(exit 2); a profile the instance does not define exits 3.
--format json prints the edited row as served.

` + profileWriteHelp,
	Args: cobra.ExactArgs(1),
	RunE: runProfileEdit,
}

var profileRmCmd = &cobra.Command{
	Use:   "rm <profile>",
	Short: "Remove a profile from the instance",
	Long: `Remove a focus profile from the dpkms instance
(DELETE /profiles/{slug}). When it was the instance default, the
instance has no default left (unless it held a single other profile).

The instance holds a confirm step of its own: a delete that names no
version deletes nothing and answers a confirm token (the profile's
current version); the command sends the delete again with it. With
--if-match <version> the command sends that version at once, so the
profile is removed only when it has not changed since that version was
read (exit 4 otherwise). A profile the instance does not define exits
3. Needs a key holding admin:profiles and the instance owner (exit 5
otherwise); a config file the instance cannot write exits 6.

` + cliconv.DestructiveTokenHelp,
	Args: cobra.ExactArgs(1),
	RunE: runProfileRm,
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
	profileCmd.AddCommand(profileEditCmd)
	profileCmd.AddCommand(profileRmCmd)

	profileCreateCmd.Flags().String("description", "", "Description of the profile (default: a placeholder)")
	profileCreateCmd.Flags().StringArray("tag", nil, "Default tag of the profile (repeatable)")
	profileCreateCmd.Flags().Bool("default", false, "Make the profile the instance default")

	profileEditCmd.Flags().String("description", "", `New description ("" removes it)`)
	profileEditCmd.Flags().StringArray("tag", nil, "Add a tag (repeatable)")
	profileEditCmd.Flags().StringArray("untag", nil, "Remove a tag (repeatable)")
	profileEditCmd.Flags().StringSlice("tags", nil, `Replace the whole tag set, comma-separated ("" removes every tag)`)
	profileEditCmd.Flags().Bool("default", false, "Make the profile the instance default (--default=false: stop it being the default)")
	profileEditCmd.Flags().String("if-match", "", "Write only when the profile is at this version (its etag)")

	profileRmCmd.Flags().String("if-match", "", "Remove only when the profile is at this version (its etag)")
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

	cliconv.WithSideEffect(profileCreateCmd, cliconv.SideEffectWrite)
	cliconv.WithExamples(profileCreateCmd, []cliconv.Example{
		{Title: "Create a profile", Command: "ctxt profile create research"},
		{Title: "With a description, tags, as the default", Command: `ctxt profile create research --description "Research notes" --tag papers --default`},
	})
	cliconv.WithNextSteps(profileCreateCmd, []cliconv.NextStep{
		{Suggest: "ctxt profile view <profile>", Reason: "read the definition back from the instance"},
		{Suggest: "ctxt profile set <profile>", Reason: "make it this client's default"},
	})

	cliconv.WithSideEffect(profileEditCmd, cliconv.SideEffectWrite)
	cliconv.WithIdempotency(profileEditCmd, cliconv.IdempotencyYes)
	cliconv.WithExamples(profileEditCmd, []cliconv.Example{
		{Title: "Change the description", Command: `ctxt profile edit research --description "Research notes"`},
		{Title: "Add and remove tags", Command: "ctxt profile edit research --tag papers --untag drafts"},
		{Title: "Make it the instance default", Command: "ctxt profile edit research --default"},
	})
	cliconv.WithNextSteps(profileEditCmd, []cliconv.NextStep{
		{Suggest: "ctxt profile view <profile>", Reason: "read the edited definition back"},
	})

	cliconv.WithSideEffect(profileRmCmd, cliconv.SideEffectDestructive)
	cliconv.WithDestructiveToken(profileRmCmd)
	cliconv.WithIdempotency(profileRmCmd, cliconv.IdempotencyYes)
	cliconv.WithExamples(profileRmCmd, []cliconv.Example{
		{Title: "Remove a profile", Command: "ctxt profile rm research --confirm-token=<sha>"},
		{Title: "Only if unchanged since read", Command: "ctxt profile rm research --if-match <etag> --confirm-token=<sha>"},
	})
	cliconv.WithNextSteps(profileRmCmd, []cliconv.NextStep{
		{Suggest: "ctxt profile list", Reason: "list the profiles the instance serves"},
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
	fmt.Println("  The instance holds the definitions: ctxt profile create|edit|rm (admin:profiles)")
	fmt.Println("  or dpkms profile on the instance edits them.")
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
