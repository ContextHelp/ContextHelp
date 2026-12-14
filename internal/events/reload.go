package events

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"

	kitconfig "hop.top/kit/go/core/config"
	"hop.top/kit/go/runtime/bus"
)

// A running dpkms publishes its config reload outcomes on the
// in-process service bus, never on the cross-process hub. The events
// carry section paths and a reason, never a value, and only the
// owner's event stream subscribes to them.

const (
	// ReloadTopicPrefix is the prefix of the reload topics
	// (TopicDpkmsConfigReloaded, TopicDpkmsConfigReloadFailed).
	ReloadTopicPrefix = "dpkms.config.snapshot"
	// TopicDpkmsConfigReloadAll matches both reload topics.
	TopicDpkmsConfigReloadAll = ReloadTopicPrefix + ".*"
	// ReloadSource is the source of every reload event.
	ReloadSource = "dpkms.serve"
)

// ReloadOptions are the reload options of a running instance's config
// Reloadable: its events go to b under the dpkms topics and source.
func ReloadOptions(b bus.Bus) []kitconfig.ReloadOption {
	return []kitconfig.ReloadOption{
		kitconfig.WithReloadPublisher(NewDomainPublisher(b)),
		kitconfig.WithReloadTopicPrefix(ReloadTopicPrefix),
		kitconfig.WithReloadSource(ReloadSource),
	}
}

// LogReloads subscribes log to the reload events on b and returns the
// unsubscribe func. One line per outcome: info "config reloaded" with
// the changed sections ("no changes" for none), warn "config reload
// refused" with the reason and the sections. A section is a dotted
// config path; no value, profile slug or error text from the file is
// ever logged.
func LogReloads(b bus.Bus, log *slog.Logger) func() {
	return b.Subscribe(TopicDpkmsConfigReloadAll, func(_ context.Context, e bus.Event) error {
		switch p := e.Payload.(type) {
		case kitconfig.ReloadedPayload:
			changed := "no changes"
			if len(p.Changed) > 0 {
				changed = strings.Join(p.Changed, ",")
			}
			log.Info("config reloaded", "sections_changed", changed)
		case kitconfig.ReloadFailedPayload:
			args := []any{"reason", string(p.Reason)}
			if len(p.Offending) > 0 {
				args = append(args, "sections", strings.Join(p.Offending, ","))
			}
			log.Warn("config reload refused", args...)
		}
		return nil
	})
}

// ProfileCaches drops every cache derived from profile definitions when
// a reload changed the profile section. A cache that derives state from
// profiles registers its drop func here; it also keys on the snapshot
// it was built from, since the event arrives after the swap.
type ProfileCaches struct {
	mu    sync.Mutex
	drops []func()
}

// NewProfileCaches returns an empty set.
func NewProfileCaches() *ProfileCaches { return &ProfileCaches{} }

// Register adds a cache's drop func.
func (c *ProfileCaches) Register(drop func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.drops = append(c.drops, drop)
}

// Subscribe drops the registered caches on every reloaded event that
// names a profile section, and returns the unsubscribe func. A no-op
// reload and a refused one drop nothing.
func (c *ProfileCaches) Subscribe(b bus.Bus) func() {
	return b.Subscribe(string(TopicDpkmsConfigReloaded), func(_ context.Context, e bus.Event) error {
		p, ok := e.Payload.(kitconfig.ReloadedPayload)
		if !ok || !slices.ContainsFunc(p.Changed, isProfileSection) {
			return nil
		}
		c.mu.Lock()
		drops := slices.Clone(c.drops)
		c.mu.Unlock()
		for _, drop := range drops {
			drop()
		}
		return nil
	})
}

func isProfileSection(path string) bool {
	return path == "profile" || strings.HasPrefix(path, "profile.")
}
