package daemon

import (
	"context"
	"sync"
	"testing"

	"hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/events"
	lateral "github.com/ideacrafterslabs/ctxt/internal/lateral"
	adapterbus "github.com/ideacrafterslabs/ctxt/internal/lateral/adapters/bus"
)

type authorProbe struct{}

func (authorProbe) ID() string                     { return "test.author" }
func (authorProbe) Family() lateral.StrategyFamily { return lateral.FamilyJIT }
func (authorProbe) Applies(context.Context, lateral.CapturedEvent) lateral.AppliesResult {
	return lateral.AppliesResult{Matches: true}
}
func (authorProbe) Probe(_ context.Context, ev lateral.CapturedEvent, _ lateral.ActiveContext) ([]lateral.Candidate, error) {
	var out []lateral.Candidate
	for _, a := range ev.Hints.Authors {
		out = append(out, lateral.Candidate{URL: "https://x.com/" + a.Handle, IdentityKey: "x/profile/" + a.Handle})
	}
	return out, nil
}
func (authorProbe) Preconditions() []string { return nil }

type collectSink struct {
	mu  sync.Mutex
	got []lateral.Candidate
}

func (c *collectSink) Accept(_ context.Context, _ lateral.CapturedEvent, cand lateral.Candidate) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.got = append(c.got, cand)
	return nil
}

// The daemon dispatches the ingest worker's own event, carries the
// extracted authors into the hints, and routes candidates to the sink.
func TestLifecycle_IngestedEventCarriesAuthorsToSink(t *testing.T) {
	b := bus.New(bus.WithEnforce(bus.ModeOff))
	defer func() { _ = b.Close(context.Background()) }()
	reg := lateral.NewRegistry()
	reg.Register(authorProbe{})
	sink := &collectSink{}
	l, err := NewLifecycle(LifecycleOptions{Bus: b, Registry: reg, Publisher: adapterbus.New(b), Sink: sink})
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer l.Stop()
	_ = b.Publish(context.Background(), bus.NewEvent(events.TopicObjectIngested, "t", events.ObjectIngestedPayload{
		ObjectID: "o1", Source: "https://x.com/i/web/status/1",
		Authors: []events.ObjectAuthor{{Handle: "jack", Platform: "x"}},
	}))
	if len(sink.got) != 1 || sink.got[0].IdentityKey != "x/profile/jack" {
		t.Fatalf("got %+v", sink.got)
	}
}
