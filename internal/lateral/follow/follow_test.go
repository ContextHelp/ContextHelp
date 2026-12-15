package follow

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"hop.top/kit/go/console/output"
	"hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/lateral"
)

// scripted is a Source whose successive Stream calls play scripted runs.
type scripted struct {
	runs    []run
	headers []string
}

type run struct {
	events []dpkmsclient.Event
	err    error
}

func (s *scripted) Stream(ctx context.Context, r dpkmsclient.Request, fn func(dpkmsclient.Event) error) error {
	s.headers = append(s.headers, r.Header.Get("Last-Event-ID"))
	if len(s.runs) == 0 {
		<-ctx.Done()
		return ctx.Err()
	}
	cur := s.runs[0]
	s.runs = s.runs[1:]
	for _, e := range cur.events {
		if err := fn(e); err != nil {
			return err
		}
	}
	return cur.err
}

const ingestedAuthored = `{"type":"ctxt.runtime.object.ingested","data":{"object_id":"o1","source":"https://www.youtube.com/watch?v=dQw4w9WgXcQ","authors":[{"handle":"RickAstleyYT","platform":"youtube"}]}}`
const updatedOther = `{"type":"ctxt.runtime.object.updated","data":{"object_id":"o1"}}`

func collect(t *testing.T, s Source, mutate func(*Config)) (got []lateral.CapturedEvent, err error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cfg := Config{Source: s, Backoff: func(int) time.Duration { return time.Millisecond }, Publish: func(_ context.Context, e bus.Event) error {
		ev, ok := lateral.EventFromBus(e)
		if ok {
			got = append(got, ev)
			if len(got) == 2 {
				cancel()
			}
		}
		return nil
	}}
	if mutate != nil {
		mutate(&cfg)
	}
	err = Run(ctx, cfg)
	return got, err
}

func TestRun_IngestedEventsReachLateralWithAuthors_OthersIgnored(t *testing.T) {
	s := &scripted{runs: []run{{events: []dpkmsclient.Event{{ID: "1", Data: []byte(updatedOther)}, {ID: "2", Data: []byte(ingestedAuthored)}}, err: nil}, {events: []dpkmsclient.Event{{ID: "3", Data: []byte(ingestedAuthored)}}}}}
	got, err := collect(t, s, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ObjectID != "o1" || len(got[0].Hints.Authors) != 1 || got[0].Hints.Authors[0].Handle != "RickAstleyYT" {
		t.Fatalf("got %+v", got)
	}
}

func TestRun_ReconnectsAfterDropResumingFromLastID(t *testing.T) {
	drop := output.WrapError(errors.New("conn dropped"), output.CodeTransient, output.ExitTransient)
	s := &scripted{runs: []run{{events: []dpkmsclient.Event{{ID: "7", Data: []byte(ingestedAuthored)}}, err: drop}, {events: []dpkmsclient.Event{{ID: "8", Data: []byte(ingestedAuthored)}}}}}
	if _, err := collect(t, s, nil); err != nil {
		t.Fatal(err)
	}
	if len(s.headers) < 2 || s.headers[0] != "" || s.headers[1] != "7" {
		t.Fatalf("Last-Event-ID per connect: %q", s.headers)
	}
}

func TestRun_ExpiredIDRestartsWithoutIt(t *testing.T) {
	expired := &dpkmsclient.RemoteError{StatusCode: http.StatusGone, Code: dpkmsclient.CodeEventIDExpired}
	s := &scripted{runs: []run{
		{events: []dpkmsclient.Event{{ID: "7", Data: []byte(ingestedAuthored)}}, err: errors.New("drop")},
		{err: expired},
		{events: []dpkmsclient.Event{{ID: "1", Data: []byte(ingestedAuthored)}}},
	}}
	if _, err := collect(t, s, nil); err != nil {
		t.Fatal(err)
	}
	if len(s.headers) < 3 || s.headers[1] != "7" || s.headers[2] != "" {
		t.Fatalf("Last-Event-ID per connect: %q", s.headers)
	}
}

func TestRun_RefusedCredentialStopsWithoutRetry(t *testing.T) {
	denied := output.WrapError(errors.New("revoked"), output.CodeUnauthorized, output.ExitUnauthorized)
	s := &scripted{runs: []run{{err: denied}, {events: []dpkmsclient.Event{{ID: "1", Data: []byte(ingestedAuthored)}}}}}
	_, err := collect(t, s, nil)
	if err == nil || len(s.headers) != 1 {
		t.Fatalf("err %v connects %d", err, len(s.headers))
	}
}

func TestRun_CancelEndsCleanly(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Run(ctx, Config{Source: &scripted{}, Publish: func(context.Context, bus.Event) error { return nil }}); err != nil {
		t.Fatalf("err %v", err)
	}
}

var _ = events.TopicObjectIngested

// A slow sink applies backpressure instead of losing events: the read
// waits on a full queue (the SSE connection and Last-Event-ID absorb it),
// and every event is published, in order, once the sink catches up.
type numberedSource struct{ n int }

func (b numberedSource) Stream(ctx context.Context, _ dpkmsclient.Request, fn func(dpkmsclient.Event) error) error {
	for i := 0; i < b.n; i++ {
		data := fmt.Sprintf(`{"type":"ctxt.runtime.object.ingested","data":{"object_id":"o%d","source":"https://example.com/%d"}}`, i, i)
		if err := fn(dpkmsclient.Event{ID: fmt.Sprint(i), Data: []byte(data)}); err != nil {
			return err
		}
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestRun_SlowPublishLosesNoEvent(t *testing.T) {
	total := QueueSize*2 + 7
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	release := make(chan struct{})
	var mu sync.Mutex
	var got []string
	done := make(chan struct{})
	go func() {
		_ = Run(ctx, Config{Source: numberedSource{n: total}, Publish: func(_ context.Context, e bus.Event) error {
			<-release
			ev, _ := lateral.EventFromBus(e)
			mu.Lock()
			got = append(got, ev.ObjectID)
			if len(got) == total {
				close(done)
			}
			mu.Unlock()
			return nil
		}})
	}()
	time.Sleep(200 * time.Millisecond) // the stream is now stuck behind the sink
	close(release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("only %d of %d events published", len(got), total)
	}
	for i, id := range got {
		if id != fmt.Sprintf("o%d", i) {
			t.Fatalf("event %d is %s: out of order or lost", i, id)
		}
	}
}

// The resume id never runs ahead of what was queued: a connection that
// drops while the queue is full resumes after the last enqueued event.
func TestRun_ResumeIDIsTheLastEnqueuedEvent(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	drop := output.WrapError(errors.New("conn dropped"), output.CodeTransient, output.ExitTransient)
	var evs []dpkmsclient.Event
	for i := 0; i < 3; i++ {
		evs = append(evs, dpkmsclient.Event{ID: fmt.Sprint(i + 1), Data: []byte(ingestedAuthored)})
	}
	src := &scripted{runs: []run{{events: evs, err: drop}}}
	published := make(chan struct{}, 8)
	go func() {
		_ = Run(ctx, Config{Source: src, Backoff: func(int) time.Duration { return time.Millisecond }, Publish: func(context.Context, bus.Event) error {
			published <- struct{}{}
			return nil
		}})
	}()
	for i := 0; i < 3; i++ {
		select {
		case <-published:
		case <-time.After(3 * time.Second):
			t.Fatal("events not published")
		}
	}
	deadline := time.After(3 * time.Second)
	for len(src.headers) < 2 {
		select {
		case <-deadline:
			t.Fatal("no reconnect")
		case <-time.After(5 * time.Millisecond):
		}
	}
	if src.headers[1] != "3" {
		t.Fatalf("resume id %q, want the last enqueued event 3", src.headers[1])
	}
}
