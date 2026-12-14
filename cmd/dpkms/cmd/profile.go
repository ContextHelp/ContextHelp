package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// The instance's focus profiles live in its own config file (ADR-077
// §6). These operator commands edit that file, then ask a running
// instance that reads it to reload (profile_apply.go); no HTTP route
// writes a profile. ctxt reads the definitions over GET /profiles.

// profileOwnerHelp is the paragraph every write verb's Long carries.
const profileOwnerHelp = `Edits the instance's config file (-c, else the user config file) in
place. Refused (exit 5) when run as a user other than the file's owner
(the owner of the directory it would be created in, when it does not
exist yet): a write as root or another user would leave a file the
instance may not read. Windows: no owner check.

A running instance that reads the file reloads it (SIGHUP, as dpkms
reload) and the command reports what the instance recorded: applied
(saying so when no profile changed there, as for rm of a name it did
not serve), or, with none running, applies at next start. A refused
reload (other config changes need a restart, or the profile section
does not validate) prints the instance's reason; the file stays written
and the command exits 1. So does an instance started by an older dpkms,
which does not reload its config and is not signaled. No outcome
within 2s is reported as not confirmed (exit 0). Windows: no reload
signal, the change applies at next start.`

var dpkmsProfileCmd = &cobra.Command{
	Use:   "profile",
	Short: "Edit the instance's focus profiles",
	Long: `Edit the focus profiles this instance holds in its config file.

The definitions are the instance's: ctxt reads them (ctxt profile list,
view, find --profile) and keeps no copy. A client's default profile is
its own preference (ctxt profile set).

A profile name is a name or namespace:name (see dpkms profile create).

Examples:
  dpkms profile create research
  dpkms profile create acme:writer
  dpkms profile schema add-type research decision
  dpkms profile rm research --confirm-token=<sha>`,
}

var dpkmsProfileCreateCmd = &cobra.Command{
	Use:   "create <profile>",
	Short: "Create a focus profile in the instance config",
	Long: `Add a focus profile with a placeholder description. Fails (exit 4)
when the instance already defines one by that name. A profile name is
a name or namespace:name (acme:writer): each part lowercase
letters, digits, hyphens and underscores, starting with a letter or
digit, at most 64 characters, with exactly one ':' between namespace
and name. Anything else exits 2, naming the part that broke.

` + profileOwnerHelp,
	Args: cobra.ExactArgs(1),
	RunE: runDpkmsProfileCreate,
}

var dpkmsProfileRmCmd = &cobra.Command{
	Use:   "rm <profile>",
	Short: "Remove a focus profile from the instance config",
	Long: `Remove a focus profile. When it was the instance's default, the
default is cleared too. Any name the config holds is accepted, also one
the profile name rule rejects, so a config the instance refuses to
start with can be repaired.

` + profileOwnerHelp + `

` + cliconv.DestructiveTokenHelp,
	Args: cobra.ExactArgs(1),
	RunE: runDpkmsProfileRm,
}

var dpkmsProfileSchemaCmd = &cobra.Command{
	Use:   "schema",
	Short: "Edit a profile's schema vocabulary",
	Long: `Edit the entity types, topic vocabulary and classification rules
of a profile's metadata extraction schema. Every edit bumps the schema
version. ctxt profile schema show prints the result; ctxt profile
schema evolve suggests additions.`,
}

func schemaEditCmd(use, short, long string, args int, run func(*cobra.Command, []string) error) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Long:  long + "\n\n" + profileOwnerHelp,
		Args:  cobra.ExactArgs(args),
		RunE:  run,
	}
}

var (
	dpkmsSchemaAddTypeCmd = schemaEditCmd("add-type <profile> <type>", "Add an entity type to a profile schema",
		"Append an entity type to the schema's allowed vocabulary. Rejects duplicates.", 2, runDpkmsSchemaAddType)
	dpkmsSchemaAddTopicCmd = schemaEditCmd("add-topic <profile> <topic>", "Add a topic to a profile schema",
		"Append a topic to the schema's topic vocabulary. Rejects duplicates.", 2, runDpkmsSchemaAddTopic)
	dpkmsSchemaAddRuleCmd = schemaEditCmd("add-rule <profile> <pattern> <type>", "Add a classification rule (regex pattern -> type)",
		"Append a rule mapping a regex pattern to an entity type. The pattern must compile.", 3, runDpkmsSchemaAddRule)
	dpkmsSchemaRemoveTypeCmd = schemaEditCmd("remove-type <profile> <type>", "Remove an entity type from a profile schema",
		"Drop an entity type from the schema's allowed vocabulary. Fails when it is not there.\n\n"+cliconv.DestructiveTokenHelp,
		2, runDpkmsSchemaRemoveType)
	dpkmsSchemaRemoveTopicCmd = schemaEditCmd("remove-topic <profile> <topic>", "Remove a topic from a profile schema",
		"Drop a topic from the schema's topic vocabulary. Fails when it is not there.\n\n"+cliconv.DestructiveTokenHelp,
		2, runDpkmsSchemaRemoveTopic)
)

func init() {
	rootCmd.AddCommand(dpkmsProfileCmd)
	dpkmsProfileCmd.AddCommand(dpkmsProfileCreateCmd, dpkmsProfileRmCmd, dpkmsProfileSchemaCmd)
	dpkmsProfileSchemaCmd.AddCommand(dpkmsSchemaAddTypeCmd, dpkmsSchemaAddTopicCmd, dpkmsSchemaAddRuleCmd,
		dpkmsSchemaRemoveTypeCmd, dpkmsSchemaRemoveTopicCmd)

	cliconv.WithSideEffect(dpkmsProfileCreateCmd, cliconv.SideEffectWrite)
	cliconv.WithExamples(dpkmsProfileCreateCmd, []cliconv.Example{
		{Title: "Create a profile", Command: "dpkms profile create research"},
	})
	cliconv.WithNextSteps(dpkmsProfileCreateCmd, []cliconv.NextStep{
		{Suggest: "ctxt profile view <profile>", Reason: "read the definition back from the instance"},
	})

	cliconv.WithSideEffect(dpkmsProfileRmCmd, cliconv.SideEffectDestructive)
	cliconv.WithDestructiveToken(dpkmsProfileRmCmd)
	cliconv.WithIdempotency(dpkmsProfileRmCmd, cliconv.IdempotencyYes)
	cliconv.WithExamples(dpkmsProfileRmCmd, []cliconv.Example{
		{Title: "Remove a profile", Command: "dpkms profile rm research --confirm-token=<sha>"},
	})
	cliconv.WithNextSteps(dpkmsProfileRmCmd, []cliconv.NextStep{
		{Suggest: "ctxt profile list", Reason: "list the profiles the instance serves"},
	})

	for _, c := range []*cobra.Command{dpkmsSchemaAddTypeCmd, dpkmsSchemaAddTopicCmd, dpkmsSchemaAddRuleCmd} {
		cliconv.WithSideEffect(c, cliconv.SideEffectWrite)
		cliconv.WithIdempotency(c, cliconv.IdempotencyNo)
	}
	for _, c := range []*cobra.Command{dpkmsSchemaRemoveTypeCmd, dpkmsSchemaRemoveTopicCmd} {
		cliconv.WithSideEffect(c, cliconv.SideEffectDestructive)
		cliconv.WithDestructiveToken(c)
		cliconv.WithIdempotency(c, cliconv.IdempotencyYes)
	}
	cliconv.WithExamples(dpkmsSchemaAddTypeCmd, []cliconv.Example{
		{Title: "Add an entity type", Command: "dpkms profile schema add-type research decision"},
	})
	cliconv.WithExamples(dpkmsSchemaAddTopicCmd, []cliconv.Example{
		{Title: "Add a topic", Command: "dpkms profile schema add-topic research security"},
	})
	cliconv.WithExamples(dpkmsSchemaAddRuleCmd, []cliconv.Example{
		{Title: "Map a regex to a type", Command: `dpkms profile schema add-rule research "(?i)deploy" task`},
	})
	cliconv.WithExamples(dpkmsSchemaRemoveTypeCmd, []cliconv.Example{
		{Title: "Remove an entity type", Command: "dpkms profile schema remove-type research decision --confirm-token=<sha>"},
	})
	cliconv.WithExamples(dpkmsSchemaRemoveTopicCmd, []cliconv.Example{
		{Title: "Remove a topic", Command: "dpkms profile schema remove-topic research security --confirm-token=<sha>"},
	})
}

// Seams for the owner check; tests swap them to simulate a config file
// another user owns.
var (
	configFileOwner = config.FileOwner
	effectiveUID    = os.Geteuid
)

// profileConfigPath is the instance config file the profile commands
// edit, after refusing (exit 5) a run as anyone but its owner. A file
// that does not exist yet is judged by the owner of its nearest existing
// directory, where the write would create it.
func profileConfigPath() (string, error) {
	path := resolveConfigPath()
	for p := path; ; {
		uid, owner, ok, err := configFileOwner(p)
		if err != nil {
			return "", fmt.Errorf("config owner: %w", err)
		}
		if ok {
			if uid != effectiveUID() {
				return "", foreignOwnerError(path, p, owner)
			}
			return path, nil
		}
		parent := filepath.Dir(p)
		if parent == p {
			return path, nil
		}
		p = parent
	}
}

// foreignOwnerError refuses a write to the config file path; owned is
// the path whose owner decided it (the file, or the directory it would
// be created in).
func foreignOwnerError(path, owned, owner string) error {
	msg := fmt.Sprintf("%s is owned by %s: run dpkms profile as %s, or the instance may not read its own config", path, owner, owner)
	if owned != path {
		msg = fmt.Sprintf("%s does not exist yet and %s is owned by %s: run dpkms profile as %s, or the instance may not read its own config",
			path, owned, owner, owner)
	}
	e := output.UnauthorizedError(msg)
	e.SuggestedFix = "re-run as " + owner
	return e
}

// checkProfileName refuses (exit 2) a name that is not a valid profile
// name.
func checkProfileName(name string) error {
	if err := config.ValidateProfileName(name); err != nil {
		return output.UsageError(err.Error())
	}
	return nil
}

// instanceProfile reports whether the instance's merged config defines
// name, in any layer.
func instanceProfile(name string) bool {
	if cfg == nil {
		return false
	}
	_, ok := cfg.Profile.Profiles[name]
	return ok
}

func profileNotFound(name string) error {
	e := output.NotFoundError("profile not found: " + name)
	e.SuggestedFix = "ctxt profile list names the instance's profiles"
	return e
}

// layerError turns a profile defined only by another layer into a
// pointer at editing that file.
func layerError(err error, path string) error {
	if errors.Is(err, config.ErrProfileNotInLayer) {
		return fmt.Errorf("%w; another config layer defines it: edit that file, not %s", err, path)
	}
	return err
}

func runDpkmsProfileCreate(cmd *cobra.Command, args []string) error {
	name := args[0]
	if err := checkProfileName(name); err != nil {
		return err
	}
	path, err := profileConfigPath()
	if err != nil {
		return err
	}
	if instanceProfile(name) {
		e := output.ConflictError("profile already exists: " + name)
		e.SuggestedFix = "choose a different name, or run `ctxt profile view " + name + "` to inspect the existing one"
		return e
	}
	if err := config.CreateProfile(path, name, config.PlaceholderProfile(name)); err != nil {
		if errors.Is(err, config.ErrProfileExists) {
			return output.ConflictError(err.Error())
		}
		return fmt.Errorf("create profile: %w", err)
	}
	return reportProfileEdit(cmd, path, "it already served "+name, map[string]any{"name": name, "created": true}, "Created profile: "+name)
}

// runDpkmsProfileRm takes any name the config holds, including one the
// name rule rejects: removing it is how an operator repairs the config.
func runDpkmsProfileRm(cmd *cobra.Command, args []string) error {
	name := args[0]
	path, err := profileConfigPath()
	if err != nil {
		return err
	}
	if !instanceProfile(name) {
		return profileNotFound(name)
	}
	if err := config.RemoveProfile(path, name); err != nil {
		return fmt.Errorf("remove profile: %w", layerError(err, path))
	}
	return reportProfileEdit(cmd, path, "it did not serve "+name, map[string]any{"name": name, "removed": true}, "Removed profile: "+name)
}

// editSchema runs one schema edit on the instance config and reports
// line (formatted with the new version).
func editSchema(cmd *cobra.Command, name string, mutate func(*config.ProfileSchema) ([]string, error), line string) error {
	path, err := profileConfigPath()
	if err != nil {
		return err
	}
	if !instanceProfile(name) {
		return profileNotFound(name)
	}
	version, err := config.EditProfileSchema(path, name, mutate)
	if err != nil {
		return layerError(err, path)
	}
	return reportProfileEdit(cmd, path, "its profiles did not change", map[string]any{"profile": name, "version": version},
		fmt.Sprintf("%s (v%d)", line, version))
}

func runDpkmsSchemaAddType(cmd *cobra.Command, args []string) error {
	name, typ := args[0], strings.ToLower(args[1])
	return editSchema(cmd, name, func(s *config.ProfileSchema) ([]string, error) {
		for _, t := range s.EntityTypes {
			if t == typ {
				return nil, output.ConflictError(fmt.Sprintf("entity type %q already exists in profile %q", typ, name))
			}
		}
		s.EntityTypes = append(s.EntityTypes, typ)
		return []string{"entity_types"}, nil
	}, fmt.Sprintf("Added entity type %q to profile %q", typ, name))
}

func runDpkmsSchemaAddTopic(cmd *cobra.Command, args []string) error {
	name, topic := args[0], strings.ToLower(args[1])
	return editSchema(cmd, name, func(s *config.ProfileSchema) ([]string, error) {
		for _, t := range s.TopicVocabulary {
			if t == topic {
				return nil, output.ConflictError(fmt.Sprintf("topic %q already exists in profile %q", topic, name))
			}
		}
		s.TopicVocabulary = append(s.TopicVocabulary, topic)
		return []string{"topic_vocabulary"}, nil
	}, fmt.Sprintf("Added topic %q to profile %q", topic, name))
}

func runDpkmsSchemaAddRule(cmd *cobra.Command, args []string) error {
	name, pattern, typ := args[0], args[1], strings.ToLower(args[2])
	if _, err := regexp.Compile(pattern); err != nil {
		return output.UsageError(fmt.Sprintf("invalid regex pattern %q: %v", pattern, err))
	}
	return editSchema(cmd, name, func(s *config.ProfileSchema) ([]string, error) {
		s.ClassificationRules = append(s.ClassificationRules, config.ClassificationRule{Pattern: pattern, Type: typ})
		return []string{"classification_rules"}, nil
	}, fmt.Sprintf("Added classification rule %q -> %q to profile %q", pattern, typ, name))
}

func runDpkmsSchemaRemoveType(cmd *cobra.Command, args []string) error {
	name, typ := args[0], strings.ToLower(args[1])
	return editSchema(cmd, name, func(s *config.ProfileSchema) ([]string, error) {
		kept, found := withoutValue(s.EntityTypes, typ)
		if !found {
			return nil, output.NotFoundError(fmt.Sprintf("entity type %q not found in profile %q", typ, name))
		}
		s.EntityTypes = kept
		return []string{"entity_types"}, nil
	}, fmt.Sprintf("Removed entity type %q from profile %q", typ, name))
}

func runDpkmsSchemaRemoveTopic(cmd *cobra.Command, args []string) error {
	name, topic := args[0], strings.ToLower(args[1])
	return editSchema(cmd, name, func(s *config.ProfileSchema) ([]string, error) {
		kept, found := withoutValue(s.TopicVocabulary, topic)
		if !found {
			return nil, output.NotFoundError(fmt.Sprintf("topic %q not found in profile %q", topic, name))
		}
		s.TopicVocabulary = kept
		return []string{"topic_vocabulary"}, nil
	}, fmt.Sprintf("Removed topic %q from profile %q", topic, name))
}

// withoutValue returns list minus every occurrence of v, and whether v
// was in it.
func withoutValue(list []string, v string) ([]string, bool) {
	kept := make([]string, 0, len(list))
	for _, x := range list {
		if x != v {
			kept = append(kept, x)
		}
	}
	return kept, len(kept) != len(list)
}
