// Package lateral wires the lateral discovery pipeline. The retry/backoff for
// readParent uses kit's util.RetryConfig.Backoff for schedule math so callers
// can tune it rather than hand-roll a []time.Duration; the loop itself is
// hand-rolled because util.Retry has no retry-predicate (we only retry
// ErrNotYetReadable, not every store error).
package lateral

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"hop.top/kit/go/core/util"
	"hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

const storageAuthorsKey = storage.MetadataAuthors

// ErrNotYetReadable indicates the parent object is not yet readable from the
// canonical store. The discover pipeline retries on this error per the
// configured RetryConfig.
var ErrNotYetReadable = errors.New("parent not yet readable")

// Store is the subset of the canonical store that lateral.discover reads.
type Store interface {
	Read(ctx context.Context, id string) (map[string]any, error)
}

// DiscoverConfig wires a Discover's collaborators. RetryConfig (zero value
// uses defaults that approximate 4 attempts ramping 50ms → 3s) governs how
// readParent retries transient ErrNotYetReadable from the canonical store.
type DiscoverConfig struct {
	Bus         bus.Bus
	Registry    *Registry
	Store       Store
	RetryConfig util.RetryConfig
	// Sink receives every candidate the claimed strategies emit (identity
	// resolution and materialization live behind it). Nil drops them:
	// dispatch still runs, nothing is written.
	Sink CandidateSink
}

// CandidateSink is where discovered candidates go. Implementations
// resolve the candidate's identity against existing knowledge (a known
// author becomes an edge, a new one a candidate) and persist the outcome.
type CandidateSink interface {
	Accept(ctx context.Context, parent CapturedEvent, c Candidate) error
}

// Discover is the substrate's bus shell: it subscribes to capture events,
// dispatches the registry and hands candidates to a CandidateSink. It is
// exercised by tests only; the daemon (`ctxt lateral start`) runs the same
// steps through daemon.Lifecycle, which adds the strategy gate and sampler.
type Discover struct {
	cfg     DiscoverConfig
	cancels []bus.Unsubscribe
}

// NewDiscover constructs a Discover. Call Start to subscribe.
func NewDiscover(cfg DiscoverConfig) *Discover { return &Discover{cfg: cfg} }

// Start subscribes Discover to the capture-pipeline events. Subscriptions are
// torn down by Stop. Returns nil; subscription errors (if the underlying bus
// surfaces any) bubble up via the returned Unsubscribe handles.
func (d *Discover) Start(_ context.Context) error {
	d.cancels = append(
		d.cancels,
		d.cfg.Bus.Subscribe("ctxt.ingest.object.persisted", d.handlePersisted),
		d.cfg.Bus.Subscribe("ctxt.ingest.object.captured", d.handleCaptured),
		// The ingest worker's own event: Source is the page URL and
		// Authors what the fetch step extracted from it.
		d.cfg.Bus.Subscribe(string(events.TopicObjectIngested), d.handleIngested),
	)
	return nil
}

// Stop tears down all subscriptions.
func (d *Discover) Stop() {
	for _, c := range d.cancels {
		c()
	}
	d.cancels = nil
}

// readParent returns the canonical record for the given object ID. Only
// ErrNotYetReadable is retryable — every other store error (auth, decode,
// not-found, transport) propagates immediately so permanent failures don't
// hide behind a multi-second backoff. Default RetryConfig (zero value) is 4
// attempts with BaseDelay 50ms, MaxDelay 3s, no jitter — approximating the
// original 50ms/200ms/1s/3s schedule. Context cancellation short-circuits.
//
// We hand-roll the loop instead of using util.Retry because util.Retry has
// no retry-predicate; it would treat every store error as retryable.
func (d *Discover) readParent(ctx context.Context, id string) (map[string]any, error) {
	cfg := d.cfg.RetryConfig
	if cfg == (util.RetryConfig{}) {
		cfg = util.RetryConfig{
			MaxAttempts: 4,
			BaseDelay:   50 * time.Millisecond,
			MaxDelay:    3 * time.Second,
		}
	}
	for attempt := 0; ; attempt++ {
		rec, err := d.cfg.Store.Read(ctx, id)
		if err == nil {
			return rec, nil
		}
		if !errors.Is(err, ErrNotYetReadable) {
			return nil, err
		}
		if cfg.MaxAttempts > 0 && attempt+1 >= cfg.MaxAttempts {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(cfg.Backoff(attempt)):
		}
	}
}

func (d *Discover) handlePersisted(ctx context.Context, e bus.Event) error { return d.handle(ctx, e) }

func (d *Discover) handleIngested(ctx context.Context, e bus.Event) error { return d.handle(ctx, e) }

// handleCaptured is the .captured path: the event can arrive before the
// object is readable, so the parent record is read through readParent's
// retry schedule when the payload carried no authors.
func (d *Discover) handleCaptured(ctx context.Context, e bus.Event) error { return d.handle(ctx, e) }

// handle runs one capture event through the registry: dispatch, probe each
// claimed strategy, hand every candidate to the sink. A failing strategy
// or sink write is logged and skipped so it cannot veto other subscribers.
func (d *Discover) handle(ctx context.Context, e bus.Event) error {
	ev, ok := EventFromBus(e)
	if !ok {
		return nil
	}
	if len(ev.Hints.Authors) == 0 && d.cfg.Store != nil && ev.ObjectID != "" {
		if rec, err := d.readParent(ctx, ev.ObjectID); err == nil {
			ev.Hints.Authors = authorsFromRecord(rec)
		}
	}
	for _, s := range d.cfg.Registry.Dispatch(ctx, ev) {
		cands, err := s.Probe(ctx, ev, ActiveContext{})
		if err != nil {
			slog.Warn("lateral: probe failed", "strategy", s.ID(), "object", ev.ObjectID, "err", err)
			continue
		}
		if d.cfg.Sink == nil {
			continue
		}
		for _, c := range cands {
			if err := d.cfg.Sink.Accept(ctx, ev, c); err != nil {
				slog.Warn("lateral: sink rejected candidate", "strategy", s.ID(), "object", ev.ObjectID, "err", err)
			}
		}
	}
	return nil
}

// authorsFromRecord reads the authors the fetch step stamped into the
// parent record's metadata.
func authorsFromRecord(rec map[string]any) []Author {
	meta, _ := rec["metadata"].(map[string]any)
	raw, _ := meta[storageAuthorsKey].([]any)
	var out []Author
	for _, v := range raw {
		m, _ := v.(map[string]any)
		a := Author{}
		a.Name, _ = m["name"].(string)
		a.Handle, _ = m["handle"].(string)
		a.ProfileURL, _ = m["profile_url"].(string)
		a.Platform, _ = m["platform"].(string)
		if a != (Author{}) {
			out = append(out, a)
		}
	}
	return out
}
