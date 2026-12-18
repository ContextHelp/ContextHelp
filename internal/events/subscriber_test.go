package events

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	kitconfig "hop.top/kit/go/core/config"
	"hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

func newTestEvent(topic string, payload ProfilePayload) bus.Event {
	return bus.NewEvent(bus.Topic(topic), "test", payload)
}

// subscriberRig is a reload rig plus the subscriber dpkms serve wires:
// it edits the rig's instance file and reloads the rig's Reloadable.
type subscriberRig struct {
	*reloadRig
	sub     *Subscriber
	reloads atomic.Int32
}

func newSubscriberRig(t *testing.T, profiles string) *subscriberRig {
	t.Helper()
	rig := &subscriberRig{reloadRig: newReloadRig(t, profiles)}
	log := slog.New(slog.NewTextHandler(rig.logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	rig.sub = NewSubscriber(config.NewProfileWriter(rig.path, nil, func() error {
		rig.reloads.Add(1)
		return rig.reload()
	}), log)
	rig.watch()
	return rig
}

func (rig *subscriberRig) handle(t *testing.T, topic string, p ProfilePayload) {
	t.Helper()
	e := newTestEvent(topic, p)
	switch topic {
	case "aps.profile.created":
		rig.sub.onProfileCreated(context.Background(), e)
	case "aps.profile.updated":
		rig.sub.onProfileUpdated(context.Background(), e)
	case "aps.profile.deleted":
		rig.sub.onProfileDeleted(context.Background(), e)
	}
}

func (rig *subscriberRig) file(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(rig.path)
	require.NoError(t, err)
	return string(raw)
}

// expectReloaded waits for the one reloaded event the handler's reload
// published, naming the profile definitions.
func (rig *subscriberRig) expectReloaded(t *testing.T) {
	t.Helper()
	e := rig.next(t)
	require.Equal(t, TopicDpkmsConfigReloaded, e.Topic)
	assert.Equal(t, []string{"profile.profiles"}, e.Payload.(kitconfig.ReloadedPayload).Changed)
}

// expectNoReload asserts the handler neither reloaded nor published.
func (rig *subscriberRig) expectNoReload(t *testing.T) {
	t.Helper()
	assert.Zero(t, rig.reloads.Load(), "no reload")
	select {
	case e := <-rig.events:
		t.Errorf("unexpected reload event %s", e.Topic)
	case <-time.After(50 * time.Millisecond):
	}
}

// A created event writes the full definition to the instance file and
// reloads: the snapshot serves it at once.
func TestOnProfileCreated(t *testing.T) {
	rig := newSubscriberRig(t, opsProfile)
	rig.handle(t, "aps.profile.created", ProfilePayload{ID: "ada", Name: "Ada", Department: "eng"})

	rig.expectReloaded(t)
	fp, ok := rig.r.Snapshot().Profile.Profiles["ada"]
	require.True(t, ok, "profile not served")
	assert.ElementsMatch(t, []string{"agent:ada", "dept:eng", "pool:company", "pool:product-eng", "pool:incidents", "pool:compliance"}, fp.Tags)
	assert.InDelta(t, 0.15, fp.RerankBoosts["pool:product-eng"], 1e-9)
	assert.Equal(t, "Ada — eng", fp.Description)
	assert.Contains(t, rig.file(t), "ada:")
	assert.Contains(t, rig.r.Snapshot().Profile.Profiles, "ops", "other profiles stay")
	assertNoSecrets(t, rig.logs.String())
}

// A created event for a profile the file already defines changes
// nothing.
func TestOnProfileCreated_Duplicate(t *testing.T) {
	rig := newSubscriberRig(t, opsProfile)
	before := rig.file(t)
	rig.handle(t, "aps.profile.created", ProfilePayload{ID: "ops", Name: "Other", Department: "eng"})
	rig.expectNoReload(t)
	assert.Equal(t, before, rig.file(t))
}

// An unknown department or an invalid name provisions nothing.
func TestOnProfileCreated_Refused(t *testing.T) {
	rig := newSubscriberRig(t, opsProfile)
	before := rig.file(t)
	rig.handle(t, "aps.profile.created", ProfilePayload{ID: "ada", Name: "Ada", Department: "orphan"})
	for _, id := range []string{"a.b", "Ada", "has space"} {
		rig.handle(t, "aps.profile.created", ProfilePayload{ID: id, Name: "X", Department: "eng"})
	}
	rig.expectNoReload(t)
	assert.Equal(t, before, rig.file(t))
	assertNoSecrets(t, rig.logs.String())
}

// A namespaced id provisions, updates and removes a profile under its
// full name, like a plain one.
func TestOnProfileNamespacedID(t *testing.T) {
	rig := newSubscriberRig(t, opsProfile)
	rig.handle(t, "aps.profile.created", ProfilePayload{ID: "acme:writer", Name: "Writer", Department: "eng"})
	rig.expectReloaded(t)
	fp, ok := rig.r.Snapshot().Profile.Profiles["acme:writer"]
	require.True(t, ok, "profile not served:\n%s", rig.file(t))
	assert.Contains(t, fp.Tags, "agent:acme:writer")

	rig.handle(t, "aps.profile.updated", ProfilePayload{ID: "acme:writer", Name: "Writer", Department: "legal"})
	rig.expectReloaded(t)
	assert.Equal(t, "Writer — legal", rig.r.Snapshot().Profile.Profiles["acme:writer"].Description)

	rig.handle(t, "aps.profile.deleted", ProfilePayload{ID: "acme:writer"})
	rig.expectReloaded(t)
	assert.NotContains(t, rig.r.Snapshot().Profile.Profiles, "acme:writer")
	assert.Contains(t, rig.r.Snapshot().Profile.Profiles, "ops")
}

// A created or updated event whose id is not a profile name writes
// nothing and logs the rule it broke.
func TestOnProfileMalformedNamespacedID(t *testing.T) {
	rig := newSubscriberRig(t, opsProfile)
	before := rig.file(t)
	for _, id := range []string{":writer", "acme:", ":", "acme::writer", "a:b:c", "acme/writer", "Acme:writer", "acme:wri.ter"} {
		for _, topic := range []string{"aps.profile.created", "aps.profile.updated"} {
			const refused = `outcome="invalid profile name"`
			n := strings.Count(rig.logs.String(), refused)
			rig.handle(t, topic, ProfilePayload{ID: id, Name: "X", Department: "eng"})
			assert.Equal(t, n+1, strings.Count(rig.logs.String(), refused), "%s %q:\n%s", topic, id, rig.logs.String())
		}
	}
	rig.expectNoReload(t)
	assert.Equal(t, before, rig.file(t))
}

// An updated event replaces an existing definition whole; the served
// definition changes after the handler returns, with one reloaded
// event.
func TestOnProfileUpdated(t *testing.T) {
	rig := newSubscriberRig(t, opsProfile+"    ada:\n      description: Growth team\n      mention_namespaces: [team]\n")
	rig.handle(t, "aps.profile.updated", ProfilePayload{ID: "ada", Name: "Ada", Department: "legal"})

	rig.expectReloaded(t)
	fp := rig.r.Snapshot().Profile.Profiles["ada"]
	assert.Equal(t, "Ada — legal", fp.Description)
	assert.Contains(t, fp.Tags, "dept:legal")
	assert.Empty(t, fp.MentionNamespaces, "replaced whole")
	assert.Equal(t, "Ops desk", rig.r.Snapshot().Profile.Profiles["ops"].Description)
	assertNoSecrets(t, rig.logs.String())
}

// An updated event for an unknown profile changes nothing and publishes
// no reloaded event.
func TestOnProfileUpdated_Unknown(t *testing.T) {
	rig := newSubscriberRig(t, opsProfile)
	before := rig.file(t)
	snap := rig.r.Snapshot()
	rig.handle(t, "aps.profile.updated", ProfilePayload{ID: "ada", Name: "Ada", Department: "eng"})
	rig.expectNoReload(t)
	assert.Equal(t, before, rig.file(t))
	assert.Same(t, snap, rig.r.Snapshot())
}

// A deleted event removes the profile; an unknown one changes nothing.
func TestOnProfileDeleted(t *testing.T) {
	rig := newSubscriberRig(t, opsProfile+"    ada:\n      description: Growth team\n")
	rig.handle(t, "aps.profile.deleted", ProfilePayload{ID: "ada"})
	rig.expectReloaded(t)
	assert.NotContains(t, rig.r.Snapshot().Profile.Profiles, "ada")

	rig.reloads.Store(0)
	rig.handle(t, "aps.profile.deleted", ProfilePayload{ID: "ada"})
	rig.expectNoReload(t)
	assertNoSecrets(t, rig.logs.String())
}

// Registered on a bus, the handlers run asynchronously and the profile
// is served once they land.
func TestBusIntegration(t *testing.T) {
	rig := newSubscriberRig(t, opsProfile)
	unregister := rig.sub.Register(rig.bus)
	defer unregister()

	require.NoError(t, rig.bus.Publish(context.Background(),
		newTestEvent("aps.profile.created", ProfilePayload{ID: "bustest", Name: "Bus Test", Department: "legal"})))
	rig.expectReloaded(t)
	assert.Contains(t, rig.r.Snapshot().Profile.Profiles, "bustest")
}

// A write whose reload is refused (another edit broke the file) is
// logged without values; the running config is kept and the file is
// put back byte for byte, without the event's profile.
func TestOnProfileCreated_ReloadRefused(t *testing.T) {
	rig := newSubscriberRig(t, opsProfile)
	snap := rig.r.Snapshot()
	require.NoError(t, os.WriteFile(rig.path, []byte(strings.Replace(rig.file(t), "workers: 2", "workers: 7", 1)), 0o600))
	before := rig.file(t)

	rig.handle(t, "aps.profile.created", ProfilePayload{ID: "ada", Name: "Ada", Department: "eng"})
	assert.Equal(t, int32(1), rig.reloads.Load())
	assert.Same(t, snap, rig.r.Snapshot())
	assert.Equal(t, before, rig.file(t), "file restored")
	assert.Contains(t, rig.logs.String(), "file restored")
	assert.Contains(t, rig.logs.String(), "level=WARN")
	assertNoSecrets(t, rig.logs.String())
}

// A refused reload's detail, even at debug, states the refusal without
// values: the rule's fixed name, never the profile names the validator
// quoted.
func TestOnProfileCreated_ReloadRefusalDetailHasNoValues(t *testing.T) {
	rig := newReloadRig(t, opsProfile)
	var logs syncBuffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	sub := NewSubscriber(config.NewProfileWriter(rig.path, nil, func() error {
		return fmt.Errorf("config reload: validate: %w", &config.ProfileRuleError{
			Rule: config.ProfileRuleDefaultConflict, Detail: `profile.default "orphan" conflicts with profile "ada" default:true`})
	}), log)

	sub.onProfileCreated(context.Background(), newTestEvent("aps.profile.created", ProfilePayload{ID: "zed", Name: "Zed", Department: "eng"}))
	got := logs.String()
	assert.Contains(t, got, "level=WARN")
	assert.Contains(t, got, "profile section invalid (default conflict)")
	assert.NotContains(t, got, "orphan")
	assert.NotContains(t, got, `"ada"`)
}

// A stack that holds its config fixed says so, also at debug.
func TestOnProfileCreated_FixedConfigSaysSo(t *testing.T) {
	rig := newReloadRig(t, opsProfile)
	var logs syncBuffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	sub := NewSubscriber(config.NewProfileWriter(rig.path, nil, func() error { return config.ErrConfigFixed }), log)

	sub.onProfileCreated(context.Background(), newTestEvent("aps.profile.created", ProfilePayload{ID: "zed", Name: "Zed", Department: "eng"}))
	assert.Contains(t, logs.String(), "holds its config fixed")
}
