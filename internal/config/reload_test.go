package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	kitconfig "hop.top/kit/go/core/config"
)

// reloadEvent is one event a Reloadable published.
type reloadEvent struct {
	topic, source string
	payload       any
}

// eventLog collects reload events. Kit publishes them on a goroutine, so
// next waits for one.
type eventLog struct {
	mu  sync.Mutex
	got []reloadEvent
	ch  chan reloadEvent
}

func newEventLog() *eventLog { return &eventLog{ch: make(chan reloadEvent, 16)} }

func (l *eventLog) Publish(_ context.Context, topic, source string, payload any) error {
	e := reloadEvent{topic, source, payload}
	l.mu.Lock()
	l.got = append(l.got, e)
	l.mu.Unlock()
	l.ch <- e
	return nil
}

func (l *eventLog) next(t *testing.T) reloadEvent {
	t.Helper()
	select {
	case e := <-l.ch:
		return e
	case <-time.After(5 * time.Second):
		t.Fatal("no reload event published")
		return reloadEvent{}
	}
}

// writeInstance writes body as the instance config file and returns its
// path. The data dir is pinned in the file so the resolve step needs no
// home directory.
func writeInstance(t *testing.T, dir, body string) string {
	t.Helper()
	path := filepath.Join(dir, "dpkms.yaml")
	require.NoError(t, os.WriteFile(path, []byte("storage:\n  data_dir: "+filepath.Join(dir, "data")+"\n"+body), 0o600))
	return path
}

// newInstanceReloadable builds the Reloadable dpkms serve builds, over
// the file at path, publishing to events.
func newInstanceReloadable(t *testing.T, path string, events *eventLog) *kitconfig.Reloadable[Config] {
	t.Helper()
	opts, err := LoadOptions("dpkms", "", []string{path}, nil)
	require.NoError(t, err)
	r, err := NewReloadable(opts, nil,
		kitconfig.WithReloadPublisher(events),
		kitconfig.WithReloadTopicPrefix("dpkms.config.snapshot"),
		kitconfig.WithReloadSource("dpkms.serve"))
	require.NoError(t, err)
	return r
}

const twoProfiles = `server:
  workers: 2
profile:
  profiles:
    ops:
      description: Ops desk
      tags: [incident]
`

// A profile added to the file reaches the snapshot on Reload, with no
// restart, and the reloaded event names the changed section only.
func TestReloadAppliesProfileChange(t *testing.T) {
	dir := t.TempDir()
	path := writeInstance(t, dir, twoProfiles)
	events := newEventLog()
	r := newInstanceReloadable(t, path, events)
	require.Contains(t, r.Snapshot().Profile.Profiles, "ops")

	writeInstance(t, dir, twoProfiles+"    growth:\n      description: Growth team\n")
	require.NoError(t, r.Reload(r.Options()))

	assert.Contains(t, r.Snapshot().Profile.Profiles, "growth")
	e := events.next(t)
	assert.Equal(t, "dpkms.config.snapshot.reloaded", e.topic)
	assert.Equal(t, "dpkms.serve", e.source)
	p, ok := e.payload.(kitconfig.ReloadedPayload)
	require.True(t, ok, "payload %T", e.payload)
	assert.Equal(t, []string{"profile.profiles"}, p.Changed)
	assert.Empty(t, p.Values, "a reloaded event carries no values")
}

// A namespaced profile name loads at start and reloads like a plain
// one: added, then removed, with no restart.
func TestReloadNamespacedProfile(t *testing.T) {
	dir := t.TempDir()
	path := writeInstance(t, dir, twoProfiles+"    acme:planner:\n      description: Planner\n")
	events := newEventLog()
	r := newInstanceReloadable(t, path, events)
	require.Contains(t, r.Snapshot().Profile.Profiles, "acme:planner")

	writeInstance(t, dir, twoProfiles+"    acme:planner:\n      description: Planner\n    acme:writer:\n      description: Writer\n")
	require.NoError(t, r.Reload(r.Options()))
	assert.Equal(t, "Writer", r.Snapshot().Profile.Profiles["acme:writer"].Description)
	assert.Equal(t, []string{"profile.profiles"}, events.next(t).payload.(kitconfig.ReloadedPayload).Changed)

	writeInstance(t, dir, twoProfiles)
	require.NoError(t, r.Reload(r.Options()))
	assert.NotContains(t, r.Snapshot().Profile.Profiles, "acme:writer")
	assert.NotContains(t, r.Snapshot().Profile.Profiles, "acme:planner")
}

// Reloading an unchanged file is a no-op: the resolve step makes the
// reloaded config equal the start config, so no section changed.
func TestReloadUnchangedFileIsNoOp(t *testing.T) {
	dir := t.TempDir()
	path := writeInstance(t, dir, twoProfiles+"  default: ops\n")
	events := newEventLog()
	r := newInstanceReloadable(t, path, events)

	require.NoError(t, r.Reload(r.Options()))
	p := events.next(t).payload.(kitconfig.ReloadedPayload)
	assert.Empty(t, p.Changed)
}

// A change outside the profile section is refused: restart needed. The
// snapshot is kept and neither the error nor the event carries a value.
func TestReloadRefusesNonProfileChange(t *testing.T) {
	for _, tc := range []struct {
		name, body, path string
	}{
		{"server.workers", strings.Replace(twoProfiles, "workers: 2", "workers: 7", 1), "server.workers"},
		{"storage.data_dir", "", "storage.data_dir"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := writeInstance(t, dir, twoProfiles)
			events := newEventLog()
			r := newInstanceReloadable(t, path, events)
			before := r.Snapshot()

			if tc.body != "" {
				writeInstance(t, dir, tc.body)
			} else {
				other := filepath.Join(dir, "elsewhere")
				require.NoError(t, os.WriteFile(path, []byte("storage:\n  data_dir: "+other+"\n"+twoProfiles), 0o600))
			}
			err := r.Reload(r.Options())

			var imm *kitconfig.ErrImmutableChanged
			require.ErrorAs(t, err, &imm)
			assert.Equal(t, []string{tc.path}, immutableNonDerived(imm.Paths))
			assert.Same(t, before, r.Snapshot(), "a refused reload keeps the snapshot")

			msg := ReloadError(err).Error()
			assert.True(t, strings.HasPrefix(msg, "config reload refused: restart needed: "), msg)
			assert.Contains(t, msg, tc.path)
			assert.NotContains(t, msg, "7", "the new value never appears")
			assert.Contains(t, msg, "only the profile section reloads")
			assertNoValues(t, msg)

			e := events.next(t)
			assert.Equal(t, "dpkms.config.snapshot.reload_failed", e.topic)
			p := e.payload.(kitconfig.ReloadFailedPayload)
			assert.Equal(t, kitconfig.ReloadFailReasonImmutableChanged, p.Reason)
			assert.Contains(t, p.Offending, tc.path)
			assertNoValues(t, p.Error)
		})
	}
}

// immutableNonDerived drops the paths the resolve step derives from the
// data dir, so a data dir move reports the one path the file changed.
func immutableNonDerived(paths []string) []string {
	var out []string
	for _, p := range paths {
		if p == "storage.path" || p == "storage.blob.local.path" {
			continue
		}
		out = append(out, p)
	}
	return out
}

// assertNoValues fails when s carries a value from the test files.
func assertNoValues(t *testing.T, s string) {
	t.Helper()
	for _, v := range []string{"Ops desk", "Growth team", "incident", "elsewhere", "growth", "Bad"} {
		assert.NotContains(t, s, v)
	}
}

// Invalid profiles are refused by the validation hook: the snapshot
// pointer is kept and the failure event names the reason, no value.
func TestReloadRefusesInvalidProfiles(t *testing.T) {
	for _, tc := range []struct {
		name, add, rule string
	}{
		{"two defaults", "      default: true\n    growth:\n      description: Growth team\n      default: true\n", "more than one default"},
		{"invalid name", "    Bad:\n      description: Growth team\n", "invalid profile name"},
		{"empty namespace", "    \":writer\":\n      description: Writer\n", "invalid profile name"},
		{"empty name", "    \"acme:\":\n      description: Writer\n", "invalid profile name"},
		{"two colons", "    acme::writer:\n      description: Writer\n", "invalid profile name"},
		{"three parts", "    a:b:c:\n      description: Writer\n", "invalid profile name"},
		{"other separator", "    acme/writer:\n      description: Writer\n", "invalid profile name"},
		{"invalid namespace", "    Acme:writer:\n      description: Writer\n", "invalid profile name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := writeInstance(t, dir, twoProfiles)
			events := newEventLog()
			r := newInstanceReloadable(t, path, events)
			before := r.Snapshot()

			writeInstance(t, dir, twoProfiles+tc.add)
			err := r.Reload(r.Options())

			var rule *ProfileRuleError
			require.ErrorAs(t, err, &rule)
			assert.Equal(t, tc.rule, rule.Rule)
			assert.Same(t, before, r.Snapshot())
			msg := ReloadError(err).Error()
			assert.Equal(t, "config reload refused: profile section invalid ("+tc.rule+"); the running instance keeps its current config", msg)

			p := events.next(t).payload.(kitconfig.ReloadFailedPayload)
			assert.Equal(t, kitconfig.ReloadFailReasonValidationError, p.Reason)
			assertNoValues(t, p.Error)
		})
	}
}

// A file that no longer parses, or a resolve step that fails, keeps the
// snapshot too.
func TestReloadRefusesUnloadableFile(t *testing.T) {
	t.Run("unparseable", func(t *testing.T) {
		dir := t.TempDir()
		path := writeInstance(t, dir, twoProfiles)
		events := newEventLog()
		r := newInstanceReloadable(t, path, events)
		before := r.Snapshot()

		require.NoError(t, os.WriteFile(path, []byte("profile: [Ops desk\n"), 0o600))
		err := r.Reload(r.Options())
		require.Error(t, err)
		assert.Same(t, before, r.Snapshot())
		assert.Equal(t, "config reload refused: the config does not load; the running instance keeps its current config", ReloadError(err).Error())
		assert.Equal(t, kitconfig.ReloadFailReasonLoadError, events.next(t).payload.(kitconfig.ReloadFailedPayload).Reason)
	})

	t.Run("resolve fails", func(t *testing.T) {
		dir := t.TempDir()
		path := writeInstance(t, dir, twoProfiles)
		events := newEventLog()
		r := newInstanceReloadable(t, path, events)
		before := r.Snapshot()

		// The resolve step fails (as it does when no data dir can be
		// placed): kit reports it as a finalize failure.
		opts := r.Options()
		opts.Finalize = func(any) error { return errors.New("data dir: cannot place Ops desk") }
		err := r.Reload(opts)
		require.Error(t, err)
		assert.Same(t, before, r.Snapshot())
		assert.Equal(t, "config reload refused: the config does not load; the running instance keeps its current config", ReloadError(err).Error())
		p := events.next(t).payload.(kitconfig.ReloadFailedPayload)
		assert.Equal(t, kitconfig.ReloadFailReasonFinalizeError, p.Reason)
		assertNoValues(t, p.Error)
	})
}

// The start load runs the same validation: an instance config the reload
// would refuse does not start either.
func TestNewReloadableValidatesStartConfig(t *testing.T) {
	dir := t.TempDir()
	path := writeInstance(t, dir, "profile:\n  profiles:\n    Bad:\n      description: x\n")
	opts, err := LoadOptions("dpkms", "", []string{path}, nil)
	require.NoError(t, err)
	_, err = NewReloadable(opts, nil)
	var rule *ProfileRuleError
	require.ErrorAs(t, err, &rule)
	assert.Equal(t, "invalid profile name", rule.Rule)
}

// The validator hands the rule each candidate breaks to the caller's
// hook, a fixed name ("" when it breaks none), before the reload
// returns: the hook sees the rule of the refusal Reload reports.
func TestNewReloadableNotesRefusedRule(t *testing.T) {
	dir := t.TempDir()
	path := writeInstance(t, dir, twoProfiles)
	opts, err := LoadOptions("dpkms", "", []string{path}, nil)
	require.NoError(t, err)
	var noted []string
	r, err := NewReloadable(opts, func(rule string) { noted = append(noted, rule) })
	require.NoError(t, err)
	noted = nil // the start candidate passed

	writeInstance(t, dir, twoProfiles+"    Bad:\n      description: x\n")
	require.Error(t, r.Reload(r.Options()))
	writeInstance(t, dir, twoProfiles)
	require.NoError(t, r.Reload(r.Options()))
	assert.Equal(t, []string{ProfileRuleInvalidName, ""}, noted)
}

// The start load through LoadOptions resolves exactly as
// LoadWithOverrides does, so ctxt and every dpkms command read the same
// config as before.
func TestLoadOptionsMatchesLoadWithOverrides(t *testing.T) {
	dir := t.TempDir()
	path := writeInstance(t, dir, strings.Replace(twoProfiles, "workers: 2", "workers: 2\n  port: 9555", 1)+"  default: ops\n")
	want, err := LoadWithOverrides("dpkms", "", []string{path}, map[string]any{"server": map[string]any{"workers": 3}})
	require.NoError(t, err)

	opts, err := LoadOptions("dpkms", "", []string{path}, map[string]any{"server": map[string]any{"workers": 3}})
	require.NoError(t, err)
	r, err := NewReloadable(opts, nil)
	require.NoError(t, err)
	assert.Equal(t, want, r.Snapshot())
	assert.True(t, r.Snapshot().Server.PortSet())
}

// Only the profile section reloads: the mutable set is exactly
// profile.default and profile.profiles, so a stray reload tag on any
// other field (providers, suggest.allow_hosted, ...) fails here.
func TestReloadPartitionGuard(t *testing.T) {
	mutable, immutable, err := kitconfig.Partition(&Config{})
	require.NoError(t, err)
	assert.Equal(t, []string{"profile.default", "profile.profiles"}, mutable)
	assert.Contains(t, immutable, "providers.suggest.allow_hosted")
	assert.Contains(t, immutable, "server.workers")
}

// Reload events never carry values: no field is tagged public.
func TestReloadEventsCarryNoValues(t *testing.T) {
	dir := t.TempDir()
	path := writeInstance(t, dir, twoProfiles)
	events := newEventLog()
	r := newInstanceReloadable(t, path, events)

	writeInstance(t, dir, strings.Replace(twoProfiles, "Ops desk", "Growth team", 1))
	require.NoError(t, r.Reload(r.Options()))
	p := events.next(t).payload.(kitconfig.ReloadedPayload)
	assert.Equal(t, []string{"profile.profiles"}, p.Changed)
	assert.Nil(t, p.Values)
	for _, s := range p.SourcePaths {
		assertNoValues(t, s)
	}
}

// EffectiveDefault is serve's single-profile rule, read from a snapshot
// and never written into it.
func TestProfileConfigEffectiveDefault(t *testing.T) {
	one := map[string]FocusProfile{"ops": {}}
	two := map[string]FocusProfile{"ops": {}, "growth": {}}
	for _, tc := range []struct {
		name string
		pc   ProfileConfig
		want string
	}{
		{"explicit", ProfileConfig{Default: "growth", Profiles: two}, "growth"},
		{"marked default", ProfileConfig{Profiles: map[string]FocusProfile{"ops": {}, "growth": {Default: true}}}, "growth"},
		{"only profile", ProfileConfig{Profiles: one}, "ops"},
		{"several, none chosen", ProfileConfig{Profiles: two}, ""},
		{"none", ProfileConfig{}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := tc.pc.Default
			assert.Equal(t, tc.want, tc.pc.EffectiveDefault())
			assert.Equal(t, before, tc.pc.Default)
		})
	}
}

// ReloadError keeps the cause reachable for the debug log.
func TestReloadErrorUnwraps(t *testing.T) {
	cause := &kitconfig.ErrImmutableChanged{Paths: []string{"server.workers"}}
	err := ReloadError(cause)
	assert.True(t, errors.Is(err, cause))
	assert.Nil(t, ReloadError(nil))
}
