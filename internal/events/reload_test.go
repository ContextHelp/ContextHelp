package events

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	kitconfig "hop.top/kit/go/core/config"
	"hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// syncBuffer is a log sink safe for the bus's handler goroutines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// reloadRig is an instance config file, a bus, and a Reloadable over the
// file publishing its events on the bus, as dpkms serve wires them.
type reloadRig struct {
	dir, path string
	bus       bus.Bus
	r         *kitconfig.Reloadable[config.Config]
	logs      *syncBuffer
	events    chan bus.Event
}

func newReloadRig(t *testing.T, profiles string) *reloadRig {
	t.Helper()
	rig := &reloadRig{dir: t.TempDir(), bus: bus.New(), logs: &syncBuffer{}, events: make(chan bus.Event, 32)}
	t.Cleanup(func() { _ = rig.bus.Close(context.Background()) })
	rig.path = filepath.Join(rig.dir, "dpkms.yaml")
	rig.write(t, profiles)
	opts, err := config.LoadOptions("dpkms", "", []string{rig.path}, nil)
	require.NoError(t, err)
	rig.r, err = NewReloadable(opts, rig.bus)
	require.NoError(t, err)
	return rig
}

// watch subscribes the rig to the reload events. The bus runs sync
// handlers in subscription order, so once next returns an event every
// handler subscribed before watch has handled it.
func (rig *reloadRig) watch() {
	rig.bus.Subscribe(string(TopicDpkmsConfigReloadAll), func(_ context.Context, e bus.Event) error {
		rig.events <- e
		return nil
	})
}

// write replaces the profile section of the instance file.
func (rig *reloadRig) write(t *testing.T, profiles string) {
	t.Helper()
	body := "storage:\n  data_dir: " + filepath.Join(rig.dir, "data") + "\nserver:\n  workers: 2\n" + profiles
	require.NoError(t, os.WriteFile(rig.path, []byte(body), 0o600))
}

func (rig *reloadRig) reload() error { return rig.r.Reload(rig.r.Options()) }

func (rig *reloadRig) logger() *slog.Logger {
	return slog.New(slog.NewTextHandler(rig.logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

// next waits for the next reload event on the bus.
func (rig *reloadRig) next(t *testing.T) bus.Event {
	t.Helper()
	select {
	case e := <-rig.events:
		return e
	case <-time.After(5 * time.Second):
		t.Fatal("no reload event on the bus")
		return bus.Event{}
	}
}

const opsProfile = "profile:\n  profiles:\n    ops:\n      description: Ops desk\n      tags: [incident]\n"

// secretWords are values and slugs from the test files: none may appear
// in a log line above debug.
var secretWords = []string{"Ops desk", "Growth team", "incident", "growth", "Bad", "ada", "Ada", "orphan"}

func assertNoSecrets(t *testing.T, logs string) {
	t.Helper()
	for _, w := range secretWords {
		assert.NotContains(t, logs, w)
	}
}

// The reload logger writes one line per outcome: the changed sections,
// "no changes", or the refusal reason and sections. Never a value or a
// profile slug.
func TestReloadLogNamesSectionsOnly(t *testing.T) {
	rig := newReloadRig(t, opsProfile)
	unsub := LogReloads(rig.bus, rig.logger())
	defer unsub()
	rig.watch()
	wait := func() { t.Helper(); rig.next(t) }

	rig.write(t, opsProfile+"    growth:\n      description: Growth team\n")
	require.NoError(t, rig.reload())
	wait()
	assert.Contains(t, rig.logs.String(), `msg="config reloaded" sections_changed=profile.profiles`)

	require.NoError(t, rig.reload())
	wait()
	assert.Contains(t, rig.logs.String(), `msg="config reloaded" sections_changed="no changes"`)

	rig.write(t, opsProfile+"    Bad:\n      description: Growth team\n")
	require.Error(t, rig.reload())
	wait()
	assert.Contains(t, rig.logs.String(), `level=WARN msg="config reload refused" reason=validation_error rule="invalid profile name"`)

	body := "storage:\n  data_dir: " + filepath.Join(rig.dir, "data") + "\nserver:\n  workers: 7\n" + opsProfile
	require.NoError(t, os.WriteFile(rig.path, []byte(body), 0o600))
	require.Error(t, rig.reload())
	wait()
	assert.Contains(t, rig.logs.String(), `level=WARN msg="config reload refused" reason=immutable_changed sections=server.workers`)
	assert.NotContains(t, rig.logs.String(), "workers: 7")

	assertNoSecrets(t, rig.logs.String())
}

// countingCache counts how often the invalidator dropped it.
type countingCache struct{ drops atomic.Int32 }

func (c *countingCache) drop() { c.drops.Add(1) }

// A registered cache is dropped exactly once per applied profile change,
// after the reloaded event; never on a no-op reload or a refused one.
func TestProfileCachesDropOnReloadEvent(t *testing.T) {
	rig := newReloadRig(t, opsProfile)
	caches := NewProfileCaches()
	cache := &countingCache{}
	caches.Register(cache.drop)
	unsub := caches.Subscribe(rig.bus)
	defer unsub()
	rig.watch()
	settle := func() { t.Helper(); rig.next(t) }

	require.NoError(t, rig.reload()) // no-op
	settle()
	assert.Zero(t, cache.drops.Load(), "a no-op reload drops nothing")

	rig.write(t, opsProfile+"    growth:\n      description: Growth team\n")
	require.NoError(t, rig.reload())
	settle()
	assert.Equal(t, int32(1), cache.drops.Load(), "an applied profile change drops once")

	for _, bad := range []string{
		opsProfile + "    Bad:\n      description: x\n", // validation
		"profile: [unparsed\n",                          // load
	} {
		rig.write(t, bad)
		require.Error(t, rig.reload())
		settle()
	}
	body := "storage:\n  data_dir: " + filepath.Join(rig.dir, "data") + "\nserver:\n  workers: 9\n" + opsProfile
	require.NoError(t, os.WriteFile(rig.path, []byte(body), 0o600))
	require.Error(t, rig.reload()) // immutable change
	settle()
	assert.Equal(t, int32(1), cache.drops.Load(), "a refused reload drops nothing")
}

// The reload events go to the bus the Reloadable was given, under the
// dpkms topics and source, and carry no value.
func TestReloadEventsOnTheGivenBus(t *testing.T) {
	rig := newReloadRig(t, opsProfile)
	other := bus.New()
	t.Cleanup(func() { _ = other.Close(context.Background()) })
	var leaked atomic.Int32
	other.Subscribe("#", func(context.Context, bus.Event) error { leaked.Add(1); return nil })
	rig.watch()

	rig.write(t, opsProfile+"    growth:\n      description: Growth team\n")
	require.NoError(t, rig.reload())
	e := rig.next(t)
	assert.Equal(t, TopicDpkmsConfigReloaded, e.Topic)
	assert.Equal(t, ReloadSource, e.Source)
	p, ok := e.Payload.(kitconfig.ReloadedPayload)
	require.True(t, ok, "payload %T", e.Payload)
	assert.Equal(t, []string{"profile.profiles"}, p.Changed)
	assert.Nil(t, p.Values)
	assert.Zero(t, leaked.Load(), "no other bus sees a reload event")
}

// A candidate the profile rules refuse is published with the rule's
// fixed name beside the kit's reason, and nothing from the file; the
// next refusal for another reason carries no stale rule.
func TestReloadRefusalEventNamesRule(t *testing.T) {
	rig := newReloadRig(t, opsProfile)
	rig.watch()

	rig.write(t, opsProfile+"    growth:\n      description: Growth team\n      default: true\n    ada:\n      description: Ada\n      default: true\n")
	require.Error(t, rig.reload())
	e := rig.next(t)
	assert.Equal(t, TopicDpkmsConfigReloadFailed, e.Topic)
	p, ok := e.Payload.(ReloadRefusedPayload)
	require.True(t, ok, "payload %T", e.Payload)
	assert.Equal(t, kitconfig.ReloadFailReasonValidationError, p.Reason)
	assert.Equal(t, config.ProfileRuleSeveralDefaults, p.Rule)
	raw, err := json.Marshal(p)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"rule":"more than one default"`)
	assertNoSecrets(t, string(raw))

	body := "storage:\n  data_dir: " + filepath.Join(rig.dir, "data") + "\nserver:\n  workers: 7\n" + opsProfile
	require.NoError(t, os.WriteFile(rig.path, []byte(body), 0o600))
	require.Error(t, rig.reload())
	e = rig.next(t)
	_, ok = e.Payload.(kitconfig.ReloadFailedPayload)
	assert.True(t, ok, "an immutable change carries no rule: payload %T", e.Payload)
}

// OnReload hands each reload outcome to its func in order, stated
// without values: applied with the changed sections, or refused with
// the kit's reason and, for a change outside the profile section, the
// offending paths.
func TestOnReloadOutcomes(t *testing.T) {
	rig := newReloadRig(t, opsProfile)
	var got []ReloadOutcome
	unsub := OnReload(rig.bus, func(o ReloadOutcome) { got = append(got, o) })
	defer unsub()
	rig.watch()

	rig.write(t, opsProfile+"    growth:\n      description: Growth team\n")
	require.NoError(t, rig.reload())
	rig.next(t)
	require.NoError(t, rig.reload())
	rig.next(t)
	rig.write(t, opsProfile+"    Bad:\n      description: x\n")
	require.Error(t, rig.reload())
	rig.next(t)
	body := "storage:\n  data_dir: " + filepath.Join(rig.dir, "data") + "\nserver:\n  workers: 7\n" + opsProfile
	require.NoError(t, os.WriteFile(rig.path, []byte(body), 0o600))
	require.Error(t, rig.reload())
	rig.next(t)

	want := []ReloadOutcome{
		{Applied: true, Sections: []string{"profile.profiles"}},
		{Applied: true},
		{Reason: "validation_error", Rule: config.ProfileRuleInvalidName},
		{Reason: "immutable_changed", Sections: []string{"server.workers"}},
	}
	assert.Equal(t, want, got)
	for _, o := range got {
		assert.False(t, o.ProfilesChanged() && !o.Applied, "a refused reload changes no profile")
	}
	assert.True(t, got[0].ProfilesChanged())
	assert.False(t, got[1].ProfilesChanged())
}
