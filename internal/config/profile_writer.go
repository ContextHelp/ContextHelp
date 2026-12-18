package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	kitconfig "hop.top/kit/go/core/config"
)

// ErrReloadRefused is a profile write the running instance refused to
// reload. The config file was put back as it was before the write; the
// error chain also holds the reload's own error.
var ErrReloadRefused = errors.New("the running instance refused the reload; the config file is unchanged")

// ErrConfigNotWritable is a profile write the instance cannot make: it
// has no config file to write (it holds its config fixed), or the
// process may not write the file's directory (another owner, a
// read-only mount). Nothing was written.
var ErrConfigNotWritable = errors.New("the instance cannot write its config file")

// ProfileWriter is the one way a running instance writes its own
// profile definitions: the aps profile subscriber and the served
// profile writes both go through it (ADR-093, "Served profile
// writes"). A write runs under one lock: the caller's precondition, the
// edit of the instance's config file, the reload of the running config,
// and, when the reload is refused, the file put back byte for byte, so
// the file never holds a definition the instance did not accept.
type ProfileWriter struct {
	path    string
	cascade *Cascade
	reload  func() error
	mu      sync.Mutex
}

// NewProfileWriter returns a writer of the config file at path (the
// instance's own top layer) that checks each edit against cascade (nil:
// the file alone) and then calls reload, the running instance's
// Reloadable.Reload. An empty path writes nothing (ErrConfigNotWritable).
func NewProfileWriter(path string, cascade *Cascade, reload func() error) *ProfileWriter {
	return &ProfileWriter{path: path, cascade: cascade, reload: reload}
}

// CascadeOf is the cascade a running instance loaded its config with:
// edits through it are checked against every source opts names.
func CascadeOf(opts kitconfig.Options) *Cascade {
	return &Cascade{opts: opts}
}

// Path is the config file the writer edits; "" for none.
func (w *ProfileWriter) Path() string {
	if w == nil {
		return ""
	}
	return w.path
}

// Write runs one profile write under the writer's lock: check (nil for
// none), which sees the state every earlier write left, then edit on
// the config file with the writer's cascade, then the reload. An error
// from check or edit is returned as is, nothing written (the config
// edit functions write nothing on error). A refused reload restores the
// file and returns an error wrapping ErrReloadRefused and the reload's
// error. A file the process cannot write is ErrConfigNotWritable, found
// before edit runs.
func (w *ProfileWriter) Write(check func() error, edit func(path string, c *Cascade) error) error {
	if w == nil || w.path == "" {
		return ErrConfigNotWritable
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if check != nil {
		if err := check(); err != nil {
			return err
		}
	}
	if err := writable(w.path); err != nil {
		return err
	}
	before, err := snapshotFile(w.path)
	if err != nil {
		return err
	}
	if err := edit(w.path, w.cascade); err != nil {
		if isNotWritable(err) {
			return fmt.Errorf("%w: %w", ErrConfigNotWritable, err)
		}
		return err
	}
	if err := w.reload(); err != nil {
		if rerr := before.restore(w.path); rerr != nil {
			return fmt.Errorf("config: restore %s after a refused reload: %w", w.path, rerr)
		}
		return fmt.Errorf("%w: %w", ErrReloadRefused, err)
	}
	return nil
}

// fileState is a config file as it was before a write: its bytes and
// mode, or its absence.
type fileState struct {
	exists bool
	data   []byte
	mode   fs.FileMode
}

func snapshotFile(path string) (fileState, error) {
	fi, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return fileState{}, nil
	}
	if err != nil {
		return fileState{}, fmt.Errorf("config: read %s: %w", path, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fileState{}, fmt.Errorf("config: read %s: %w", path, err)
	}
	return fileState{exists: true, data: data, mode: fi.Mode().Perm()}, nil
}

// restore puts the file back as s holds it: the same bytes and mode,
// written to a temporary file and renamed over the edited one, or the
// file removed when it did not exist.
func (s fileState) restore(path string) error {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	if !s.exists {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(s.data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr, os.Chmod(name, s.mode)); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

// writable reports ErrConfigNotWritable when the process cannot create
// a file in the directory path is (or would be) written in: a write
// renames a temporary file there. A directory that does not exist yet
// is judged by its nearest existing parent.
func writable(path string) error {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	dir := filepath.Dir(path)
	for {
		if _, err := os.Stat(dir); err == nil {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	probe, err := os.CreateTemp(dir, ".contexthelp-write-probe-*")
	if err != nil {
		if isNotWritable(err) {
			return fmt.Errorf("%w: %w", ErrConfigNotWritable, err)
		}
		return fmt.Errorf("config: check %s is writable: %w", dir, err)
	}
	name := probe.Name()
	_ = probe.Close()
	_ = os.Remove(name)
	return nil
}

// isNotWritable reports a permission refusal or a read-only file
// system.
func isNotWritable(err error) bool {
	return errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EROFS)
}
