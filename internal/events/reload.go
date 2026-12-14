package events

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"

	kitconfig "hop.top/kit/go/core/config"
	"hop.top/kit/go/runtime/bus"
	kitdomain "hop.top/kit/go/runtime/domain"

	"github.com/ideacrafterslabs/ctxt/internal/config"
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

// NewReloadable is config.NewReloadable for a running instance: its
// reload events go to b under the dpkms topics and source, and a
// candidate the profile rules refuse is published as a
// ReloadRefusedPayload naming the rule.
func NewReloadable(opts kitconfig.Options, b bus.Bus) (*kitconfig.Reloadable[config.Config], error) {
	pub := &rulePublisher{next: NewDomainPublisher(b)}
	return config.NewReloadable(opts, pub.note,
		kitconfig.WithReloadPublisher(pub),
		kitconfig.WithReloadTopicPrefix(ReloadTopicPrefix),
		kitconfig.WithReloadSource(ReloadSource))
}

// ReloadRefusedPayload is the reload_failed payload of a candidate the
// profile rules refused: the kit's payload and the rule's fixed name.
type ReloadRefusedPayload struct {
	kitconfig.ReloadFailedPayload
	Rule string `json:"rule"`
}

// rulePublisher puts the rule the validator noted on the validation
// refusal it publishes next. Reload holds its lock from the validator
// through the event, so the noted rule is that refusal's.
type rulePublisher struct {
	next kitdomain.EventPublisher
	mu   sync.Mutex
	rule string
}

func (p *rulePublisher) note(rule string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.rule = rule
}

func (p *rulePublisher) Publish(ctx context.Context, topic, source string, payload any) error {
	if f, ok := payload.(kitconfig.ReloadFailedPayload); ok && f.Reason == kitconfig.ReloadFailReasonValidationError {
		p.mu.Lock()
		rule := p.rule
		p.mu.Unlock()
		if rule != "" {
			payload = ReloadRefusedPayload{ReloadFailedPayload: f, Rule: rule}
		}
	}
	return p.next.Publish(ctx, topic, source, payload)
}

// LogReloads subscribes log to the reload events on b and returns the
// unsubscribe func. One line per outcome: info "config reloaded" with
// the changed sections ("no changes" for none), warn "config reload
// refused" with the reason, the profile rule it broke and the sections.
// A section is a dotted config path and a rule a fixed name; no value,
// profile slug or error text from the file is ever logged.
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
			logRefused(log, p, "")
		case ReloadRefusedPayload:
			logRefused(log, p.ReloadFailedPayload, p.Rule)
		}
		return nil
	})
}

func logRefused(log *slog.Logger, p kitconfig.ReloadFailedPayload, rule string) {
	args := []any{"reason", string(p.Reason)}
	if rule != "" {
		args = append(args, "rule", rule)
	}
	if len(p.Offending) > 0 {
		args = append(args, "sections", strings.Join(p.Offending, ","))
	}
	log.Warn("config reload refused", args...)
}

// ReloadOutcome is one reload's outcome, stated without values:
// Applied with the config paths it changed, or refused (Applied false)
// with the kit's Reason, the profile rule a candidate broke (a fixed
// name) and, for a change outside the reloadable section, the offending
// paths.
type ReloadOutcome struct {
	Applied  bool
	Reason   string
	Rule     string
	Sections []string
}

// ProfilesChanged reports whether the outcome changed a profile
// section.
func (o ReloadOutcome) ProfilesChanged() bool {
	return o.Applied && slices.ContainsFunc(o.Sections, isProfileSection)
}

// OnReload calls fn with the outcome of every reload published on b,
// in order, and returns the unsubscribe func. The bus runs it in the
// reloading goroutine, so fn has seen an outcome before Reload returns.
func OnReload(b bus.Bus, fn func(ReloadOutcome)) func() {
	return b.Subscribe(TopicDpkmsConfigReloadAll, func(_ context.Context, e bus.Event) error {
		switch p := e.Payload.(type) {
		case kitconfig.ReloadedPayload:
			fn(ReloadOutcome{Applied: true, Sections: nonEmpty(p.Changed)})
		case kitconfig.ReloadFailedPayload:
			fn(ReloadOutcome{Reason: string(p.Reason), Sections: nonEmpty(p.Offending)})
		case ReloadRefusedPayload:
			fn(ReloadOutcome{Reason: string(p.Reason), Rule: p.Rule, Sections: nonEmpty(p.Offending)})
		}
		return nil
	})
}

func nonEmpty(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return slices.Clone(s)
}

// ProfileCaches drops every cache derived from profile definitions when
// a reload changed the profile section. A cache that derives state from
// profiles registers its drop func here; it also keys on the snapshot
// it was built from, since the event arrives after the swap.
//
// No cache registers yet: every profile reader takes the snapshot per
// request. The set stays as the one place a future profile-derived
// cache hooks into reloads, instead of subscribing to the bus itself.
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
