package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// deptPools maps department to knowledge pool tags.
var deptPools = map[string]deptMapping{
	"ops":       {pools: []string{"company", "revenue-ops", "incidents", "compliance"}, rerank: map[string]float64{"pool:incidents": 0.15, "pool:revenue-ops": 0.10, "dept:ops": 0.10}},
	"eng":       {pools: []string{"company", "product-eng", "incidents", "compliance"}, rerank: map[string]float64{"pool:product-eng": 0.15, "pool:incidents": 0.10, "dept:eng": 0.10}},
	"product":   {pools: []string{"company", "product-eng", "go-to-market"}, rerank: map[string]float64{"pool:product-eng": 0.15, "pool:go-to-market": 0.10, "dept:product": 0.10}},
	"marketing": {pools: []string{"company", "go-to-market"}, rerank: map[string]float64{"pool:go-to-market": 0.15, "dept:marketing": 0.10}},
	"sales":     {pools: []string{"company", "go-to-market", "revenue-ops"}, rerank: map[string]float64{"pool:go-to-market": 0.10, "pool:revenue-ops": 0.15, "dept:sales": 0.10}},
	"finance":   {pools: []string{"company", "revenue-ops"}, rerank: map[string]float64{"pool:revenue-ops": 0.15, "dept:finance": 0.10}},
	"legal":     {pools: []string{"company", "compliance"}, rerank: map[string]float64{"pool:compliance": 0.15, "dept:legal": 0.10}},
	"devrel":    {pools: []string{"company", "product-eng", "go-to-market"}, rerank: map[string]float64{"pool:product-eng": 0.15, "pool:go-to-market": 0.10, "dept:devrel": 0.10}},
	"executive": {pools: []string{"company", "product-eng", "go-to-market", "revenue-ops", "incidents", "compliance"}, rerank: map[string]float64{"pool:company": 0.10}},
}

type deptMapping struct {
	pools  []string
	rerank map[string]float64
}

// ProfilePayload is the expected payload for aps.profile.* events.
type ProfilePayload struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Department  string `json:"department"`
	Description string `json:"description"`
}

// Subscriber provisions profile definitions from aps.profile.* events.
// It edits the profile entries of the instance config file through the
// config functions (created: CreateProfile, updated: ReplaceProfile,
// deleted: RemoveProfile) and the instance's profile writer, which
// reloads the running config, so the change reaches every reader
// through the same snapshot as a SIGHUP reload, and puts the file back
// when the reload is refused. The writer's lock serializes the events
// with the served profile writes. It never holds or mutates a loaded
// config.
//
// Logging: info and warn lines carry the topic and the outcome only;
// the profile slug and any error text go to debug.
type Subscriber struct {
	w   *config.ProfileWriter
	log *slog.Logger
}

// NewSubscriber returns a subscriber that writes through w, the running
// instance's profile writer. A nil log logs to slog's default.
func NewSubscriber(w *config.ProfileWriter, log *slog.Logger) *Subscriber {
	if log == nil {
		log = slog.Default()
	}
	return &Subscriber{w: w, log: log}
}

// Register wires all aps.profile.* handlers onto the bus and returns a
// func that removes them. The handlers run asynchronously, detached from
// the publisher's context: a config write must outlive the publish call
// and cannot veto it.
func (s *Subscriber) Register(b bus.Bus) func() {
	subs := []bus.Unsubscribe{
		b.SubscribeAsync("aps.profile.created", s.async(s.onProfileCreated)),
		b.SubscribeAsync("aps.profile.updated", s.async(s.onProfileUpdated)),
		b.SubscribeAsync("aps.profile.deleted", s.async(s.onProfileDeleted)),
	}
	return func() {
		for _, u := range subs {
			u()
		}
	}
}

func (s *Subscriber) async(h func(context.Context, bus.Event)) bus.AsyncHandler {
	return func(ctx context.Context, e bus.Event) {
		h(context.WithoutCancel(ctx), e)
	}
}

// skip logs an event that changed nothing: outcome at level, detail at
// debug.
func (s *Subscriber) skip(level slog.Level, topic, outcome string, detail ...any) {
	s.log.Log(context.Background(), level, "aps profile event", "topic", topic, "outcome", outcome)
	if len(detail) > 0 {
		s.log.Debug("aps profile event detail", append([]any{"topic", topic}, detail...)...)
	}
}

// apply runs edit on the config file through the profile writer, which
// reloads the running config, logging the outcome. notFound is the
// error edit returns for a profile the event cannot apply to (exists
// for create, absent otherwise).
func (s *Subscriber) apply(topic, slug string, notFound error, notFoundOutcome string, edit func(path string) error) {
	err := s.w.Write(nil, func(path string, _ *config.Cascade) error { return edit(path) })
	switch {
	case err == nil:
		s.skip(slog.LevelInfo, topic, "applied", "profile", slug)
	case errors.Is(err, notFound):
		s.skip(slog.LevelInfo, topic, notFoundOutcome, "profile", slug)
	case errors.Is(err, config.ErrReloadRefused):
		// The reload logger states why; the detail restates it without
		// values, since the reload error can quote the file.
		s.skip(slog.LevelWarn, topic, "the running instance refused the reload; file restored", "profile", slug, "err", config.ReloadError(err))
	default:
		s.skip(slog.LevelWarn, topic, "config write failed", "profile", slug, "err", err)
	}
}

// validName reports whether id is a profile name (plain or
// namespace:name), logging the refusal when it is not. A deleted event
// skips it, like dpkms profile rm: removing a name the rule rejects is
// the way out of a config the instance refuses.
func (s *Subscriber) validName(topic, id string) bool {
	if err := config.ValidateProfileName(id); err != nil {
		s.skip(slog.LevelWarn, topic, "invalid profile name", "profile", id, "err", err)
		return false
	}
	return true
}

func (s *Subscriber) onProfileCreated(_ context.Context, e bus.Event) {
	const topic = "aps.profile.created"
	p, err := decodeProfilePayload(e)
	if err != nil {
		s.skip(slog.LevelWarn, topic, "bad payload", "err", err)
		return
	}
	if !s.validName(topic, p.ID) {
		return
	}
	mapping, ok := deptPools[p.Department]
	if !ok {
		s.skip(slog.LevelWarn, topic, "unknown department", "profile", p.ID, "department", p.Department)
		return
	}
	fp := buildFocusProfile(p, mapping)
	s.apply(topic, p.ID, config.ErrProfileExists, "already exists", func(path string) error {
		return config.CreateProfile(path, p.ID, fp)
	})
}

func (s *Subscriber) onProfileUpdated(_ context.Context, e bus.Event) {
	const topic = "aps.profile.updated"
	p, err := decodeProfilePayload(e)
	if err != nil {
		s.skip(slog.LevelWarn, topic, "bad payload", "err", err)
		return
	}
	if !s.validName(topic, p.ID) {
		return
	}
	mapping, ok := deptPools[p.Department]
	if !ok {
		s.skip(slog.LevelWarn, topic, "unknown department", "profile", p.ID, "department", p.Department)
		return
	}
	fp := buildFocusProfile(p, mapping)
	s.apply(topic, p.ID, config.ErrProfileNotFound, "not found", func(path string) error {
		return config.ReplaceProfile(path, p.ID, fp)
	})
}

func (s *Subscriber) onProfileDeleted(_ context.Context, e bus.Event) {
	const topic = "aps.profile.deleted"
	p, err := decodeProfilePayload(e)
	if err != nil {
		s.skip(slog.LevelWarn, topic, "bad payload", "err", err)
		return
	}
	s.apply(topic, p.ID, config.ErrProfileNotInLayer, "not found", func(path string) error {
		return config.RemoveProfile(path, p.ID)
	})
}

func buildFocusProfile(p ProfilePayload, m deptMapping) config.FocusProfile {
	tags := make([]string, 0, 2+len(m.pools))
	tags = append(tags, "agent:"+p.ID)
	tags = append(tags, "dept:"+p.Department)
	for _, pool := range m.pools {
		tags = append(tags, "pool:"+pool)
	}

	desc := p.Description
	if desc == "" {
		desc = fmt.Sprintf("%s — %s", p.Name, p.Department)
	}

	boosts := make(map[string]float64, len(m.rerank))
	for k, v := range m.rerank {
		boosts[k] = v
	}

	return config.FocusProfile{
		Description:  desc,
		Tags:         tags,
		RerankBoosts: boosts,
	}
}

func decodeProfilePayload(e bus.Event) (ProfilePayload, error) {
	var p ProfilePayload
	raw, err := PayloadJSON(e)
	if err != nil {
		return p, fmt.Errorf("marshal: %w", err)
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return p, fmt.Errorf("unmarshal: %w", err)
	}
	if p.ID == "" {
		return p, fmt.Errorf("missing id")
	}
	return p, nil
}
