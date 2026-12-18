package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// profileWriteRig is a service over a reloadable instance config file,
// with the profile writer the stack builds.
type profileWriteRig struct {
	svc  *Service
	path string
	r    interface{ Snapshot() *config.Config }
}

const writeRigBody = `profile:
  profiles:
    ops:
      description: Ops
      tags: [incidents]
      rerank_boosts:
        person: 1.5
      search_strategy:
        mode: hybrid
    home:
      description: Home
`

func newProfileWriteRig(t *testing.T, body string) *profileWriteRig {
	t.Helper()
	path := filepath.Join(t.TempDir(), "dpkms.yaml")
	body = "storage:\n  data_dir: " + filepath.Join(filepath.Dir(path), "data") + "\n" + body
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	opts, err := config.LoadOptions("dpkms", "", []string{path}, nil)
	require.NoError(t, err)
	r, err := config.NewReloadable(opts, nil)
	require.NoError(t, err)
	svc := newTestService(t)
	WithConfigSnapshot(r.Snapshot)(svc)
	WithProfileWriter(config.NewProfileWriter(path, config.CascadeOf(opts), func() error { return r.Reload(r.Options()) }))(svc)
	return &profileWriteRig{svc: svc, path: path, r: r}
}

func (rig *profileWriteRig) file(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(rig.path)
	require.NoError(t, err)
	return string(raw)
}

func (rig *profileWriteRig) row(t *testing.T, slug string) Profile {
	t.Helper()
	all, err := rig.svc.Profiles(context.Background())
	require.NoError(t, err)
	for _, p := range all {
		if p.Slug == slug {
			return p
		}
	}
	t.Fatalf("no profile %q served", slug)
	return Profile{}
}

// Every served row carries its version: a content hash of the row,
// stable across reads, changed by any change to the row.
func TestProfileRowsCarryVersion(t *testing.T) {
	rig := newProfileWriteRig(t, writeRigBody)
	ops := rig.row(t, "ops")
	require.Len(t, ops.ETag, 32)
	assert.Equal(t, ops.ETag, rig.row(t, "ops").ETag)
	assert.NotEqual(t, ops.ETag, rig.row(t, "home").ETag)

	_, err := rig.svc.UpdateProfile(context.Background(), "ops", ProfilePatch{Description: ptr("Operations")}, "")
	require.NoError(t, err)
	assert.NotEqual(t, ops.ETag, rig.row(t, "ops").ETag)
}

// Create writes the profile to the instance's file, reloads, and
// answers the served row; the default moves to it.
func TestCreateProfileServed(t *testing.T) {
	rig := newProfileWriteRig(t, writeRigBody)
	got, err := rig.svc.CreateProfile(context.Background(), ProfileInput{
		Name: "acme:writer", Description: ptr("  Writing  "), Tags: []string{"#drafts", "Drafts", "long-form"}, Default: true,
	})
	require.NoError(t, err)
	assert.Equal(t, "acme:writer", got.Slug)
	assert.Equal(t, "Writing", got.Description)
	assert.Equal(t, []string{"drafts", "long form"}, got.Tags)
	assert.True(t, got.Default)
	assert.Equal(t, got.ETag, rig.row(t, "acme:writer").ETag)
	assert.Contains(t, rig.r.Snapshot().Profile.Profiles, "acme:writer")
	assert.Contains(t, rig.file(t), "default: acme:writer")

	got, err = rig.svc.CreateProfile(context.Background(), ProfileInput{Name: "plain"})
	require.NoError(t, err)
	assert.Equal(t, "Profile for plain", got.Description, "no description: the placeholder")
}

// Create refuses an existing name, a name breaking the rule and a field
// the rules refuse, writing nothing.
func TestCreateProfileRefusals(t *testing.T) {
	rig := newProfileWriteRig(t, writeRigBody)
	before := rig.file(t)
	for name, tc := range map[string]struct {
		in   ProfileInput
		want error
	}{
		"exists":           {ProfileInput{Name: "ops"}, ErrProfileExists},
		"name rule":        {ProfileInput{Name: "Bad Name"}, ErrInvalidProfile},
		"empty name":       {ProfileInput{Name: ""}, ErrInvalidProfile},
		"control in desc":  {ProfileInput{Name: "x", Description: ptr("a\nb")}, ErrInvalidProfile},
		"bidi in tag":      {ProfileInput{Name: "x", Tags: []string{"a\u202eb"}}, ErrInvalidProfile},
		"two tags in one":  {ProfileInput{Name: "x", Tags: []string{"a b"}}, ErrInvalidProfile},
		"blank tag":        {ProfileInput{Name: "x", Tags: []string{""}}, ErrInvalidProfile},
		"over the tag cap": {ProfileInput{Name: "x", Tags: []string{strings.Repeat("t", 300)}}, ErrInvalidProfile},
	} {
		_, err := rig.svc.CreateProfile(context.Background(), tc.in)
		assert.ErrorIs(t, err, tc.want, name)
	}
	assert.Equal(t, before, rig.file(t))
}

// A patch changes only the fields it names; boosts, search strategy and
// every other key of the entry stay as written.
func TestUpdateProfileChangesOnlyNamedFields(t *testing.T) {
	rig := newProfileWriteRig(t, writeRigBody)
	ops := rig.row(t, "ops")
	got, err := rig.svc.UpdateProfile(context.Background(), "ops", ProfilePatch{Tags: &[]string{"pager", "incidents"}}, ops.ETag)
	require.NoError(t, err)
	assert.Equal(t, []string{"pager", "incidents"}, got.Tags)
	assert.Equal(t, "Ops", got.Description)
	assert.Equal(t, map[string]float64{"person": 1.5}, got.RerankBoosts)
	assert.Equal(t, "hybrid", got.SearchStrategy.Mode)

	got, err = rig.svc.UpdateProfile(context.Background(), "ops", ProfilePatch{Default: ptr(true)}, "")
	require.NoError(t, err)
	assert.True(t, got.Default)
	assert.False(t, rig.row(t, "home").Default)

	got, err = rig.svc.UpdateProfile(context.Background(), "ops", ProfilePatch{Description: ptr(""), Tags: &[]string{}}, "")
	require.NoError(t, err)
	assert.Empty(t, got.Description)
	assert.Empty(t, got.Tags)
	assert.Contains(t, rig.file(t), "person: 1.5")
}

// A patch carrying an older version writes nothing and names the
// current one; so does a patch of an absent profile or no field.
func TestUpdateProfileRefusals(t *testing.T) {
	rig := newProfileWriteRig(t, writeRigBody)
	before := rig.file(t)
	current := rig.row(t, "ops").ETag

	_, err := rig.svc.UpdateProfile(context.Background(), "ops", ProfilePatch{Description: ptr("x")}, "0123456789abcdef0123456789abcdef")
	var changed *ProfileChangedError
	require.ErrorAs(t, err, &changed)
	assert.Equal(t, current, changed.Current)

	_, err = rig.svc.UpdateProfile(context.Background(), "nope", ProfilePatch{Description: ptr("x")}, "")
	assert.ErrorIs(t, err, ErrProfileNotFound)
	_, err = rig.svc.UpdateProfile(context.Background(), "ops", ProfilePatch{}, "")
	assert.ErrorIs(t, err, ErrInvalidProfile)
	_, err = rig.svc.UpdateProfile(context.Background(), "ops", ProfilePatch{Description: ptr("a\x00")}, "")
	assert.ErrorIs(t, err, ErrInvalidProfile)
	assert.Equal(t, before, rig.file(t))
}

// Two edits made from the same read: one applies, the other is refused
// with the version the first left.
func TestConcurrentProfileEditsOneWins(t *testing.T) {
	rig := newProfileWriteRig(t, writeRigBody)
	read := rig.row(t, "ops").ETag
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = rig.svc.UpdateProfile(context.Background(), "ops", ProfilePatch{Description: ptr([]string{"one", "two"}[i])}, read)
		}()
	}
	wg.Wait()
	var changed *ProfileChangedError
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
			continue
		}
		require.ErrorAs(t, err, &changed)
	}
	assert.Equal(t, 1, ok, "exactly one edit applies: %v", errs)
	assert.Equal(t, rig.row(t, "ops").ETag, changed.Current)
}

// Delete holds a confirm step: without a version it deletes nothing and
// answers the current one as the confirm token; with an older version
// it is refused; with the token it deletes.
func TestDeleteProfileConfirmStep(t *testing.T) {
	rig := newProfileWriteRig(t, writeRigBody)
	before := rig.file(t)

	err := rig.svc.DeleteProfile(context.Background(), "home", "")
	var confirm *ConfirmRequiredError
	require.ErrorAs(t, err, &confirm)
	assert.Equal(t, rig.row(t, "home").ETag, confirm.Token)
	assert.Equal(t, before, rig.file(t), "the first call deletes nothing")

	var changed *ProfileChangedError
	require.ErrorAs(t, rig.svc.DeleteProfile(context.Background(), "home", "0123456789abcdef0123456789abcdef"), &changed)
	assert.Equal(t, before, rig.file(t))

	require.NoError(t, rig.svc.DeleteProfile(context.Background(), "home", confirm.Token))
	assert.NotContains(t, rig.r.Snapshot().Profile.Profiles, "home")
	assert.NotContains(t, rig.file(t), "home")
	assert.ErrorIs(t, rig.svc.DeleteProfile(context.Background(), "home", confirm.Token), ErrProfileNotFound)
}

// A profile another config layer defines is not this instance's to
// write; a reload the instance refuses restores the file and says so.
func TestProfileWriteLayerAndReload(t *testing.T) {
	dir := t.TempDir()
	other := filepath.Join(dir, "base.yaml")
	require.NoError(t, os.WriteFile(other, []byte("profile:\n  profiles:\n    shared:\n      description: Shared\n"), 0o600))
	path := filepath.Join(dir, "dpkms.yaml")
	require.NoError(t, os.WriteFile(path, []byte("storage:\n  data_dir: "+filepath.Join(dir, "data")+"\nprofile:\n  profiles:\n    mine:\n      description: Mine\n"), 0o600))
	opts, err := config.LoadOptions("dpkms", "", []string{other, path}, nil)
	require.NoError(t, err)
	r, err := config.NewReloadable(opts, nil)
	require.NoError(t, err)
	svc := newTestService(t)
	WithConfigSnapshot(r.Snapshot)(svc)
	refuse := false
	WithProfileWriter(config.NewProfileWriter(path, config.CascadeOf(opts), func() error {
		if refuse {
			return errors.New("refused")
		}
		return r.Reload(r.Options())
	}))(svc)

	_, err = svc.UpdateProfile(context.Background(), "shared", ProfilePatch{Description: ptr("x")}, "")
	assert.ErrorIs(t, err, ErrProfileNotInLayer)
	assert.ErrorIs(t, svc.DeleteProfile(context.Background(), "shared", etagOf(t, svc, "shared")), ErrProfileNotInLayer)

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	refuse = true
	_, err = svc.UpdateProfile(context.Background(), "mine", ProfilePatch{Description: ptr("changed")}, "")
	assert.ErrorIs(t, err, ErrProfileReloadRefused)
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, raw, after, "file restored byte for byte")
}

func etagOf(t *testing.T, svc *Service, slug string) string {
	t.Helper()
	all, err := svc.Profiles(context.Background())
	require.NoError(t, err)
	for _, p := range all {
		if p.Slug == slug {
			return p.ETag
		}
	}
	t.Fatalf("no profile %q", slug)
	return ""
}

// An instance that cannot write its config refuses every profile write.
func TestProfileWriteWithoutWriter(t *testing.T) {
	svc := newTestService(t)
	_, err := svc.CreateProfile(context.Background(), ProfileInput{Name: "x"})
	assert.ErrorIs(t, err, ErrProfileConfigNotWritable)
	WithProfileWriter(config.NewProfileWriter("", nil, nil))(svc)
	_, err = svc.CreateProfile(context.Background(), ProfileInput{Name: "x"})
	assert.ErrorIs(t, err, ErrProfileConfigNotWritable)
}
