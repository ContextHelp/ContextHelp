package cmd

import (
	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
)

// activeProfileName is the focus profile cmd runs under: --profile when
// passed (an explicit "" selects none), else profile.default (CTXT_PROFILE
// over the config file, merged into cfg by Load), else none — the server
// then applies its own default. Every command that honours the global
// --profile resolves it here; see config.ProfileConfig.Active. The name
// is this client's preference; the definition is the instance's.
//
// The flag is read from cmd, never from viper: viper's "profile" key is an
// alias target for "profile.default" and does not tell a passed flag from
// an unset one.
func activeProfileName(cmd *cobra.Command) string {
	var flag string
	var flagSet bool
	if cmd != nil {
		if f := cmd.Flags().Lookup("profile"); f != nil && f.Changed {
			flag, flagSet = f.Value.String(), true
		}
	}
	var p config.ProfileConfig
	if cfg != nil {
		p = cfg.Profile
	}
	return p.Active(flag, flagSet)
}

// instanceProfiles reads the instance's profile definitions over GET
// /profiles. ctxt keeps no copy of them (ADR-077 §6). The route is
// owner-only: a restricted principal gets exit 5.
func instanceProfiles(cmd *cobra.Command) ([]dpkmsclient.Profile, error) {
	client, err := newDpkmsClient(cmd, dpkmsclient.DefaultTimeout)
	if err != nil {
		return nil, err
	}
	return client.Profiles(cmdContext(cmd))
}

// instanceProfile is the instance's definition of name; ok is false when
// the instance defines none by that name.
func instanceProfile(cmd *cobra.Command, name string) (dpkmsclient.Profile, bool, error) {
	all, err := instanceProfiles(cmd)
	if err != nil {
		return dpkmsclient.Profile{}, false, err
	}
	for _, p := range all {
		if p.Slug == name {
			return p, true, nil
		}
	}
	return dpkmsclient.Profile{}, false, nil
}

// activeProfile resolves the active profile name and fetches its
// definition from the instance, only when a name is active (no request
// otherwise). ok is false when no profile is active or the instance
// defines none by that name.
func activeProfile(cmd *cobra.Command) (string, config.FocusProfile, bool, error) {
	name := activeProfileName(cmd)
	if name == "" {
		return "", config.FocusProfile{}, false, nil
	}
	p, ok, err := instanceProfile(cmd, name)
	if err != nil || !ok {
		return name, config.FocusProfile{}, false, err
	}
	return name, p.FocusProfile(), true, nil
}

// profileNotFound is the answer for a name the instance does not define:
// NOT_FOUND, exit 3.
func profileNotFound(name string) error {
	e := output.NotFoundError("profile not found on the instance: " + name)
	e.SuggestedFix = "run `ctxt profile list` for the instance's profiles"
	return e
}

// explicitProfileName is the profile the caller passed with --profile, or
// "" when the flag was not passed. profile.default is never returned: an
// implicit default must not travel to a server as a request input.
func explicitProfileName(cmd *cobra.Command) string {
	if cmd == nil {
		return ""
	}
	if f := cmd.Flags().Lookup("profile"); f != nil && f.Changed {
		return f.Value.String()
	}
	return ""
}
