// Package follow feeds lateral discovery from dpkms's event stream
// (GET /api/v1/events, the stream `ctxt events --follow` reads): each
// ingested-object event is republished on the lateral daemon's own bus,
// where the strategies pick it up.
package follow

import (
	"context"
	"encoding/json"
	"errors"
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
	backoff := cfg.Backoff
	if backoff == nil {
		backoff = defaultBackoff
	}
	last := cfg.LastEventID
	attempt := 0
	for ctx.Err() == nil {
		req := dpkmsclient.Request{Path: "/api/v1/events"}
		if last != "" {
			req.Header = http.Header{}
			req.Header.Set("Last-Event-ID", last)
		}
		got := false
		err := cfg.Source.Stream(ctx, req, func(e dpkmsclient.Event) error {
			got = true
			if e.ID != "" {
				last = e.ID
			}
			publish(ctx, cfg.Publish, e)
			return nil
		})
		if ctx.Err() != nil {
			return nil //nolint:nilerr // a canceled context is the clean stop, not a failure
		}
		if got {
			attempt = 0
		}
		var oe *output.Error
		var re *dpkmsclient.RemoteError
		switch {
		case errors.As(err, &oe) && oe.Code == output.CodeUnauthorized:
			return err
		case errors.As(err, &re) && re.Code == dpkmsclient.CodeEventIDExpired:
			slog.Warn("lateral: event id expired; following from now, events in the gap are not replayed", "last", last)
			last = ""
		case err != nil:
			slog.Warn("lateral: event stream dropped; reconnecting", "err", err)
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

func publish(ctx context.Context, pub func(context.Context, bus.Event) error, e dpkmsclient.Event) {
	var env struct {
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(e.Data, &env); err != nil || env.Type != string(events.TopicObjectIngested) {
		return
	}
	if err := pub(ctx, bus.NewEvent(events.TopicObjectIngested, "lateral.follow", env.Data)); err != nil {
		slog.Warn("lateral: publish ingested event", "err", err)
	}
}

func defaultBackoff(attempt int) time.Duration {
	d := time.Second << min(attempt, 5)
	return min(d, 30*time.Second)
}
