// Package follow feeds lateral discovery from dpkms's event stream
// (GET /api/v1/events, the stream `ctxt events --follow` reads): each
// ingested-object event is republished on the lateral daemon's own bus,
// where the strategies pick it up.
package follow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"hop.top/kit/go/console/output"
	"hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/events"
)

// Source is the stream half of dpkmsclient.Client.
type Source interface {
	Stream(ctx context.Context, r dpkmsclient.Request, fn func(dpkmsclient.Event) error) error
}

// Config wires Run.
type Config struct {
	Source Source
	// Publish receives each ingested-object event.
	Publish func(ctx context.Context, e bus.Event) error
	// Backoff is the wait before reconnect attempt n (0-based);
	// nil = 1s doubling to 30s.
	Backoff func(attempt int) time.Duration
	// LastEventID resumes after this id on the first connect.
	LastEventID string
}

// Run follows the stream until ctx ends (nil) or the credential is
// refused (that error). A dropped or ended stream reconnects, resuming
// after the last event id seen; an id the instance no longer holds
// restarts without one, and a transient failure backs off and retries.
func Run(ctx context.Context, cfg Config) error {
	queue := make(chan bus.Event, QueueSize)
	go publishQueue(ctx, queue, cfg.Publish)
	backoff := cfg.Backoff
	if backoff == nil {
		backoff = defaultBackoff
	}
	last := cfg.LastEventID
	attempt := 0
	for ctx.Err() == nil {
		got := false
		err := cfg.Source.Stream(ctx, streamRequest(last), func(e dpkmsclient.Event) error {
			got = true
			if err := enqueue(ctx, queue, e); err != nil {
				return err
			}
			// The resume id only advances past events already queued.
			if e.ID != "" {
				last = e.ID
			}
			return nil
		})
		if ctx.Err() != nil {
			return nil //nolint:nilerr // a canceled context is the clean stop, not a failure
		}
		if got {
			attempt = 0
		}
		resetID, stop := classify(err, last)
		if stop != nil {
			return stop
		}
		if resetID {
			last = ""
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff(attempt)):
		}
		attempt++
	}
	return nil
}

// publishQueue runs publishing (a sink writing to the instance) off the
// stream's read loop behind the bounded queue: when the sink is slower
// than the stream the read waits (backpressure) and nothing is dropped.
func publishQueue(ctx context.Context, queue <-chan bus.Event, publish func(context.Context, bus.Event) error) {
	for {
		select {
		case <-ctx.Done():
			return
		case e := <-queue:
			if err := publish(ctx, e); err != nil {
				slog.Warn("lateral: publish ingested event", "err", err)
			}
		}
	}
}

// streamRequest is the events request, resuming after last when set.
func streamRequest(last string) dpkmsclient.Request {
	req := dpkmsclient.Request{Path: "/api/v1/events"}
	if last != "" {
		req.Header = http.Header{}
		req.Header.Set("Last-Event-ID", last)
	}
	return req
}

// classify decides what a stream's end means: stop is the error that ends
// the follow (a refused credential, no event stream), resetID that the
// instance no longer holds the resume id; neither means retry after a
// backoff.
func classify(err error, last string) (resetID bool, stop error) {
	var oe *output.Error
	var re *dpkmsclient.RemoteError
	switch {
	case errors.As(err, &oe) && oe.Code == output.CodeUnauthorized:
		return false, err
	case errors.As(err, &oe) && (oe.Code == output.CodeNotFound || oe.Code == output.CodeUsage):
		// The instance refused the request itself: no event stream at this
		// address, or a request it will never accept.
		return false, fmt.Errorf("the instance's event stream (GET /api/v1/events) is not available: %w", err)
	case errors.As(err, &re) && re.Code == dpkmsclient.CodeEventIDExpired:
		slog.Warn("lateral: event id expired; following from now, events in the gap are not replayed", "last", last)
		return true, nil
	case err != nil:
		slog.Warn("lateral: event stream dropped; reconnecting", "err", err)
	}
	return false, nil
}

// QueueSize bounds the events waiting for a slow publisher; beyond it the
// stream read waits.
const QueueSize = 256

// enqueue waits for room: a slow publisher stalls the read, and the SSE
// connection plus Last-Event-ID carry the backlog, so no event is dropped.
func enqueue(ctx context.Context, queue chan<- bus.Event, e dpkmsclient.Event) error {
	var env struct {
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(e.Data, &env); err != nil || env.Type != string(events.TopicObjectIngested) {
		return nil //nolint:nilerr // an event that is not a decodable ingested-object event is not queued
	}
	select {
	case queue <- bus.NewEvent(events.TopicObjectIngested, "lateral.follow", env.Data):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func defaultBackoff(attempt int) time.Duration {
	d := time.Second << min(attempt, 5)
	return min(d, 30*time.Second)
}
