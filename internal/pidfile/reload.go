package pidfile

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ideacrafterslabs/ctxt/internal/safefs"
)

// A running instance that reloads its config keeps the outcome of its
// last reload beside its pidfile, at <port>.reload in the run dir, so a
// command that asks it to reload (dpkms reload, dpkms profile ...) reads
// what happened instead of guessing from what it serves. Serve writes
// the file before its pidfile and removes it after, so an instance whose
// pidfile has no reload state beside it does not reload its config: it
// was started by a build from before config reload.
//
// The state names config section paths and a fixed reason, never a
// value from the file.

// Reload outcomes recorded in ReloadState.Outcome.
const (
	// ReloadWatching: the instance watches for reload requests and has
	// not reloaded yet.
	ReloadWatching = "watching"
	// ReloadApplied: the last reload swapped in the file's config.
	ReloadApplied = "applied"
	// ReloadRefused: the last reload was refused; the instance kept its
	// config.
	ReloadRefused = "refused"
)

// ReloadState is a running instance's last config reload outcome.
type ReloadState struct {
	// PID is the instance's pid, matched against its pidfile entry.
	PID int `json:"pid"`
	// Seq counts reloads since start (0 before the first); a caller
	// reads it before asking for a reload and waits for it to grow.
	Seq int64 `json:"seq"`
	// Outcome is one of the Reload* outcomes.
	Outcome string `json:"outcome"`
	// Reason is the config library's reason for a refusal
	// (immutable_changed, validation_error, load_error, ...).
	Reason string `json:"reason,omitempty"`
	// Rule is the fixed name of the profile rule a validation refusal
	// broke ("invalid profile name", ...), empty for any other outcome.
	Rule string `json:"rule,omitempty"`
	// Sections are the config paths the reload changed (applied) or
	// that made it refuse (refused, immutable_changed).
	Sections []string `json:"sections,omitempty"`
}

func reloadName(port int) string { return fmt.Sprintf("%d.reload", port) }

// WriteReload creates or replaces the reload state for port in dir,
// atomically and readable by its owner only.
func WriteReload(dir string, port int, s ReloadState) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return safefs.ReplaceFile(dir, reloadName(port), bytes.NewReader(data), 0o600)
}

// ReadReload reads the reload state for port in dir. An instance that
// records none reads as fs.ErrNotExist.
func ReadReload(dir string, port int) (ReloadState, error) {
	data, err := os.ReadFile(filepath.Join(dir, reloadName(port))) // #nosec G304 -- a state file in the run dir
	if err != nil {
		return ReloadState{}, err
	}
	var s ReloadState
	if err := json.Unmarshal(data, &s); err != nil {
		return ReloadState{}, fmt.Errorf("reload state %s: %w", reloadName(port), err)
	}
	return s, nil
}

// RemoveReload deletes the reload state for port in dir.
func RemoveReload(dir string, port int) error {
	return os.Remove(filepath.Join(dir, reloadName(port)))
}
