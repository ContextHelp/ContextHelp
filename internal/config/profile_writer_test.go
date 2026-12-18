package config

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const writerBase = "# instance\nprofile:\n    profiles:\n        ops:\n            description: Ops\n            rerank_boosts:\n                person: 1.5\n"

// An edit the reload accepts stays written, and the reload runs after
// the edit, under the writer's lock.
func TestProfileWriterAppliesEdit(t *testing.T) {
	path := writeLayer(t, writerBase)
	var reloads int
	w := NewProfileWriter(path, nil, func() error {
		reloads++
		assert.Contains(t, readLayer(t, path), "growth", "the reload sees the edit")
		return nil
	})
	require.NoError(t, w.Write(nil, func(p string, c *Cascade) error {
		return c.CreateProfile(p, "growth", PlaceholderProfile("growth"))
	}))
	assert.Equal(t, 1, reloads)
	assert.Contains(t, readLayer(t, path), "growth:")
}

// A reload the instance refuses puts the file back byte for byte, its
// mode included, and the error says the reload was refused.
func TestProfileWriterRestoresFileOnRefusedReload(t *testing.T) {
	path := writeLayer(t, writerBase)
	require.NoError(t, os.Chmod(path, 0o640))
	refused := errors.New("validation: two defaults")
	w := NewProfileWriter(path, nil, func() error { return refused })

	err := w.Write(nil, func(p string, c *Cascade) error {
		return c.CreateProfile(p, "growth", PlaceholderProfile("growth"))
	})
	require.ErrorIs(t, err, ErrReloadRefused)
	require.ErrorIs(t, err, refused, "the instance's reason stays in the chain")
	assert.Equal(t, writerBase, readLayer(t, path), "file restored byte for byte")
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(path)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o640), fi.Mode().Perm(), "mode restored")
	}
}

// A file the edit created is removed again when the reload is refused.
func TestProfileWriterRemovesCreatedFileOnRefusedReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dpkms.yaml")
	w := NewProfileWriter(path, nil, func() error { return ErrConfigFixed })
	err := w.Write(nil, func(p string, c *Cascade) error {
		return c.CreateProfile(p, "growth", PlaceholderProfile("growth"))
	})
	require.ErrorIs(t, err, ErrReloadRefused)
	_, statErr := os.Stat(path)
	assert.ErrorIs(t, statErr, os.ErrNotExist)
}

// A failed precondition or edit writes nothing and asks no reload.
func TestProfileWriterCheckAndEditErrorsWriteNothing(t *testing.T) {
	path := writeLayer(t, writerBase)
	w := NewProfileWriter(path, nil, func() error {
		t.Error("no reload after a refused write")
		return nil
	})
	stale := errors.New("stale")
	err := w.Write(func() error { return stale }, func(string, *Cascade) error {
		t.Error("the edit ran after a failed check")
		return nil
	})
	require.ErrorIs(t, err, stale)
	err = w.Write(nil, func(p string, c *Cascade) error {
		return c.CreateProfile(p, "ops", PlaceholderProfile("ops"))
	})
	require.ErrorIs(t, err, ErrProfileExists)
	assert.Equal(t, writerBase, readLayer(t, path))
}

// A config directory the process cannot write is refused before the
// edit runs, with the file unchanged.
func TestProfileWriterUnwritableConfig(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs POSIX permissions enforced on the test user")
	}
	path := writeLayer(t, writerBase)
	dir := filepath.Dir(path)
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	w := NewProfileWriter(path, nil, func() error {
		t.Error("no reload when nothing can be written")
		return nil
	})
	err := w.Write(nil, func(string, *Cascade) error {
		t.Error("the edit ran on an unwritable config")
		return nil
	})
	require.ErrorIs(t, err, ErrConfigNotWritable)
	assert.Equal(t, writerBase, readLayer(t, path))
}

// A writer with no file (an instance holding its config fixed, or a
// test stack) writes nothing.
func TestProfileWriterWithoutPath(t *testing.T) {
	var nilWriter *ProfileWriter
	for _, w := range []*ProfileWriter{nilWriter, NewProfileWriter("", nil, func() error { return nil })} {
		err := w.Write(nil, func(string, *Cascade) error {
			t.Error("the edit ran without a file")
			return nil
		})
		require.ErrorIs(t, err, ErrConfigNotWritable)
	}
}

// Two writes never interleave: the second's check runs only once the
// first has reloaded.
func TestProfileWriterSerializesWrites(t *testing.T) {
	path := writeLayer(t, writerBase)
	var inside atomic.Int32
	w := NewProfileWriter(path, nil, func() error {
		time.Sleep(5 * time.Millisecond)
		return nil
	})
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := w.Write(func() error {
				if inside.Add(1) != 1 {
					t.Error("two writes inside the lock")
				}
				return nil
			}, func(p string, _ *Cascade) error {
				defer inside.Add(-1)
				return EditLayer(p, func(l *Layer) error {
					return l.Set(i, "profile", "profiles", "ops", "schema", "version")
				})
			})
			assert.NoError(t, err)
		}()
	}
	wg.Wait()
}
