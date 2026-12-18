package cmd

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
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
  dpkms profile list
  dpkms profile create research --description "Research notes" --tag papers
  dpkms profile create acme:writer
  dpkms profile edit research --tag reading --default
  dpkms profile schema add-type research decision
  dpkms profile rm research --confirm-token=<sha>`,
}

// profileNameHelp states the server's profile name rule, quoting
// config.ProfileNameRule so the help and the refusal never drift.
const profileNameHelp = `The profile name rule: ` + config.ProfileNameRule + `.
A name breaking it exits 2, naming the part that broke. The name is
fixed once the profile is created; to rename, create the new profile
and rm the old one.`

// profileValueHelp states the rules for tags and descriptions: the
// object tag rule (taglabel), with its limits.
var profileValueHelp = fmt.Sprintf(`A tag follows the object tag rule: a leading "#" is dropped, in a
plain tag each joiner (tags.joiner: "-" and "_" by default) is stored
as a space, a prefixed tag (lang:go) is kept as written, case is kept,
and a tag equal to an earlier or existing one ignoring case and joiners
is not added. A --tag or --untag value names exactly one tag (join its
words with a joiner); --tags separates tags by commas or spaces.
Refused (exit 2): a value naming no tag or more than one; a control,
bidirectional-control or zero-width character; a tag over %d bytes;
more than %d values in one flag, or an edit leaving the profile more
than %d tags. A description is one line without control characters
(a line break or an ANSI escape exits 2).`, taglabel.MaxTagBytes, taglabel.MaxTags, taglabel.MaxTags)

// profileCascadeHelp says which files a create or edit is checked
// against, and that the project file is the current directory's.
const profileCascadeHelp = `The check reads the files this command loads: the system and user
files, -c files, the environment, and the project file found from the
current directory (.contexthelp/dpkms.yaml, walking up). An instance
reads the project file of the directory it was started in: run the
command there, or the check sees another project file than the
instance does.`

// profileDefaultHelp says what being the default means in the file.
const profileDefaultHelp = `--default makes the profile the instance default: profile.default
names it, and no other profile in the file stays marked default.`

var dpkmsProfileCreateCmd = &cobra.Command{
	Use:   "create <profile>",
	Short: "Create a focus profile in the instance config",
	Long: `Add a focus profile. --description labels it (default: a
placeholder), --tag adds a default tag (repeatable). Fails (exit 4)
when the instance already defines one by that name, or when --default
would not take effect because another config file sets the default.

` + profileCascadeHelp + `

` + profileValueHelp + `

` + profileNameHelp + `

` + profileDefaultHelp + `

` + profileOwnerHelp,
	Args: cobra.ExactArgs(1),
	RunE: runDpkmsProfileCreate,
}

var dpkmsProfileEditCmd = &cobra.Command{
	Use:   "edit <profile>",
	Short: "Change a focus profile's description, tags or default",
	Long: `Change the description, default tags or default status of a focus
profile in the instance config. Only the fields named by a flag change;
the schema has its own commands (dpkms profile schema), other settings
are edited in the file.

  --description <text>  replace the description ("" removes it)
  --tag <tag>           add a tag (repeatable; one already there is kept)
  --untag <tag>         remove a tag (repeatable; matched ignoring case
                        and joiners; one not there changes nothing)
  --tags <a,b>          replace the whole tag set ("" removes every tag);
                        not with --tag or --untag
  --default             make it the instance default
  --default=false       stop it being the default: profile.default no
                        longer names it. With more than one profile the
                        instance then has no default (as after rm of the
                        default); with a single profile, it stays the
                        default

` + profileValueHelp + `
One tag given to both --tag and --untag exits 2.

The edit is checked against every config file the instance loads, not
only the one written: when another file (or the environment) sets the
default so that --default or --default=false would not take effect, or
the merged config would have two defaults, the edit is refused (exit 4)
naming that file.

` + profileCascadeHelp + `

An edit that changes no value writes nothing, asks no instance to
reload and reports no updated field ("applies": "unchanged" in
--format json).

At least one flag is needed (exit 2 otherwise). A profile the instance
does not define exits 3.

` + profileNameHelp + `

` + profileOwnerHelp,
	Args: cobra.ExactArgs(1),
	RunE: runDpkmsProfileEdit,
}

var dpkmsProfileListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the focus profiles in the instance config",
	Long: `List the focus profiles the instance config defines, by name, with
their description and tags, the default marked "*". "No default" when
the instance has none: profile.default unset, no profile marked default
and more than one profile (a single profile is the default). A running
instance started with --profile keeps that default until it restarts.

Reads the config files only; no request reaches an instance. ctxt
profile list reads what a running instance serves.`,
	Args: cobra.NoArgs,
	RunE: runDpkmsProfileList,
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
	dpkmsProfileCmd.AddCommand(dpkmsProfileListCmd, dpkmsProfileCreateCmd, dpkmsProfileEditCmd, dpkmsProfileRmCmd, dpkmsProfileSchemaCmd)

	dpkmsProfileCreateCmd.Flags().String("description", "", "Description of the profile (default: a placeholder)")
	dpkmsProfileCreateCmd.Flags().StringArray("tag", nil, "Default tag of the profile (repeatable)")
	dpkmsProfileCreateCmd.Flags().Bool("default", false, "Make the profile the instance default")

	dpkmsProfileEditCmd.Flags().String("description", "", `New description ("" removes it)`)
	dpkmsProfileEditCmd.Flags().StringArray("tag", nil, "Add a tag (repeatable)")
	dpkmsProfileEditCmd.Flags().StringArray("untag", nil, "Remove a tag (repeatable)")
	dpkmsProfileEditCmd.Flags().String("tags", "", `Replace the whole tag set, separated by commas or spaces ("" removes every tag)`)
	dpkmsProfileEditCmd.Flags().Bool("default", false, "Make the profile the instance default (--default=false: stop it being the default)")

	cliconv.WithSideEffect(dpkmsProfileListCmd, cliconv.SideEffectRead)
	cliconv.WithIdempotency(dpkmsProfileListCmd, cliconv.IdempotencyYes)
	cliconv.WithExamples(dpkmsProfileListCmd, []cliconv.Example{
		{Title: "List the instance's profiles", Command: "dpkms profile list"},
		{Title: "As JSON", Command: "dpkms profile list --format json"},
	})

	cliconv.WithSideEffect(dpkmsProfileEditCmd, cliconv.SideEffectWrite)
	cliconv.WithIdempotency(dpkmsProfileEditCmd, cliconv.IdempotencyYes)
	cliconv.WithExamples(dpkmsProfileEditCmd, []cliconv.Example{
		{Title: "Change the description", Command: `dpkms profile edit research --description "Research notes"`},
		{Title: "Add and remove tags", Command: "dpkms profile edit research --tag papers --untag drafts"},
		{Title: "Make it the default", Command: "dpkms profile edit research --default"},
	})
	cliconv.WithNextSteps(dpkmsProfileEditCmd, []cliconv.NextStep{
		{Suggest: "dpkms profile list", Reason: "see the profiles and which is the default"},
	})
	dpkmsProfileSchemaCmd.AddCommand(dpkmsSchemaAddTypeCmd, dpkmsSchemaAddTopicCmd, dpkmsSchemaAddRuleCmd,
		dpkmsSchemaRemoveTypeCmd, dpkmsSchemaRemoveTopicCmd)

	cliconv.WithSideEffect(dpkmsProfileCreateCmd, cliconv.SideEffectWrite)
	cliconv.WithExamples(dpkmsProfileCreateCmd, []cliconv.Example{
		{Title: "Create a profile", Command: "dpkms profile create research"},
		{Title: "With a description, tags, as the default", Command: `dpkms profile create research --description "Research notes" --tag papers --default`},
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
	p := config.PlaceholderProfile(name)
	if cmd.Flags().Changed("description") {
		d, _ := cmd.Flags().GetString("description")
		var err error
		if p.Description, err = cleanDescription(d); err != nil {
			return err
		}
	}
	tags, err := profileTags("--tag", flagItems(cmd.Flags(), "tag"))
	if err != nil {
		return err
	}
	p.Tags = tags
	p.Default, _ = cmd.Flags().GetBool("default")
	path, err := profileConfigPath()
	if err != nil {
		return err
	}
	if instanceProfile(name) {
		e := output.ConflictError("profile already exists: " + name)
		e.SuggestedFix = "choose a different name, or run `ctxt profile view " + name + "` to inspect the existing one"
		return e
	}
	cascade, err := profileCascade()
	if err != nil {
		return err
	}
	if err := cascade.CreateProfile(path, name, p); err != nil {
		if errors.Is(err, config.ErrProfileExists) {
			return output.ConflictError(err.Error())
		}
		if errors.Is(err, config.ErrCascadeOverrules) {
			return cascadeConflict(err)
		}
		return fmt.Errorf("create profile: %w", err)
	}
	return reportProfileEdit(cmd, path, "it already served "+name, map[string]any{"name": name, "created": true}, "Created profile: "+name)
}

// profileCascade is the config cascade this run loaded, so a profile
// edit is checked against every file, not only the one it writes.
func profileCascade() (*config.Cascade, error) {
	c, err := config.NewCascade(binName, cfgPaths, cfgOverrides)
	if err != nil {
		return nil, fmt.Errorf("config cascade: %w", err)
	}
	return c, nil
}

// cascadeConflict is the refusal (exit 4) of an edit another config
// source overrules.
func cascadeConflict(err error) error {
	e := output.ConflictError(err.Error())
	e.SuggestedFix = "change the default in the file named, or make this edit there"
	return e
}

// profileTags reads each of flag's values as one tag by the object tag
// rule (taglabel.ParseOne) and drops repeats under taglabel.MatchKey,
// keeping the first. Refused (exit 2): a value naming no tag or more
// than one, a tag the rule refuses, and more than taglabel.MaxTags
// values.
func profileTags(flag string, vals []string) ([]string, error) {
	if len(vals) > taglabel.MaxTags {
		return nil, output.UsageError(fmt.Sprintf("%s: %d tags in one request; at most %d", flag, len(vals), taglabel.MaxTags))
	}
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		t, err := taglabel.ParseOne(v)
		if err != nil {
			return nil, output.UsageError(flag + ": " + err.Error())
		}
		out = append(out, t)
	}
	return taglabel.Dedupe(out), nil
}

// replaceTags reads --tags by the object tag rule (taglabel.Parse):
// commas and spaces separate. "" is the empty set; any other value
// naming no tag is refused (exit 2), so a stray "#" never clears the
// set.
func replaceTags(v string) ([]string, error) {
	if v == "" {
		return []string{}, nil
	}
	tags, err := taglabel.Parse([]string{v})
	if err != nil {
		return nil, output.UsageError("--tags: " + err.Error())
	}
	if len(tags) == 0 {
		return nil, output.UsageError(fmt.Sprintf(`--tags %s names no tag; to remove every tag give --tags ""`, strconv.QuoteToASCII(v)))
	}
	return tags, nil
}

// flagItems is the items of the list flag name as given. pflag's
// GetStringArray round-trips the value through CSV, which loses a
// blank item ("--tag ”"); the raw slice keeps it so it is refused.
func flagItems(f *pflag.FlagSet, name string) []string {
	if fl := f.Lookup(name); fl != nil {
		if sv, ok := fl.Value.(pflag.SliceValue); ok {
			return sv.GetSlice()
		}
	}
	return nil
}

// cleanDescription trims a description. Refused (exit 2): a line break
// (list shows each profile on one line), any other control character
// (an ANSI escape would reach the terminal of whoever lists it) and
// invalid UTF-8.
func cleanDescription(d string) (string, error) {
	if strings.ContainsAny(d, "\r\n") {
		return "", output.UsageError("the description holds a line break: give it on one line")
	}
	for off, r := range d {
		if r == utf8.RuneError {
			if _, size := utf8.DecodeRuneInString(d[off:]); size <= 1 {
				return "", output.UsageError(fmt.Sprintf("the description holds invalid UTF-8 at byte %d", off))
			}
		}
		if unicode.Is(unicode.Cc, r) {
			return "", output.UsageError(fmt.Sprintf("the description holds control character U+%04X at byte %d", r, off))
		}
	}
	return strings.TrimSpace(d), nil
}

// profileEdit is the change edit's flags ask for.
type profileEdit struct {
	description *string
	add, remove []string
	replace     *[]string
	isDefault   *bool
}

// readProfileEdit reads edit's flags, refusing (exit 2) none set,
// --tags beside --tag or --untag, a tag the tag rule refuses
// (profileTags, replaceTags), one tag both added and removed (under
// taglabel.MatchKey), and a description cleanDescription refuses.
func readProfileEdit(cmd *cobra.Command) (profileEdit, error) {
	var e profileEdit
	f := cmd.Flags()
	if !f.Changed("description") && !f.Changed("tag") && !f.Changed("untag") && !f.Changed("tags") && !f.Changed("default") {
		return e, output.UsageError("nothing to change: give --description, --tag, --untag, --tags or --default")
	}
	if f.Changed("tags") && (f.Changed("tag") || f.Changed("untag")) {
		return e, output.UsageError("--tags replaces the whole tag set: use it without --tag and --untag")
	}
	if f.Changed("description") {
		d, _ := f.GetString("description")
		d, err := cleanDescription(d)
		if err != nil {
			return e, err
		}
		e.description = &d
	}
	var err error
	if e.add, err = profileTags("--tag", flagItems(f, "tag")); err != nil {
		return e, err
	}
	if e.remove, err = profileTags("--untag", flagItems(f, "untag")); err != nil {
		return e, err
	}
	for _, t := range e.add {
		if slices.ContainsFunc(e.remove, sameTag(t)) {
			return e, output.UsageError(fmt.Sprintf("tag %s is both added (--tag) and removed (--untag): give it to one", taglabel.Quote(t)))
		}
	}
	if f.Changed("tags") {
		v, _ := f.GetString("tags")
		tags, err := replaceTags(v)
		if err != nil {
			return e, err
		}
		e.replace = &tags
	}
	if f.Changed("default") {
		d, _ := f.GetBool("default")
		e.isDefault = &d
	}
	return e, nil
}

// sameTag matches a tag equal to t under taglabel.MatchKey.
func sameTag(t string) func(string) bool {
	k := taglabel.MatchKey(t)
	return func(x string) bool { return taglabel.MatchKey(x) == k }
}

// apply changes p as e asks and returns the fields it named. Tags match
// under taglabel.MatchKey: a removed tag takes every tag equal to it, an
// added one equal to a tag already there keeps that spelling, and
// removing a tag p lacks changes nothing (edit stays idempotent).
// Refused (exit 2): adding past taglabel.MaxTags tags.
func (e profileEdit) apply(name string, p *config.FocusProfile) ([]string, error) {
	var fields []string
	if e.description != nil {
		p.Description = *e.description
		fields = append(fields, config.ProfileFieldDescription)
	}
	if e.replace != nil || len(e.add) > 0 || len(e.remove) > 0 {
		tags := slices.Clone(p.Tags)
		if e.replace != nil {
			tags = slices.Clone(*e.replace)
		}
		for _, t := range e.remove {
			tags = slices.DeleteFunc(tags, sameTag(t))
		}
		for _, t := range e.add {
			if !slices.ContainsFunc(tags, sameTag(t)) {
				tags = append(tags, t)
			}
		}
		if len(e.add) > 0 && len(tags) > taglabel.MaxTags {
			return nil, output.UsageError(fmt.Sprintf("profile %q would hold %d tags; at most %d", name, len(tags), taglabel.MaxTags))
		}
		p.Tags = tags
		fields = append(fields, config.ProfileFieldTags)
	}
	if e.isDefault != nil {
		p.Default = *e.isDefault
		fields = append(fields, config.ProfileFieldDefault)
	}
	return fields, nil
}

func runDpkmsProfileEdit(cmd *cobra.Command, args []string) error {
	name := args[0]
	if err := checkProfileName(name); err != nil {
		return err
	}
	e, err := readProfileEdit(cmd)
	if err != nil {
		return err
	}
	path, err := profileConfigPath()
	if err != nil {
		return err
	}
	if !instanceProfile(name) {
		return profileNotFound(name)
	}
	cascade, err := profileCascade()
	if err != nil {
		return err
	}
	changed, err := cascade.EditProfile(path, name, func(p *config.FocusProfile) ([]string, error) {
		return e.apply(name, p)
	})
	if err != nil {
		var oe *output.Error
		if errors.As(err, &oe) {
			return oe
		}
		if errors.Is(err, config.ErrCascadeOverrules) {
			return cascadeConflict(err)
		}
		return fmt.Errorf("edit profile: %w", layerError(err, path))
	}
	if len(changed) == 0 {
		// Nothing written: no instance is asked to reload.
		if isJSONOutput() {
			return outputJSON(cmd.OutOrStdout(), map[string]any{"name": name, "updated": []string{}, "applies": appliesUnchanged})
		}
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "No change to profile: "+name)
		return err
	}
	return reportProfileEdit(cmd, path, "its profiles did not change", map[string]any{"name": name, "updated": changed}, "Updated profile: "+name)
}

// profileListEntry is one profile of dpkms profile list.
type profileListEntry struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
	Default     bool     `json:"default"`
}

// runDpkmsProfileList lists the profiles of the instance's merged
// config, by name, and its effective default ("" for none).
func runDpkmsProfileList(cmd *cobra.Command, _ []string) error {
	var pc config.ProfileConfig
	if cfg != nil {
		pc = cfg.Profile
	}
	def := pc.EffectiveDefault()
	entries := make([]profileListEntry, 0, len(pc.Profiles))
	for _, name := range slices.Sorted(maps.Keys(pc.Profiles)) {
		p := pc.Profiles[name]
		tags := p.Tags
		if tags == nil {
			tags = []string{}
		}
		entries = append(entries, profileListEntry{Name: name, Description: p.Description, Tags: tags, Default: name == def})
	}
	if isJSONOutput() {
		return outputJSON(cmd.OutOrStdout(), map[string]any{"default": def, "profiles": entries})
	}
	w := cmd.OutOrStdout()
	if def == "" {
		fmt.Fprintln(w, "No default")
	} else {
		fmt.Fprintf(w, "Instance default: %s\n", def)
	}
	if len(entries) == 0 {
		fmt.Fprintln(w, "No profiles defined.")
	}
	for _, e := range entries {
		line := "  " + e.Name
		if e.Default {
			line = "* " + e.Name
		}
		if e.Description != "" {
			line += " - " + e.Description
		}
		if len(e.Tags) > 0 {
			line += " [" + strings.Join(e.Tags, ", ") + "]"
		}
		fmt.Fprintln(w, line)
	}
	return nil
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
