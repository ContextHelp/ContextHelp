package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	kitconfig "hop.top/kit/go/core/config"
)

// threeFiles writes a system, a user and a project config file, each in
// its own directory ("" leaves that file absent), and returns the
// cascade that loads them, in that order, plus the three paths.
func threeFiles(t *testing.T, system, user, project string) (c *Cascade, sys, usr, proj string) {
	t.Helper()
	write := func(dir, body string) string {
		path := filepath.Join(t.TempDir(), dir, "dpkms.yaml")
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		if body != "" {
			require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
		}
		return path
	}
	sys, usr, proj = write("system", system), write("user", user), write("project", project)
	c, err := NewCascade("dpkms", nil, nil)
	require.NoError(t, err)
	c.opts.SystemConfigPath, c.opts.UserConfigPath, c.opts.ProjectConfigPath = sys, usr, proj
	return c, sys, usr, proj
}

func makeDefault(on bool) func(p *FocusProfile) ([]string, error) {
	return func(p *FocusProfile) ([]string, error) {
		p.Default = on
		return []string{ProfileFieldDefault}, nil
	}
}

// Making a profile the default in one file while another file of the
// cascade marks a different profile default: true would leave the
// merged config unloadable. Refused, naming the other file; nothing is
// written.
func TestCascadeEditDefaultConflict(t *testing.T) {
	for _, c := range []struct{ name, system, project string }{
		{"lower file marks another default", "profile:\n  profiles:\n    z:\n      default: true\n", ""},
		{"higher file marks another default", "", "profile:\n  profiles:\n    z:\n      default: true\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			cas, sys, usr, proj := threeFiles(t, c.system, "profile:\n  profiles:\n    y:\n      description: Y\n", c.project)
			before := readLayer(t, usr)

			_, err := cas.EditProfile(usr, "y", makeDefault(true))
			require.ErrorIs(t, err, ErrCascadeOverrules)
			other := sys
			if c.project != "" {
				other = proj
			}
			assert.Contains(t, err.Error(), other)
			assert.Equal(t, before, readLayer(t, usr), "a refused edit writes nothing")
		})
	}
}

// A file of higher precedence setting profile.default decides the
// default: --default in a lower file would not take effect, and
// --default=false would leave the profile the default. Both refused,
// naming that file.
func TestCascadeEditDefaultShadowed(t *testing.T) {
	cas, _, usr, proj := threeFiles(t, "",
		"profile:\n  profiles:\n    y: {}\n    x: {}\n",
		"profile:\n  default: x\n")
	before := readLayer(t, usr)

	_, err := cas.EditProfile(usr, "y", makeDefault(true))
	require.ErrorIs(t, err, ErrCascadeOverrules)
	assert.Contains(t, err.Error(), proj)

	_, err = cas.EditProfile(usr, "x", makeDefault(false))
	require.ErrorIs(t, err, ErrCascadeOverrules)
	assert.Contains(t, err.Error(), proj)
	assert.Equal(t, before, readLayer(t, usr))
}

// With no other file setting a default, --default goes through and the
// merged default is the profile asked for.
func TestCascadeEditDefaultAccepted(t *testing.T) {
	cas, _, usr, _ := threeFiles(t, "profile:\n  profiles:\n    z: {}\n", "profile:\n  profiles:\n    y: {}\n", "")
	changed, err := cas.EditProfile(usr, "y", makeDefault(true))
	require.NoError(t, err)
	assert.Equal(t, []string{ProfileFieldDefault}, changed)

	var merged Config
	require.NoError(t, kitconfig.Load(&merged, cas.opts))
	assert.Equal(t, "y", merged.Profile.EffectiveDefault())
}

// create --default is checked the same way.
func TestCascadeCreateDefaultConflict(t *testing.T) {
	cas, _, usr, proj := threeFiles(t, "", "profile:\n  profiles:\n    y: {}\n", "profile:\n  profiles:\n    z:\n      default: true\n")
	before := readLayer(t, usr)
	err := cas.CreateProfile(usr, "w", FocusProfile{Description: "W", Default: true})
	require.ErrorIs(t, err, ErrCascadeOverrules)
	assert.Contains(t, err.Error(), proj)
	assert.Equal(t, before, readLayer(t, usr))
}

// EditProfile reports only the fields whose value changed: stopping a
// profile that is not the default being the default, or setting the
// description it already has, changes nothing and writes nothing.
func TestEditProfileReportsOnlyChanges(t *testing.T) {
	path := writeLayer(t, "profile:\n  default: ops\n  profiles:\n    ops: {}\n    ada:\n      description: Ada\n")
	before := readLayer(t, path)

	changed, err := EditProfile(path, "ada", func(p *FocusProfile) ([]string, error) {
		p.Default = false
		p.Description = "Ada"
		return []string{ProfileFieldDefault, ProfileFieldDescription}, nil
	})
	require.NoError(t, err)
	assert.Empty(t, changed)
	assert.Equal(t, before, readLayer(t, path))

	changed, err = EditProfile(path, "ada", func(p *FocusProfile) ([]string, error) {
		p.Default = false
		p.Tags = []string{"x"}
		return []string{ProfileFieldDefault, ProfileFieldTags}, nil
	})
	require.NoError(t, err)
	assert.Equal(t, []string{ProfileFieldTags}, changed)
}

// An edit through a cascade of a file the cascade does not load is
// refused (ErrNotInCascade), naming the file, and nothing is written:
// the merged check would not see the edit.
func TestCascadeEditFileOutsideCascade(t *testing.T) {
	cas, _, _, _ := threeFiles(t, "", "profile:\n  profiles:\n    y: {}\n", "")
	other := writeLayer(t, "profile:\n  profiles:\n    y: {}\n")
	before := readLayer(t, other)

	_, err := cas.EditProfile(other, "y", makeDefault(true))
	require.ErrorIs(t, err, ErrNotInCascade)
	assert.Contains(t, err.Error(), other)

	_, err = cas.EditProfile(other, "y", func(p *FocusProfile) ([]string, error) {
		p.Description = "Y"
		return []string{ProfileFieldDescription}, nil
	})
	require.ErrorIs(t, err, ErrNotInCascade)

	err = cas.CreateProfile(other, "w", FocusProfile{Description: "W"})
	require.ErrorIs(t, err, ErrNotInCascade)
	assert.Equal(t, before, readLayer(t, other), "a refused edit writes nothing")
}

// dirNames lists the entries of dir.
func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// The check's copy of the edited file goes next to it, not to the
// system temp directory (unusable here), and is gone after the edit,
// whether it went through or was refused.
func TestCascadeCheckCopyBesideFile(t *testing.T) {
	cas, _, usr, _ := threeFiles(t, "", "profile:\n  profiles:\n    y: {}\n    x: {}\n", "profile:\n  default: x\n")
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))

	_, err := cas.EditProfile(usr, "y", func(p *FocusProfile) ([]string, error) {
		p.Description = "Y"
		return []string{ProfileFieldDescription}, nil
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"dpkms.yaml"}, dirNames(t, filepath.Dir(usr)))

	_, err = cas.EditProfile(usr, "y", makeDefault(true))
	require.ErrorIs(t, err, ErrCascadeOverrules)
	assert.Equal(t, []string{"dpkms.yaml"}, dirNames(t, filepath.Dir(usr)))
}

// A file the edit creates, in a directory that does not exist yet, is
// checked too: a refused create leaves no directory behind, an accepted
// one writes the file.
func TestCascadeCheckNewFileInMissingDir(t *testing.T) {
	cas, _, _, proj := threeFiles(t, "", "", "profile:\n  profiles:\n    z:\n      default: true\n")
	root := filepath.Join(t.TempDir(), "new")
	usr := filepath.Join(root, "sub", "dpkms.yaml")
	cas.opts.UserConfigPath = usr

	err := cas.CreateProfile(usr, "w", FocusProfile{Description: "W", Default: true})
	require.ErrorIs(t, err, ErrCascadeOverrules)
	assert.Contains(t, err.Error(), proj)
	_, err = os.Stat(root)
	assert.True(t, os.IsNotExist(err), "a refused create left %s behind (stat: %v)", root, err)

	require.NoError(t, cas.CreateProfile(usr, "w", FocusProfile{Description: "W"}))
	assert.Equal(t, []string{"dpkms.yaml"}, dirNames(t, filepath.Dir(usr)))
}
