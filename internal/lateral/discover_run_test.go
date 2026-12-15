package lateral

import (
	"context"
	"sync"
	"testing"

	"hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/events"
)

type probeStrategy struct {
	host string
	cand func(ev CapturedEvent) []Candidate
}

func (p *probeStrategy) ID() string             { return "probe" }
func (p *probeStrategy) Family() StrategyFamily { return FamilyPlatform }
func (p *probeStrategy) Applies(_ context.Context, ev CapturedEvent) AppliesResult {
	return AppliesResult{Matches: ev.SourceURL == p.host, Specificity: 1}
}
func (p *probeStrategy) Probe(_ context.Context, ev CapturedEvent, _ ActiveContext) ([]Candidate, error) {
	return p.cand(ev), nil
}
func (p *probeStrategy) Preconditions() []string { return nil }

type recSink struct {
	mu  sync.Mutex
	got []Candidate
	par []CapturedEvent
}

func (r *recSink) Accept(_ context.Context, parent CapturedEvent, c Candidate) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, c)
	r.par = append(r.par, parent)
	return nil
}

// An ingested capture reaches the strategies with its authors in the
// hints, and what they emit reaches the sink.
func TestDiscover_IngestedEventRunsStrategiesWithAuthorHints(t *testing.T) {
	b := bus.New()
	defer func() { _ = b.Close(context.Background()) }()
	reg := NewRegistry()
	reg.Register(&probeStrategy{host: "https://www.youtube.com/watch?v=v1", cand: func(ev CapturedEvent) []Candidate {
		var out []Candidate
		for _, a := range ev.Hints.Authors {
			out = append(out, Candidate{URL: "https://www.youtube.com/@" + a.Handle, CandidateType: "yt_channel", IdentityKey: "youtube/channel/handle_" + a.Handle})
		}
		return out
	}})
	sink := &recSink{}
	d := NewDiscover(DiscoverConfig{Bus: b, Registry: reg, Sink: sink})
	if err := d.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer d.Stop()

	err := b.Publish(context.Background(), bus.NewEvent(events.TopicObjectIngested, "t", events.ObjectIngestedPayload{
		ObjectID: "o1", Source: "https://www.youtube.com/watch?v=v1",
		Authors: []events.ObjectAuthor{{Handle: "rick", Platform: "youtube"}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(sink.got) != 1 || sink.got[0].IdentityKey != "youtube/channel/handle_rick" || sink.par[0].ObjectID != "o1" {
		t.Fatalf("sink got %+v parents %+v", sink.got, sink.par)
	}
}

// A captured-only event (no authors in its payload) reads them back from
// the parent record in the store.
type recStore struct{ rec map[string]any }

func (s recStore) Read(context.Context, string) (map[string]any, error) { return s.rec, nil }

func TestDiscover_CapturedEventFallsBackToParentRecordAuthors(t *testing.T) {
	b := bus.New()
	defer func() { _ = b.Close(context.Background()) }()
	reg := NewRegistry()
	reg.Register(&probeStrategy{host: "https://x.com/i/web/status/1", cand: func(ev CapturedEvent) []Candidate {
		var out []Candidate
		for _, a := range ev.Hints.Authors {
			out = append(out, Candidate{URL: "https://x.com/" + a.Handle, IdentityKey: "x/profile/" + a.Handle})
		}
		return out
	}})
	sink := &recSink{}
	d := NewDiscover(DiscoverConfig{Bus: b, Registry: reg, Sink: sink, Store: recStore{map[string]any{
		"metadata": map[string]any{"authors": []any{map[string]any{"handle": "jack", "platform": "x"}}},
	}}})
	if err := d.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer d.Stop()
	_ = b.Publish(context.Background(), bus.NewEvent("ctxt.ingest.object.captured", "t", map[string]any{
		"object_id": "o2", "source_url": "https://x.com/i/web/status/1",
	}))
	if len(sink.got) != 1 || sink.got[0].IdentityKey != "x/profile/jack" {
		t.Fatalf("got %+v", sink.got)
	}
}

func TestDiscover_NoSinkAndNonWebEventsAreNoops(t *testing.T) {
	b := bus.New()
	defer func() { _ = b.Close(context.Background()) }()
	d := NewDiscover(DiscoverConfig{Bus: b, Registry: NewRegistry()})
	if err := d.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer d.Stop()
	if err := b.Publish(context.Background(), bus.NewEvent(events.TopicObjectIngested, "t", events.ObjectIngestedPayload{ObjectID: "o", Source: "cli"})); err != nil {
		t.Fatal(err)
	}
}
