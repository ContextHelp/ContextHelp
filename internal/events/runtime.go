package events

import (
	"context"
	"fmt"
	"time"

	"hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Runtime topics: what admission, the provider breakers and the
// visibility counters observed. No object carries them, so they are
// written with Record, not announced with a mutation. They are recorded
// in the outbox and served to the owner only: the viewer filter passes
// object topics alone.
const (
	// TopicCaptureRepeatDetected fires at the fifth identical request
	// of one principal answered by content dedup within its window, once
	// per key per window. Carries RepeatDetectedPayload.
	TopicCaptureRepeatDetected bus.Topic = "ctxt.runtime.capture.repeat_detected"
	// TopicCaptureRateLimited fires at the first admission refusal of a
	// scope by one rule in 10 minutes. Carries RateLimitedPayload.
	TopicCaptureRateLimited bus.Topic = "ctxt.runtime.capture.rate_limited"
	// TopicQueueOverloaded fires when the pending count reaches the
	// instance limit; TopicQueueRecovered when it drops below the
	// recovery mark. Both carry QueuePayload.
	TopicQueueOverloaded bus.Topic = "ctxt.runtime.queue.overloaded"
	TopicQueueRecovered  bus.Topic = "ctxt.runtime.queue.recovered"
	// TopicProviderCircuitOpened and TopicProviderCircuitClosed fire
	// when a provider breaker opens or closes. Both carry CircuitPayload.
	TopicProviderCircuitOpened bus.Topic = "ctxt.runtime.provider.circuit_opened"
	TopicProviderCircuitClosed bus.Topic = "ctxt.runtime.provider.circuit_closed"
	// TopicJobReplayRepeated fires when one job was replayed three times
	// within an hour, once per job per hour. Carries ReplayRepeatedPayload.
	TopicJobReplayRepeated bus.Topic = "ctxt.runtime.job.replay_repeated"
	// TopicPrincipalRateExceeded fires when one principal made 300
	// submissions within an hour, once per principal per hour. Carries
	// PrincipalRatePayload.
	TopicPrincipalRateExceeded bus.Topic = "ctxt.runtime.principal.rate_exceeded"
	// TopicOriginRateExceeded fires when one URL host received 100
	// captures from one profile within 10 minutes, once per host per 10
	// minutes. Carries OriginRatePayload: the host, never the profile.
	TopicOriginRateExceeded bus.Topic = "ctxt.runtime.origin.rate_exceeded"
)

// RuntimeTopics are the runtime topics, all recorded in the outbox.
var RuntimeTopics = []bus.Topic{
	TopicCaptureRepeatDetected, TopicCaptureRateLimited,
	TopicQueueOverloaded, TopicQueueRecovered,
	TopicProviderCircuitOpened, TopicProviderCircuitClosed,
	TopicJobReplayRepeated, TopicPrincipalRateExceeded, TopicOriginRateExceeded,
}

// RuntimeSchemaVersion is the schema_version every runtime payload
// carries.
const RuntimeSchemaVersion = 1

// RepeatDetectedPayload names the job identical requests were answered
// with; the dedup key and profile stay out.
type RepeatDetectedPayload struct {
	SchemaVersion int    `json:"schema_version"`
	Principal     string `json:"principal"`
	JobID         string `json:"job_id"`
	Hits          int    `json:"hits"`
	WindowS       int    `json:"window_s"`
}

// RateLimitedPayload is one refused rule. Principal is set for a
// restricted principal only; Limit and WindowS are zero where the rule
// shows no counts.
type RateLimitedPayload struct {
	SchemaVersion int    `json:"schema_version"`
	Scope         string `json:"scope"`
	Principal     string `json:"principal,omitempty"`
	Limit         int    `json:"limit,omitempty"`
	WindowS       int    `json:"window_s,omitempty"`
	RetryAfterS   int    `json:"retry_after_s"`
}

// QueuePayload is the instance pending count against its limit.
type QueuePayload struct {
	SchemaVersion int `json:"schema_version"`
	Pending       int `json:"pending"`
	MaxPending    int `json:"max_pending"`
}

// CircuitPayload is a provider breaker's change.
type CircuitPayload struct {
	SchemaVersion int        `json:"schema_version"`
	Provider      string     `json:"provider"`
	Trips         uint64     `json:"trips"`
	OpenUntil     *time.Time `json:"open_until,omitempty"`
}

// ReplayRepeatedPayload is a job replayed repeatedly.
type ReplayRepeatedPayload struct {
	SchemaVersion   int    `json:"schema_version"`
	JobID           string `json:"job_id"`
	ReplayCount     int    `json:"replay_count"`
	ReplaysInWindow int    `json:"replays_in_window"`
	WindowS         int    `json:"window_s"`
}

// PrincipalRatePayload is one scope key's submission count. Principal is
// a restricted principal's ID, empty for the owner and other scopes.
type PrincipalRatePayload struct {
	SchemaVersion int    `json:"schema_version"`
	Principal     string `json:"principal"`
	Count         int    `json:"count"`
	WindowS       int    `json:"window_s"`
}

// OriginRatePayload is one URL host's capture count: the host only, no
// URL, path, profile or principal.
type OriginRatePayload struct {
	SchemaVersion int    `json:"schema_version"`
	Host          string `json:"host"`
	Count         int    `json:"count"`
	WindowS       int    `json:"window_s"`
}

// Record writes an event no object carries to the outbox, in a
// transaction of its own, then publishes it live. With no outbox it
// only publishes.
func Record(ctx context.Context, store storage.OutboxStore, b bus.Bus, topic bus.Topic, source string, payload any) error {
	ev := &storage.OutboxEvent{
		Topic:      string(topic),
		Source:     source,
		Origin:     OriginAPI,
		Payload:    payload,
		OccurredAt: time.Now().UTC(),
	}
	if store != nil {
		if err := store.Append(ctx, ev); err != nil {
			return fmt.Errorf("record %s: %w", topic, err)
		}
	}
	return Publish(ctx, b, ev)
}
