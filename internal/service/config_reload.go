package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/pidfile"
)

// ErrNoReloadSignal is what ReloadRequest.Signal returns on a platform
// with no signal that asks a running instance to reload its config.
var ErrNoReloadSignal = errors.New("no reload signal on this platform")

// How a running instance answered a reload request.
const (
	// ReloadApplied: the instance reloaded and serves the file's config.
	ReloadApplied = "applied"
	// ReloadRefused: the instance refused the reload and keeps its
	// config; Reason says why.
	ReloadRefused = "refused"
	// ReloadUnconfirmed: the instance recorded no outcome within the
	// wait; it may still be reloading.
	ReloadUnconfirmed = "unconfirmed"
	// ReloadUnsupported: the instance was started by a build that does
	// not reload its config; it was not signaled.
	ReloadUnsupported = "unsupported"
)

// ReloadRequest names the running instances to reload and how.
type ReloadRequest struct {
	// RunDir holds the instances' pidfiles and reload state.
	RunDir string
	// ConfigPath selects the instances reading this config file.
	ConfigPath string
	// DefaultConfigPath is the file an instance started without -c
	// reads, when that instance is the caller's.
	DefaultConfigPath string
	// Port, when set, selects the instance on that port instead,
	// whatever file it reads.
	Port int
	// UID is the caller's uid. An instance recorded without a config
	// file read its own user's default file: it matches
	// DefaultConfigPath only when its pidfile is owned by UID.
	UID int
	// Signal asks the process pid to reload its config, or returns
	// ErrNoReloadSignal.
	Signal func(pid int) error
	// Wait bounds the wait for each instance to record its outcome.
	Wait time.Duration
}

// InstanceReload is one instance's answer.
type InstanceReload struct {
	PID  int `json:"pid"`
	Port int `json:"port"`
	// State is one of the Reload* states.
	State string `json:"state"`
	// Reason is the config library's reason for a refusal.
	Reason string `json:"reason,omitempty"`
	// Rule is the fixed name of the profile rule a refused candidate
	// broke, as the instance recorded it.
	Rule string `json:"rule,omitempty"`
	// Sections are the config paths the reload changed (applied) or
	// that made it refuse.
	Sections []string `json:"sections,omitempty"`
}

// ProfilesChanged reports whether an applied reload changed the
// instance's profile section.
func (r InstanceReload) ProfilesChanged() bool {
	return events.ReloadOutcome{Applied: r.State == ReloadApplied, Sections: r.Sections}.ProfilesChanged()
}

// Refusal states why a refused reload was refused, as recorded by the
// instance: config paths and fixed sentences, never a value.
func (r InstanceReload) Refusal() string {
	const seeLog = " (see the instance log)"
	switch r.Reason {
	case "immutable_changed":
		return "restart needed: " + strings.Join(r.Sections, ", ") + " changed (only the profile section reloads)"
	case "validation_error":
		if r.Rule != "" {
			return "profile section invalid (" + r.Rule + ")"
		}
		return "the config does not validate" + seeLog
	case "load_error":
		return "the config does not load" + seeLog
	case "finalize_error":
		return "the config does not resolve" + seeLog
	case "aborted":
		return "the reload aborted" + seeLog
	default:
		return r.Reason + seeLog
	}
}

// ReloadReport is the answer of every instance the request selected;
// none is an empty report. NoSignal: the platform cannot ask a running
// instance to reload, so nothing was asked.
type ReloadReport struct {
	Instances []InstanceReload
	NoSignal  bool
}

// ReloadInstances asks every running instance req selects to reload
// its config, through the same reload as SIGHUP, and reads each one's
// recorded outcome. An instance that records no reload state is not
// signaled: it was started by a build where the signal restarts it.
func ReloadInstances(ctx context.Context, req ReloadRequest) (ReloadReport, error) {
	targets, err := reloadTargets(req)
	if err != nil {
		return ReloadReport{}, err
	}
	var rep ReloadReport
	for _, info := range targets {
		res := InstanceReload{PID: info.PID, Port: info.Port}
		before, err := pidfile.ReadReload(req.RunDir, info.Port)
		switch {
		case errors.Is(err, fs.ErrNotExist) || (err == nil && before.PID != info.PID):
			res.State = ReloadUnsupported
			rep.Instances = append(rep.Instances, res)
			continue
		case err != nil:
			return ReloadReport{}, fmt.Errorf("reload pid %d: read its reload state: %w", info.PID, err)
		}
		if err := req.Signal(info.PID); err != nil {
			if errors.Is(err, ErrNoReloadSignal) {
				return ReloadReport{NoSignal: true}, nil
			}
			return ReloadReport{}, fmt.Errorf("reload pid %d: %w", info.PID, err)
		}
		after, ok, err := awaitReload(ctx, req, info, before.Seq)
		if err != nil {
			return ReloadReport{}, err
		}
		switch {
		case !ok:
			res.State = ReloadUnconfirmed
		case after.Outcome == pidfile.ReloadRefused:
			res.State, res.Reason, res.Rule, res.Sections = ReloadRefused, after.Reason, after.Rule, after.Sections
		default:
			res.State, res.Sections = ReloadApplied, after.Sections
		}
		rep.Instances = append(rep.Instances, res)
	}
	return rep, nil
}

// awaitReload polls info's reload state until it records a reload
// after seq, or req.Wait passes (ok false).
func awaitReload(ctx context.Context, req ReloadRequest, info pidfile.Info, seq int64) (pidfile.ReloadState, bool, error) {
	deadline := time.Now().Add(req.Wait)
	for {
		s, err := pidfile.ReadReload(req.RunDir, info.Port)
		if err == nil && s.PID == info.PID && s.Seq > seq {
			return s, true, nil
		}
		if time.Now().After(deadline) {
			return pidfile.ReloadState{}, false, nil
		}
		select {
		case <-ctx.Done():
			return pidfile.ReloadState{}, false, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

// reloadTargets lists the running instances req selects.
func reloadTargets(req ReloadRequest) ([]pidfile.Info, error) {
	all, err := pidfile.Scan(req.RunDir)
	if err != nil {
		return nil, fmt.Errorf("scan instances: %w", err)
	}
	want := absClean(req.ConfigPath)
	var out []pidfile.Info
	for _, info := range all {
		if req.Port != 0 {
			if info.Port == req.Port {
				out = append(out, info)
			}
			continue
		}
		read := info.ConfigPath
		if read == "" {
			// Started without -c: it read its own user's default file.
			if uid, ok := pidfile.Owner(req.RunDir, info.Port); ok && uid != req.UID {
				continue
			}
			read = req.DefaultConfigPath
		}
		if absClean(read) == want {
			out = append(out, info)
		}
	}
	return out, nil
}

// absClean names the file p as the instances compare it: absolute,
// with symlinks resolved, so a file named through a link matches the
// file it points at. A path that does not resolve stays absolute.
func absClean(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	return abs
}
