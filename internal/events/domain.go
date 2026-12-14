package events

import (
	"context"

	kitbus "hop.top/kit/go/runtime/bus"
	kitdomain "hop.top/kit/go/runtime/domain"
)

// DomainPublisher adapts a kit/runtime/bus.Bus into the
// kitdomain.EventPublisher shape kit's own publishers take (the config
// Reloadable's WithReloadPublisher, lateral's emit helpers):
//
//	Publish(ctx, topic string, source string, payload any) error
//
// kit/runtime/bus.Bus has a different shape:
//
//	Publish(ctx, e bus.Event) error
//
// where Event is constructed via bus.NewEvent(topic, source, payload).
// The shapes are intentionally distinct: domain.EventPublisher is a
// transport-style 3-tuple that any pub/sub backend can implement;
// bus.Event carries kit-specific metadata (timestamp, validation
// state) that doesn't belong in that contract.
type DomainPublisher struct {
	publisher BusPublisher
}

// BusPublisher is the kit/runtime/bus subset DomainPublisher calls.
// The real bus.Bus interface satisfies it; tests inject a stub.
type BusPublisher interface {
	Publish(ctx context.Context, e kitbus.Event) error
}

// NewDomainPublisher wraps p. Panics on nil: a process constructs its
// bus once and hands it to every publisher that needs it.
func NewDomainPublisher(p BusPublisher) *DomainPublisher {
	if p == nil {
		panic("events.NewDomainPublisher: publisher is nil")
	}
	return &DomainPublisher{publisher: p}
}

// kitdomain.EventPublisher contract.
var _ kitdomain.EventPublisher = (*DomainPublisher)(nil)

// Publish builds a bus.Event from (topic, source, payload) and
// delegates to the wrapped bus. Errors propagate verbatim: kit's
// validation and sink-failure semantics stay visible to callers.
func (a *DomainPublisher) Publish(ctx context.Context, topic, source string, payload any) error {
	return a.publisher.Publish(ctx, kitbus.NewEvent(kitbus.Topic(topic), source, payload))
}
