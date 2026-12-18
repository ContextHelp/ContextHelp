package http

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// countingBus counts the subscriptions a bus holds now.
type countingBus struct {
	bus.Bus
	active atomic.Int64
}

func (c *countingBus) Subscribe(p string, h bus.Handler) bus.Unsubscribe {
	c.active.Add(1)
	un := c.Bus.Subscribe(p, h)
	var once atomic.Bool
	return func() {
		if once.CompareAndSwap(false, true) {
			c.active.Add(-1)
		}
		un()
	}
}

func (c *countingBus) SubscribeAsync(p string, h bus.AsyncHandler) bus.Unsubscribe {
	c.active.Add(1)
	un := c.Bus.SubscribeAsync(p, h)
	var once atomic.Bool
	return func() {
		if once.CompareAndSwap(false, true) {
			c.active.Add(-1)
		}
		un()
	}
}

// sseEnv is the capability fixture behind a real listener, with a
// counting bus under the service and a short heartbeat.
type sseEnv struct {
	*capabilityEnv
	srv *httptest.Server
	bus *countingBus
}

func newSSEEnv(t *testing.T) *sseEnv {
	t.Helper()
	return newSSEEnvWith(t, SSEConfig{})
}

// newSSEEnvWith is newSSEEnv with cfg applied to the env's router. A
// zero RecheckTTL makes every event re-check the caller, so a change
// shows at once.
func newSSEEnvWith(t *testing.T, cfg SSEConfig) *sseEnv {
	t.Helper()
	if cfg.RecheckTTL == 0 {
		// 1ns, not 0 (which means the default): effectively always re-check.
		cfg.RecheckTTL = time.Nanosecond
	}
	e := newCapabilityEnvWith(t, RouterConfig{SSE: cfg})
	cb := &countingBus{Bus: e.svc.Bus}
	e.svc.Bus = cb
	e.svc.Cfg.Server.EventsHeartbeat = 40 * time.Millisecond
	srv := httptest.NewServer(e.router)
	t.Cleanup(srv.Close)
	return &sseEnv{capabilityEnv: e, srv: srv, bus: cb}
}

// stream is one open GET /api/v1/events connection.
type stream struct {
	status int
	ctype  string
	frames chan events.Event
	// sseIDs holds, per frame and in order, the `id:` line that preceded
	// it ("" for none).
	sseIDs chan string
	// body is the response body of a non-200 answer.
	body   string
	lines  chan string // comment lines
	cancel context.CancelFunc
	// done closes when the server ends the stream.
	done chan struct{}
}

func (e *sseEnv) open(t *testing.T, token string) *stream {
	return e.openAt(t, token, "", "")
}

// openAt opens the stream with a Last-Event-ID header and a
// last_event_id query value, each when non-empty.
func (e *sseEnv) openAt(t *testing.T, token, header, query string) *stream {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	url := e.srv.URL + "/api/v1/events"
	if query != "" {
		url += "?last_event_id=" + query
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+token)
	if header != "" {
		req.Header.Set("Last-Event-ID", header)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	s := &stream{
		status: resp.StatusCode,
		ctype:  resp.Header.Get("Content-Type"),
		frames: make(chan events.Event, 64),
		sseIDs: make(chan string, 64),
		lines:  make(chan string, 64),
		cancel: cancel,
		done:   make(chan struct{}),
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		s.body = string(b)
		close(s.done)
		t.Cleanup(cancel)
		return s
	}
	go func() {
		defer close(s.done)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		lastID := ""
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "id: "):
				lastID = strings.TrimPrefix(line, "id: ")
			case strings.HasPrefix(line, "data: "):
				var ev events.Event
				if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev) == nil {
					s.sseIDs <- lastID
					s.frames <- ev
				}
				lastID = ""
			case strings.HasPrefix(line, ":"):
				select {
				case s.lines <- line:
				default:
				}
			}
		}
	}()
	t.Cleanup(cancel)
	return s
}

// next returns the next frame or fails after the wait.
func (s *stream) next(t *testing.T) events.Event {
	t.Helper()
	select {
	case ev := <-s.frames:
		return ev
	case <-time.After(3 * time.Second):
		t.Fatal("no event frame")
		return events.Event{}
	}
}

// quiet reports that no frame arrives within d.
func (s *stream) quiet(d time.Duration) []events.Event {
	var got []events.Event
	deadline := time.After(d)
	for {
		select {
		case ev := <-s.frames:
			got = append(got, ev)
		case <-deadline:
			return got
		}
	}
}

func (e *sseEnv) waitSubscribed(t *testing.T, n int64) {
	t.Helper()
	require.Eventually(t, func() bool { return e.bus.active.Load() >= n }, 3*time.Second, 5*time.Millisecond)
}

// publish announces an event as the service does: an object event is
// appended to the outbox (the stream reads it from there) and then
// published live; any other event goes on the bus only. It returns the
// outbox row's seq, 0 for a bus-only event.
func (e *sseEnv) publish(t *testing.T, topic bus.Topic, source string, payload any) int64 {
	t.Helper()
	seq, err := e.tryPublish(topic, source, payload)
	require.NoError(t, err)
	return seq
}

// tryPublish is publish returning its error instead of failing the
// test, for callers off the test goroutine.
func (e *sseEnv) tryPublish(topic bus.Topic, source string, payload any) (int64, error) {
	ctx := context.Background()
	if !events.OutboxTopics[topic] {
		return 0, e.svc.Bus.Publish(ctx, bus.NewEvent(topic, source, payload))
	}
	ev := &storage.OutboxEvent{Topic: string(topic), Source: source, Origin: events.OriginAPI, Payload: payload, OccurredAt: time.Now().UTC()}
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	var ids struct {
		ObjectID string `json:"object_id"`
	}
	_ = json.Unmarshal(raw, &ids)
	ev.ObjectID = ids.ObjectID
	if err := e.svc.Outbox().Append(ctx, ev); err != nil {
		return 0, err
	}
	if err := events.Publish(ctx, e.svc.Bus, ev); err != nil {
		return 0, err
	}
	return ev.Seq, nil
}

// Every connection's bus subscription ends with the connection: N
// connects and disconnects leave the subscriber count where it began.
func TestSSEUnsubscribesOnDisconnect(t *testing.T) {
	e := newSSEEnv(t)
	base := e.bus.active.Load()

	const n = 6
	var open []*stream
	for i := 0; i < n; i++ {
		token := capOwnerToken
		if i%2 == 1 {
			token = capColleagueToken
		}
		open = append(open, e.open(t, token))
	}
	e.waitSubscribed(t, base+n)
	for _, s := range open {
		s.cancel()
	}
	require.Eventually(t, func() bool { return e.bus.active.Load() == base }, 3*time.Second, 10*time.Millisecond,
		"subscribers after disconnect: %d, before: %d", e.bus.active.Load(), base)
}

// A non-owner key receives only the object events for objects its
// viewer reads; a hidden object's ingest, update and delete, and every
// event that is not about an object, never reach it.
func TestSSEColleagueGetsOnlyReadableObjectEvents(t *testing.T) {
	e := newSSEEnv(t)
	col := e.open(t, capColleagueToken)
	require.Equal(t, http.StatusOK, col.status)
	require.Contains(t, col.ctype, "text/event-stream")
	e.waitSubscribed(t, 1)

	e.publish(t, events.TopicObjectIngested, "worker.pool", events.ObjectIngestedPayload{ObjectID: e.note, Type: "note", Source: "secret-src"})
	e.publish(t, events.TopicObjectUpdated, "worker.pool", events.ObjectUpdatedPayload{ObjectID: e.note, Type: "note", Fields: []string{"tags"}})
	e.publish(t, events.TopicObjectDeleted, "service.objects", events.ObjectDeletedPayload{ObjectID: e.note})
	e.publish(t, events.TopicJobCompleted, "worker.pool", events.JobCompletedPayload{JobID: "job-9"})
	e.publish(t, events.TopicObjectIngested, "worker.pool", events.ObjectIngestedPayload{ObjectID: e.contact, Type: "contact", Source: "cli", SourceKey: "k-1"})

	ev := col.next(t)
	assert.Equal(t, string(events.TopicObjectIngested), ev.Type)
	assert.Contains(t, string(ev.Data), e.contact)
	rest := col.quiet(300 * time.Millisecond)
	assert.Empty(t, rest, "frames after the readable one")
	assert.NotContains(t, string(ev.Data), e.note)
	assert.NotContains(t, string(ev.Data), "k-1", "the colleague policy projects no source, so no source_key")
}

// source_key follows source: a viewer whose policy projects source gets
// the key in the event, and in a read of the object; one whose policy
// does not gets neither.
func TestSSESourceKeyFollowsTheProjectedSource(t *testing.T) {
	e := newSSEEnv(t)
	src := e.open(t, capSourcerToken)
	e.waitSubscribed(t, 1)
	e.publish(t, events.TopicObjectIngested, "worker.pool", events.ObjectIngestedPayload{ObjectID: capSourced, Type: "note", Source: "gh-stars", SourceKey: "gh:repo:42"})

	ev := src.next(t)
	var p events.ObjectIngestedPayload
	require.NoError(t, json.Unmarshal(ev.Data, &p))
	assert.Equal(t, "gh-stars", p.Source)
	assert.Equal(t, "gh:repo:42", p.SourceKey)

	code, body := e.do(t, http.MethodGet, "/api/v1/objects/"+capSourced, capSourcerToken)
	require.Equal(t, http.StatusOK, code, "%s", body)
	assert.Contains(t, string(body), "gh:repo:42")
	code, body = e.do(t, http.MethodGet, "/api/v1/objects", capColleagueToken)
	require.Equal(t, http.StatusOK, code, "%s", body)
	assert.NotContains(t, string(body), "gh:repo:42")
}

// An update carries the object and its type, not the list of changed
// fields, which can name a field the viewer's policy withholds.
func TestSSEUpdateCarriesNoFieldListForAViewer(t *testing.T) {
	e := newSSEEnv(t)
	col := e.open(t, capColleagueToken)
	e.waitSubscribed(t, 1)
	e.publish(t, events.TopicObjectUpdated, "worker.pool", events.ObjectUpdatedPayload{ObjectID: e.contact, Type: "contact", Fields: []string{"tags", "summary"}})

	ev := col.next(t)
	var p map[string]any
	require.NoError(t, json.Unmarshal(ev.Data, &p))
	assert.Equal(t, e.contact, p["object_id"])
	assert.NotContains(t, p, "fields")
}

// An update that changed only the owner's note still reaches a viewer
// that reads the object, as an update with no field list: the viewer
// learns the object changed, never that its note did.
func TestSSEOwnerNoteOnlyUpdateReachesAViewer(t *testing.T) {
	e := newSSEEnv(t)
	col := e.open(t, capColleagueToken)
	e.waitSubscribed(t, 1)
	e.publish(t, events.TopicObjectUpdated, "service.analyze", events.ObjectUpdatedPayload{ObjectID: e.contact, Type: "contact", Fields: []string{"inbox_note"}})

	ev := col.next(t)
	assert.Equal(t, string(events.TopicObjectUpdated), ev.Type)
	var p map[string]any
	require.NoError(t, json.Unmarshal(ev.Data, &p))
	assert.Equal(t, e.contact, p["object_id"])
	assert.NotContains(t, p, "fields")
	assert.NotContains(t, string(ev.Data), "inbox_note")
}

// A delete passes only for an object the connection already saw: the
// viewer knew it existed. A delete of any other ID is dropped.
func TestSSEDeleteOnlyForObjectsTheViewerSaw(t *testing.T) {
	e := newSSEEnv(t)
	col := e.open(t, capColleagueToken)
	e.waitSubscribed(t, 1)

	// Never seen on this connection: dropped, readable or not.
	e.publish(t, events.TopicObjectDeleted, "service.objects", events.ObjectDeletedPayload{ObjectID: e.contact})
	e.publish(t, events.TopicObjectDeleted, "service.objects", events.ObjectDeletedPayload{ObjectID: e.note})
	assert.Empty(t, col.quiet(300*time.Millisecond), "deletes of unseen objects")

	// Seen, then deleted: delivered once.
	e.publish(t, events.TopicObjectIngested, "worker.pool", events.ObjectIngestedPayload{ObjectID: e.contact, Type: "contact"})
	assert.Equal(t, string(events.TopicObjectIngested), col.next(t).Type)
	e.publish(t, events.TopicObjectDeleted, "service.objects", events.ObjectDeletedPayload{ObjectID: e.contact})
	del := col.next(t)
	assert.Equal(t, string(events.TopicObjectDeleted), del.Type)
	assert.Contains(t, string(del.Data), e.contact)
	e.publish(t, events.TopicObjectDeleted, "service.objects", events.ObjectDeletedPayload{ObjectID: e.contact})
	assert.Empty(t, col.quiet(200*time.Millisecond), "a second delete of the same object")
}

// A caller with no grant gets 200 and an empty stream, not a 403 that
// would say the route exists for others; it holds no subscription.
func TestSSENoGrantGetsAnEmptyStream(t *testing.T) {
	e := newSSEEnv(t)
	s := e.open(t, capStrangerToken)
	require.Equal(t, http.StatusOK, s.status)
	require.Contains(t, s.ctype, "text/event-stream")

	e.publish(t, events.TopicObjectIngested, "worker.pool", events.ObjectIngestedPayload{ObjectID: e.contact, Type: "contact"})
	e.publish(t, events.TopicJobCompleted, "worker.pool", events.JobCompletedPayload{JobID: "j"})
	assert.Empty(t, s.quiet(300*time.Millisecond))
	select {
	case <-s.lines:
	case <-time.After(time.Second):
		t.Fatal("an empty stream still carries heartbeats")
	}
}

// The owner's stream is unchanged: every event, as a CloudEvent with
// the publisher's whole payload, jobs and all.
func TestSSEOwnerGetsEveryEventUnchanged(t *testing.T) {
	e := newSSEEnv(t)
	own := e.open(t, capOwnerToken)
	e.waitSubscribed(t, 1)

	e.publish(t, events.TopicObjectUpdated, "worker.pool", events.ObjectUpdatedPayload{ObjectID: e.note, Type: "note", Fields: []string{"tags"}})
	e.publish(t, events.TopicJobCompleted, "worker.pool", events.JobCompletedPayload{JobID: "job-1", ObjectCount: 1})
	e.publish(t, events.TopicObjectDeleted, "service.objects", events.ObjectDeletedPayload{ObjectID: "never-seen"})

	// Object events come from the outbox, the job event from the bus:
	// each path keeps its own order.
	byType := map[string]events.Event{}
	for i := 0; i < 3; i++ {
		ev := own.next(t)
		byType[ev.Type] = ev
	}
	up := byType[string(events.TopicObjectUpdated)]
	assert.Equal(t, "1.0", up.SpecVersion)
	assert.Equal(t, "worker.pool", up.Source)
	assert.NotEmpty(t, up.ID)
	assert.JSONEq(t, `{"object_id":"`+e.note+`","type":"note","fields":["tags"]}`, string(up.Data))
	assert.Contains(t, byType, string(events.TopicJobCompleted))
	assert.Contains(t, byType, string(events.TopicObjectDeleted))
}

// An idle stream writes an SSE comment at the configured interval.
func TestSSEHeartbeat(t *testing.T) {
	e := newSSEEnv(t)
	own := e.open(t, capOwnerToken)
	for i := 0; i < 3; i++ {
		select {
		case l := <-own.lines:
			assert.Equal(t, ": heartbeat", l)
		case <-time.After(2 * time.Second):
			t.Fatalf("heartbeat %d missing", i)
		}
	}
}

func TestSSEHeartbeatInterval(t *testing.T) {
	cfg := e2cfg(0)
	assert.Equal(t, 15*time.Second, sseHeartbeat(cfg), "the documented default")
	assert.Equal(t, 15*time.Second, sseHeartbeat(e2cfg(-time.Second)))
	assert.Equal(t, 2*time.Second, sseHeartbeat(e2cfg(2*time.Second)))
}

func e2cfg(d time.Duration) config.Config {
	var c config.Config
	c.Server.EventsHeartbeat = d
	return c
}

// A grant revoked mid-stream applies to the next event: the viewer is
// the caller's current one, not the one compiled at connect.
func TestSSERevokedGrantDropsTheNextEvent(t *testing.T) {
	e := newSSEEnv(t)
	e.svc.Cfg.Server.EventsHeartbeat = time.Hour // no tick may do the event's job
	src := e.open(t, capSourcerToken)
	e.waitSubscribed(t, 1)
	ingested := events.ObjectIngestedPayload{ObjectID: capSourced, Type: "note", Source: "gh-stars"}

	e.publish(t, events.TopicObjectIngested, "worker.pool", ingested)
	assert.Equal(t, string(events.TopicObjectIngested), src.next(t).Type)

	require.NoError(t, e.driver.Sharing().Grants().Revoke(ownerCtx(), e.sourcerGrant.ID, time.Now()))
	e.publish(t, events.TopicObjectIngested, "worker.pool", ingested)
	assert.Empty(t, src.quiet(300*time.Millisecond), "events after the grant was revoked")
}

// A key that stops authenticating ends the stream: on the next event,
// and on the next heartbeat when no event comes.
func TestSSERevokedKeyClosesTheStream(t *testing.T) {
	for _, tc := range []struct {
		name  string
		token string
		event bool
	}{
		{"restricted, on an event", capSourcerToken, true},
		{"owner, on an event", capOwnerToken, true},
		{"restricted, on a heartbeat", capSourcerToken, false},
		{"owner, on a heartbeat", capOwnerToken, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cfg SSEConfig
			if !tc.event {
				// No cached check may do the tick's job.
				cfg.RecheckTTL = time.Hour
			}
			e := newSSEEnvWith(t, cfg)
			if tc.event {
				// No tick may do the event's job.
				e.svc.Cfg.Server.EventsHeartbeat = time.Hour
			}
			s := e.open(t, tc.token)
			e.waitSubscribed(t, 1)
			e.revoke(tc.token)
			if tc.event {
				e.publish(t, events.TopicObjectIngested, "worker.pool", events.ObjectIngestedPayload{ObjectID: capSourced, Type: "note"})
			}
			select {
			case <-s.done:
			case <-time.After(3 * time.Second):
				t.Fatal("stream still open after its key was revoked")
			}
			assert.Empty(t, s.frames, "no event after revocation")
			require.Eventually(t, func() bool { return e.bus.active.Load() == 0 }, 3*time.Second, 10*time.Millisecond)
		})
	}
}

// The re-check is bounded by a TTL: a change inside it waits for it.
func TestSSERecheckIsCachedForTheTTL(t *testing.T) {
	e := newSSEEnvWith(t, SSEConfig{RecheckTTL: time.Hour})
	s := e.open(t, capSourcerToken)
	e.waitSubscribed(t, 1)
	ingested := events.ObjectIngestedPayload{ObjectID: capSourced, Type: "note"}
	e.publish(t, events.TopicObjectIngested, "worker.pool", ingested)
	s.next(t)
	require.NoError(t, e.driver.Sharing().Grants().Revoke(ownerCtx(), e.sourcerGrant.ID, time.Now()))
	e.publish(t, events.TopicObjectIngested, "worker.pool", ingested)
	// The object is read through the cached viewer, which still matches
	// it, so the event arrives.
	assert.NotEmpty(t, s.quiet(300*time.Millisecond), "inside the TTL the cached viewer applies")
}
