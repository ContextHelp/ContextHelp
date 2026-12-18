package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// Served profile writes (ADR-093, "Served profile writes"): the owner
// creates, edits and deletes the instance's profile definitions over
// the API. Only a profile's name (at create), description, tags and
// default are writable; every write goes through the instance's
// profile writer, which edits the instance's own config file, reloads,
// and puts the file back when the reload is refused.

// Profile write refusals. Their texts are fixed: none quotes a path or
// a value from the config file.
var (
	// ErrProfileExists is a create of a name the instance already
	// defines, in any config layer.
	ErrProfileExists = errors.New("profile already exists")
	// ErrProfileNotFound is a write to a profile the instance does not
	// define.
	ErrProfileNotFound = errors.New("profile not found")
	// ErrProfileNotInLayer is a write to a profile another config file
	// defines: only the instance's own file is written.
	ErrProfileNotInLayer = errors.New("profile is defined by another config file of the instance; edit it there")
	// ErrProfileDefaultOverruled is a write another config source would
	// overrule: it sets the default so that the write would not take
	// effect, or the merged config would break a profile rule.
	ErrProfileDefaultOverruled = errors.New("another config source of the instance sets the default; change it there")
	// ErrProfileReloadRefused is a write the running instance refused
	// to reload; the config file was put back as it was.
	ErrProfileReloadRefused = errors.New("the instance refused to reload the change; its config file is unchanged")
	// ErrProfileConfigNotWritable is a write the instance cannot make:
	// it may not write its config file, or holds its config fixed.
	ErrProfileConfigNotWritable = errors.New("the instance cannot write its config file")
	// ErrInvalidProfile is a write the profile rules refuse: the name
	// rule, a tag or description rule, or no field to change.
	ErrInvalidProfile = errors.New("invalid profile")
)

// ProfileChangedError is a write that named a version of the profile
// other than the current one (If-Match): nothing was written.
type ProfileChangedError struct {
	// Current is the profile's current version.
	Current string
}

func (e *ProfileChangedError) Error() string {
	return "the profile changed since it was read; read it again (current version " + e.Current + ")"
}

// ConfirmRequiredError is a delete that named no version: nothing was
// deleted. Sending the delete again with Token (the profile's current
// version) as If-Match confirms it.
type ConfirmRequiredError struct {
	Token string
}

func (e *ConfirmRequiredError) Error() string {
	return "deleting a profile needs a confirm step: send the delete again with the confirm token as If-Match"
}

// ProfileInput is a profile create: the only fields a create may set.
type ProfileInput struct {
	// Name is the new profile's name (the profile name rule).
	Name string `json:"name"`
	// Description labels it; nil writes the placeholder dpkms profile
	// create writes.
	Description *string `json:"description,omitempty"`
	// Tags are its default tags.
	Tags []string `json:"tags,omitempty"`
	// Default makes it the instance default.
	Default bool `json:"default,omitempty"`
}

// ProfilePatch is a profile edit: each set field replaces that field,
// every other key of the definition stays as written. Tags replaces
// the whole set; "" and [] remove the description and the tags.
type ProfilePatch struct {
	Description *string   `json:"description,omitempty"`
	Tags        *[]string `json:"tags,omitempty"`
	Default     *bool     `json:"default,omitempty"`
}

// WithProfileWriter makes w the writer the served profile writes go
// through, the one the aps profile subscriber shares. Without one every
// write is ErrProfileConfigNotWritable.
func WithProfileWriter(w *config.ProfileWriter) Option {
	return func(s *Service) { s.profileWriter = w }
}

// profileVersion is a row's version: the first 16 bytes of the SHA-256
// of its JSON without the version, hex. Any change to what the row
// serves changes it.
func profileVersion(p Profile) string {
	p.ETag = ""
	raw, err := json.Marshal(p)
	if err != nil {
		// A Profile always encodes: maps of string to float and plain
		// values. Should one ever not, no version matches it.
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:16])
}

// currentProfile is profile slug's row as the current snapshot serves
// it, with its version.
func (s *Service) currentProfile(slug string) (Profile, bool) {
	pc := s.profileSection()
	p, ok := pc.Profiles[slug]
	if !ok {
		return Profile{}, false
	}
	return newProfile(slug, p, slug == s.defaultProfile(pc)), true
}

// CreateProfile adds a profile to the instance's config file and
// answers its served row. Refused, nothing written: a name breaking
// the profile name rule, a tag or description the rules refuse
// (ErrInvalidProfile), a name the instance defines (ErrProfileExists),
// a default another config source overrules, a refused reload, an
// unwritable config.
func (s *Service) CreateProfile(_ context.Context, in ProfileInput) (Profile, error) {
	if err := config.ValidateProfileName(in.Name); err != nil {
		return Profile{}, fmt.Errorf("%w: %w", ErrInvalidProfile, err)
	}
	fp := config.PlaceholderProfile(in.Name)
	if in.Description != nil {
		d, err := config.ProfileDescription(*in.Description)
		if err != nil {
			return Profile{}, fmt.Errorf("%w: %w", ErrInvalidProfile, err)
		}
		fp.Description = d
	}
	tags, err := config.ProfileTags(in.Tags)
	if err != nil {
		return Profile{}, fmt.Errorf("%w: %w", ErrInvalidProfile, err)
	}
	fp.Tags, fp.Default = tags, in.Default
	err = s.profileWriter.Write(func() error {
		if _, ok := s.profileSection().Profiles[in.Name]; ok {
			return ErrProfileExists
		}
		return nil
	}, func(path string, c *config.Cascade) error {
		return c.CreateProfile(path, in.Name, fp)
	})
	if err != nil {
		return Profile{}, profileWriteError(err)
	}
	return s.writtenProfile(in.Name)
}

// UpdateProfile applies patch to profile slug in the instance's config
// file and answers its served row. ifMatch, when set, is the version
// the caller read: a profile at another version is a
// *ProfileChangedError and nothing is written. Refused too: no field
// set or a field the rules refuse (ErrInvalidProfile), an absent
// profile (ErrProfileNotFound), one another config file defines
// (ErrProfileNotInLayer), a default another source overrules, a refused
// reload, an unwritable config.
func (s *Service) UpdateProfile(_ context.Context, slug string, patch ProfilePatch, ifMatch string) (Profile, error) {
	if err := config.ValidateProfileName(slug); err != nil {
		return Profile{}, fmt.Errorf("%w: %w", ErrInvalidProfile, err)
	}
	if patch.Description == nil && patch.Tags == nil && patch.Default == nil {
		return Profile{}, fmt.Errorf("%w: nothing to change: give description, tags or default", ErrInvalidProfile)
	}
	var description string
	if patch.Description != nil {
		d, err := config.ProfileDescription(*patch.Description)
		if err != nil {
			return Profile{}, fmt.Errorf("%w: %w", ErrInvalidProfile, err)
		}
		description = d
	}
	var tags []string
	if patch.Tags != nil {
		t, err := config.ProfileTags(*patch.Tags)
		if err != nil {
			return Profile{}, fmt.Errorf("%w: %w", ErrInvalidProfile, err)
		}
		tags = t
	}
	err := s.profileWriter.Write(func() error {
		return s.checkVersion(slug, ifMatch, false)
	}, func(path string, c *config.Cascade) error {
		_, err := c.EditProfile(path, slug, func(p *config.FocusProfile) ([]string, error) {
			var fields []string
			if patch.Description != nil {
				p.Description = description
				fields = append(fields, config.ProfileFieldDescription)
			}
			if patch.Tags != nil {
				p.Tags = slices.Clone(tags)
				fields = append(fields, config.ProfileFieldTags)
			}
			if patch.Default != nil {
				p.Default = *patch.Default
				fields = append(fields, config.ProfileFieldDefault)
			}
			return fields, nil
		})
		return err
	})
	if err != nil {
		return Profile{}, profileWriteError(err)
	}
	return s.writtenProfile(slug)
}

// DeleteProfile removes profile slug from the instance's config file.
// The confirm step is the server's: without ifMatch nothing is deleted
// and the answer is a *ConfirmRequiredError carrying the profile's
// current version as the token; ifMatch for another version is a
// *ProfileChangedError. Refused too: an absent profile, one another
// config file defines, a refused reload, an unwritable config.
func (s *Service) DeleteProfile(_ context.Context, slug, ifMatch string) error {
	err := s.profileWriter.Write(func() error {
		return s.checkVersion(slug, ifMatch, true)
	}, func(path string, _ *config.Cascade) error {
		return config.RemoveProfile(path, slug)
	})
	if err != nil {
		return profileWriteError(err)
	}
	return nil
}

// checkVersion checks, under the writer's lock, that profile slug
// exists and is at version ifMatch. An empty ifMatch passes, unless
// confirm asks for it: then it is a *ConfirmRequiredError with the
// current version.
func (s *Service) checkVersion(slug, ifMatch string, confirm bool) error {
	row, ok := s.currentProfile(slug)
	if !ok {
		return ErrProfileNotFound
	}
	switch {
	case ifMatch == "" && confirm:
		return &ConfirmRequiredError{Token: row.ETag}
	case ifMatch != "" && ifMatch != row.ETag:
		return &ProfileChangedError{Current: row.ETag}
	}
	return nil
}

// writtenProfile is the row of profile slug after a write the instance
// reloaded.
func (s *Service) writtenProfile(slug string) (Profile, error) {
	row, ok := s.currentProfile(slug)
	if !ok {
		return Profile{}, fmt.Errorf("profile %s: written and reloaded, but not served", slug)
	}
	return row, nil
}

// profileWriteError restates a config edit's refusal as the service's.
func profileWriteError(err error) error {
	var rule *config.ProfileRuleError
	switch {
	case errors.Is(err, config.ErrProfileExists):
		return ErrProfileExists
	case errors.Is(err, config.ErrProfileNotInLayer):
		return ErrProfileNotInLayer
	case errors.Is(err, config.ErrCascadeOverrules):
		return ErrProfileDefaultOverruled
	case errors.Is(err, config.ErrReloadRefused):
		return ErrProfileReloadRefused
	case errors.Is(err, config.ErrConfigNotWritable):
		return ErrProfileConfigNotWritable
	case errors.As(err, &rule):
		return fmt.Errorf("%w: the profile section would break a profile rule (%s)", ErrInvalidProfile, rule.Rule)
	}
	return err
}
