package cmd

import (
	"errors"
	"fmt"
	"slices"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
)

// ctxt profile create|edit|rm: the served profile writes (ADR-093,
// "Served profile writes"). The instance checks every field again; the
// checks here only refuse, before any request, what it would refuse.

// rawItems is the items of the list flag name as given. pflag's
// GetStringArray round-trips the value through CSV, which loses a blank
// item (--tag ""); the raw slice keeps it so it is refused.
func rawItems(f *pflag.FlagSet, name string) []string {
	if fl := f.Lookup(name); fl != nil {
		if sv, ok := fl.Value.(pflag.SliceValue); ok {
			return sv.GetSlice()
		}
	}
	return nil
}

// profileTagsFlag checks flag's tags by the instance's profile tag
// rule (exit 2 on a refusal).
func profileTagsFlag(f *pflag.FlagSet, flag string) ([]string, error) {
	tags, err := config.ProfileTags(rawItems(f, flag))
	if err != nil {
		return nil, output.UsageError("--" + flag + ": " + err.Error())
	}
	return tags, nil
}

// profileDescriptionFlag is --description checked by the instance's
// rule (exit 2), nil when the flag is not given.
func profileDescriptionFlag(f *pflag.FlagSet) (*string, error) {
	if !f.Changed("description") {
		return nil, nil
	}
	raw, _ := f.GetString("description")
	d, err := config.ProfileDescription(raw)
	if err != nil {
		return nil, output.UsageError("--description: " + err.Error())
	}
	return &d, nil
}

// profileWriteError adds what to do next to an instance's refusal of a
// profile write.
func profileWriteError(err error) error {
	var re *dpkmsclient.RemoteError
	var oe *output.Error
	if !errors.As(err, &re) || !errors.As(err, &oe) {
		return err
	}
	switch re.Code {
	case "PRECONDITION_FAILED":
		oe.SuggestedFix = "the profile changed since it was read: run the command again"
	case "PROFILE_NOT_IN_LAYER":
		oe.SuggestedFix = "another config file of the instance defines it: edit that file on the instance"
	case "DEFAULT_OVERRULED":
		oe.SuggestedFix = "another config source of the instance sets the default: change it there"
	case "RELOAD_REFUSED":
		oe.SuggestedFix = "dpkms reload on the instance says why it refuses its config"
	case "CONFIG_NOT_WRITABLE":
		oe.Code, oe.ExitCode = output.CodePrerequisite, output.ExitPrerequisite
		oe.SuggestedFix = "the instance cannot write its config file (owner, permissions, a read-only mount): fix that on the instance, or run dpkms profile there"
	case "PROFILE_EXISTS":
		oe.SuggestedFix = "choose another name, or ctxt profile edit the existing one"
	}
	return err
}

// printProfileRow prints a written row: as served under --format json,
// else line.
func printProfileRow(cmd *cobra.Command, row dpkmsclient.Profile, line string) error {
	if isJSONOutput() {
		return outputJSON(cmd.OutOrStdout(), row)
	}
	_, err := fmt.Fprintln(cmd.OutOrStdout(), line)
	return err
}

func runProfileCreate(cmd *cobra.Command, args []string) error {
	name := args[0]
	if err := config.ValidateProfileName(name); err != nil {
		return output.UsageError(err.Error())
	}
	f := cmd.Flags()
	in := dpkmsclient.ProfileCreate{Name: name}
	var err error
	if in.Description, err = profileDescriptionFlag(f); err != nil {
		return err
	}
	if in.Tags, err = profileTagsFlag(f, "tag"); err != nil {
		return err
	}
	in.Default, _ = f.GetBool("default")
	client, err := newDpkmsClient(cmd, dpkmsclient.DefaultTimeout)
	if err != nil {
		return err
	}
	row, err := client.CreateProfile(cmdContext(cmd), in)
	if err != nil {
		return profileWriteError(err)
	}
	return printProfileRow(cmd, row, "Created profile: "+row.Slug)
}

// profileEditFlags is the change edit's flags ask for.
type profileEditFlags struct {
	description *string
	add, remove []string
	replace     *[]string
	isDefault   *bool
}

// readProfileEditFlags reads edit's flags, refusing (exit 2) none set,
// --tags beside --tag or --untag, a tag or description the instance's
// rules refuse, and one tag both added and removed.
func readProfileEditFlags(f *pflag.FlagSet) (profileEditFlags, error) {
	var e profileEditFlags
	if !f.Changed("description") && !f.Changed("tag") && !f.Changed("untag") && !f.Changed("tags") && !f.Changed("default") {
		return e, output.UsageError("nothing to change: give --description, --tag, --untag, --tags or --default")
	}
	if f.Changed("tags") && (f.Changed("tag") || f.Changed("untag")) {
		return e, output.UsageError("--tags replaces the whole tag set: use it without --tag and --untag")
	}
	var err error
	if e.description, err = profileDescriptionFlag(f); err != nil {
		return e, err
	}
	if e.add, err = profileTagsFlag(f, "tag"); err != nil {
		return e, err
	}
	if e.remove, err = profileTagsFlag(f, "untag"); err != nil {
		return e, err
	}
	for _, t := range e.add {
		if slices.ContainsFunc(e.remove, sameTag(t)) {
			return e, output.UsageError(fmt.Sprintf("tag %q is both added (--tag) and removed (--untag): give it to one", t))
		}
	}
	if f.Changed("tags") {
		tags, err := profileTagsFlag(f, "tags")
		if err != nil {
			return e, err
		}
		if tags == nil {
			tags = []string{}
		}
		e.replace = &tags
	}
	if f.Changed("default") {
		d, _ := f.GetBool("default")
		e.isDefault = &d
	}
	return e, nil
}

// sameTag matches a tag equal to t under the tag comparison.
func sameTag(t string) func(string) bool {
	key := taglabel.MatchKey(t)
	return func(o string) bool { return taglabel.MatchKey(o) == key }
}

// patch is the edit of p e asks for. A tag to remove that p lacks is
// refused (exit 3).
func (e profileEditFlags) patch(p dpkmsclient.Profile) (dpkmsclient.ProfilePatch, error) {
	out := dpkmsclient.ProfilePatch{Description: e.description, Default: e.isDefault}
	if e.replace == nil && len(e.add) == 0 && len(e.remove) == 0 {
		return out, nil
	}
	tags := slices.Clone(p.Tags)
	if e.replace != nil {
		tags = slices.Clone(*e.replace)
	}
	for _, t := range e.remove {
		i := slices.IndexFunc(tags, sameTag(t))
		if i < 0 {
			return out, output.NotFoundError(fmt.Sprintf("tag %q not found in profile %q", t, p.Slug))
		}
		tags = slices.Delete(tags, i, i+1)
	}
	for _, t := range e.add {
		if !slices.ContainsFunc(tags, sameTag(t)) {
			tags = append(tags, t)
		}
	}
	if tags == nil {
		tags = []string{}
	}
	out.Tags = &tags
	return out, nil
}

func runProfileEdit(cmd *cobra.Command, args []string) error {
	name := args[0]
	if err := config.ValidateProfileName(name); err != nil {
		return output.UsageError(err.Error())
	}
	e, err := readProfileEditFlags(cmd.Flags())
	if err != nil {
		return err
	}
	client, err := newDpkmsClient(cmd, dpkmsclient.DefaultTimeout)
	if err != nil {
		return err
	}
	ctx := cmdContext(cmd)
	current, ok, err := client.Profile(ctx, name)
	if err != nil {
		return err
	}
	if !ok {
		return profileNotFound(name)
	}
	patch, err := e.patch(current)
	if err != nil {
		return err
	}
	version, _ := cmd.Flags().GetString("if-match")
	if version == "" {
		version = current.ETag
	}
	row, err := client.UpdateProfile(ctx, name, patch, version)
	if err != nil {
		return profileWriteError(err)
	}
	return printProfileRow(cmd, row, "Updated profile: "+row.Slug)
}

func runProfileRm(cmd *cobra.Command, args []string) error {
	name := args[0]
	client, err := newDpkmsClient(cmd, dpkmsclient.DefaultTimeout)
	if err != nil {
		return err
	}
	ctx := cmdContext(cmd)
	version, _ := cmd.Flags().GetString("if-match")
	if version == "" {
		// The instance's confirm step: a delete naming no version
		// deletes nothing and answers the token to send back.
		err := client.DeleteProfile(ctx, name, "")
		token, ok := dpkmsclient.ConfirmToken(err)
		if !ok {
			if err != nil {
				return profileWriteError(err)
			}
			return fmt.Errorf("profile rm %s: the instance deleted without its confirm step", name)
		}
		version = token
	}
	if err := client.DeleteProfile(ctx, name, version); err != nil {
		return profileWriteError(err)
	}
	if isJSONOutput() {
		return outputJSON(cmd.OutOrStdout(), map[string]any{"name": name, "removed": true})
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), "Removed profile: "+name)
	return err
}
