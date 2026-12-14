package cmd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// lineStop collects a command's stdout and cancels the run once it
// holds stop lines (0: never).
type lineStop struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	stop   int
	cancel context.CancelFunc
}

func (l *lineStop) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n, _ := l.buf.Write(p)
	if l.stop > 0 && bytes.Count(l.buf.Bytes(), []byte("\n")) >= l.stop {
		l.cancel()
	}
	return n, nil
}

func (l *lineStop) lines() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := strings.TrimRight(l.buf.String(), "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// followFor runs ctxt with args until it has printed stop lines (then
// the run is canceled, as Ctrl-C cancels it) or wait passes, and returns
// stdout's lines, stderr and the command's error.
func (db *testDB) followFor(t *testing.T, stop int, wait time.Duration, args ...string) ([]string, string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	out := &lineStop{stop: stop, cancel: cancel}
	var stderr bytes.Buffer
	err := executeCommandIO(ctx, out, &stderr, append([]string{"--config", db.ConfigPath}, args...)...)
	return out.lines(), stderr.String(), err
}

// fakeEvent is a CloudEvents envelope as GET /events sends it.
func fakeEvent(typ, objectID string) string {
	return fmt.Sprintf(`{"id":"0193a5c4-0000-7000-8000-%012d","source":"worker.pool","specversion":"1.0","type":"%s","datacontenttype":"application/json","time":"2026-03-04T10:00:00Z","data":{"object_id":"%s","type":"note"}}`,
		len(objectID), typ, objectID)
}

// fakeStream is an SSE server standing in for dpkms: it writes frames,
// then holds the stream until the client leaves, or ends it when close
// is set. It counts requests and keeps the last Last-Event-ID.
type fakeStream struct {
	*httptest.Server
	hits   atomic.Int64
	lastID atomic.Value
}

func newFakeStream(t *testing.T, frames string, close bool) *fakeStream {
	t.Helper()
	f := &fakeStream{}
	f.lastID.Store("")
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		f.lastID.Store(r.Header.Get("Last-Event-ID"))
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, frames)
		w.(http.Flusher).Flush()
		if !close {
			<-r.Context().Done()
		}
	}))
	t.Cleanup(f.Close)
	return f
}

var (
	evIngested = fakeEvent("ctxt.runtime.object.ingested", "obj-one")
	evUpdated  = fakeEvent("ctxt.runtime.object.updated", "obj-two")
	twoFrames  = ": heartbeat\n\nid: 11\ndata: " + evIngested + "\n\nid: 12\ndata: " + evUpdated + "\n\n"
)

// events --follow --format json prints each event's envelope, as the
// stream carried it, one per line; canceling the run (Ctrl-C) ends it
// with exit 0 and stderr names the last event id to resume from.
func TestEventsCmd_FollowsUntilCanceled(t *testing.T) {
	db := setupTestDB(t)
	f := newFakeStream(t, twoFrames, false)

	lines, stderr, err := db.followFor(t, 2, 5*time.Second, "--server", f.URL, "events", "--follow", "--format", "json")
	require.NoError(t, err, stderr)
	assert.Equal(t, []string{evIngested, evUpdated}, lines)
	assert.Contains(t, stderr, "last event id: 12")
	assert.Equal(t, int64(1), f.hits.Load(), "one connection, no reconnect")
	assert.Empty(t, f.lastID.Load())
}

// The server ending the stream cleanly ends the command with exit 0;
// it does not reconnect.
func TestEventsCmd_ServerCloseEndsCleanly(t *testing.T) {
	db := setupTestDB(t)
	f := newFakeStream(t, "data: "+evIngested+"\n\n", true)
	lines, stderr, err := db.followFor(t, 0, 5*time.Second, "--server", f.URL, "events", "--follow", "--format", "json")
	require.NoError(t, err, stderr)
	assert.Equal(t, []string{evIngested}, lines)
	assert.Equal(t, int64(1), f.hits.Load())
	assert.NotContains(t, stderr, "last event id", "the frame carried no id")
}

// --last-event-id is sent as Last-Event-ID, the resume the server
// offers.
func TestEventsCmd_LastEventID(t *testing.T) {
	db := setupTestDB(t)
	f := newFakeStream(t, twoFrames, true)
	_, stderr, err := db.followFor(t, 0, 5*time.Second, "--server", f.URL, "events", "--follow", "--last-event-id", "10")
	require.NoError(t, err, stderr)
	assert.Equal(t, "10", f.lastID.Load())
}

// Text renders one line per event: its time, type and data. --types
// keeps the named types (the full type or its part after
// "ctxt.runtime.").
func TestEventsCmd_TextAndTypes(t *testing.T) {
	db := setupTestDB(t)
	f := newFakeStream(t, twoFrames, true)
	lines, stderr, err := db.followFor(t, 0, 5*time.Second, "--server", f.URL, "events", "--follow")
	require.NoError(t, err, stderr)
	require.Len(t, lines, 2)
	assert.Contains(t, lines[0], "2026-03-04T10:00:00Z")
	assert.Contains(t, lines[0], "ctxt.runtime.object.ingested")
	assert.Contains(t, lines[0], "obj-one")
	assert.Contains(t, lines[1], "ctxt.runtime.object.updated")

	lines, stderr, err = db.followFor(t, 0, 5*time.Second, "--server", f.URL, "events", "--follow", "--types", "object.updated", "--format", "json")
	require.NoError(t, err, stderr)
	assert.Equal(t, []string{evUpdated}, lines)
	lines, stderr, err = db.followFor(t, 0, 5*time.Second, "--server", f.URL, "events", "--follow", "--types", "ctxt.runtime.object.ingested,job.completed", "--format", "json")
	require.NoError(t, err, stderr)
	assert.Equal(t, []string{evIngested}, lines)
}

// Without --follow the command is a usage error (exit 2) and sends
// nothing: GET /events has no one-shot read.
func TestEventsCmd_RequiresFollow(t *testing.T) {
	db := setupTestDB(t)
	f := newFakeStream(t, twoFrames, true)
	_, _, err := db.followFor(t, 0, 5*time.Second, "--server", f.URL, "events")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
	_, _, err = db.followFor(t, 0, 5*time.Second, "--server", f.URL, "events", "--follow", "extra")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
	assert.Zero(t, f.hits.Load())
}

// Refusals and ends the server signals follow the shared table: 401 is
// exit 5, 5xx exit 6, a malformed id 400 exit 2, an expired id keeps its
// code; a stream closed for a credential no longer valid is exit 5, a
// connection dropped mid-stream exit 6.
func TestEventsCmd_Exits(t *testing.T) {
	db := setupTestDB(t)
	refuse := func(status int, code string) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			fmt.Fprintf(w, `{"error":{"code":%q,"message":"refused"}}`, code)
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	for _, c := range []struct {
		name string
		url  string
		exit int
	}{
		{"401", refuse(http.StatusUnauthorized, "UNAUTHORIZED"), output.ExitUnauthorized},
		{"500", refuse(http.StatusInternalServerError, "INTERNAL_ERROR"), output.ExitTransient},
		{"400", refuse(http.StatusBadRequest, "INVALID_EVENT_ID"), output.ExitUsage},
		{"closed", newFakeStream(t, "data: "+evIngested+"\n\n: closed: credential no longer valid\n\n", true).URL, output.ExitUnauthorized},
	} {
		_, _, err := db.followFor(t, 0, 5*time.Second, "--server", c.url, "events", "--follow")
		assert.Equal(t, c.exit, ExitCodeFor(err), "%s: %v", c.name, err)
	}

	_, _, err := db.followFor(t, 0, 5*time.Second, "--server", refuse(http.StatusGone, "EVENT_ID_EXPIRED"), "events", "--follow", "--last-event-id", "1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "EVENT_ID_EXPIRED")
	assert.Equal(t, 1, ExitCodeFor(err), "an expired id exits 1: %v", err)
	var oe *output.Error
	require.True(t, errors.As(err, &oe), "%T", err)
	assert.Equal(t, "re-read current state (ctxt find, ctxt list), then follow again without --last-event-id", oe.SuggestedFix)

	drop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "id: 3\ndata: "+evIngested+"\n\n")
		w.(http.Flusher).Flush()
		if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
			_ = conn.Close()
		}
	}))
	t.Cleanup(drop.Close)
	lines, stderr, err := db.followFor(t, 0, 5*time.Second, "--server", drop.URL, "events", "--follow", "--format", "json")
	assert.Equal(t, output.ExitTransient, ExitCodeFor(err), "%v", err)
	assert.Equal(t, []string{evIngested}, lines)
	assert.Contains(t, stderr, "last event id: 3", "a drop still names where to resume")
}

// seedEventRows writes three object events to the instance's outbox, as
// the service writes them: an ingest and an update (with its field
// list) of a stored note, and the delete of an object no reader saw.
func seedEventRows(t *testing.T, db *testDB) {
	t.Helper()
	seedObj(t, db, &storage.KnowledgeObject{ID: "evt-note", Type: "note", Status: storage.ObjectStatusActive, RawContent: "evt", ContentHash: "sha256:evt"})
	ctx := context.Background()
	at := time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)
	for i, r := range []struct {
		topic   string
		id      string
		payload any
	}{
		{string(events.TopicObjectIngested), "evt-note", events.ObjectIngestedPayload{ObjectID: "evt-note", Type: "note"}},
		{string(events.TopicObjectUpdated), "evt-note", events.ObjectUpdatedPayload{ObjectID: "evt-note", Type: "note", Fields: []string{"summary"}}},
		{string(events.TopicObjectDeleted), "never-seen", events.ObjectDeletedPayload{ObjectID: "never-seen"}},
	} {
		require.NoError(t, db.Server.Stack.Service.Outbox().Append(ctx, &storage.OutboxEvent{
			Topic: r.topic, Source: "service.objects", Origin: events.OriginAPI, ObjectID: r.id,
			Payload: r.payload, OccurredAt: at.Add(time.Duration(i) * time.Second),
		}))
	}
}

// restFrames reads GET /events?last_event_id=0 as role until it holds
// want data frames or wait passes, and returns their data.
func restFrames(t *testing.T, db *testDB, role string, want int, wait time.Duration) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, db.Server.URL+"/api/v1/events?last_event_id=0", nil)
	require.NoError(t, err)
	if tok := db.Server.Token(role); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var data []string
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		if d, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
			data = append(data, d)
			if len(data) == want {
				break
			}
		}
	}
	return data
}

// Against the instance, events --follow --last-event-id 0 prints what
// GET /events replays to the same principal, event for event (the
// served data, canonical): the owner gets all three with the update's
// field list; the reader gets the ingest and update of the note it may
// read, without the field list, and not the delete of an object it
// never saw.
func TestEventsCmd_Parity(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedEventRows(t, db)
	for _, c := range []struct {
		role string
		want int
		last string
	}{
		{dpkmstest.RoleAdmin, 3, "3"},
		{dpkmstest.RoleReader, 2, "2"},
	} {
		rest := restFrames(t, db, c.role, c.want+1, 1500*time.Millisecond)
		require.Len(t, rest, c.want, c.role)

		db.useRole(t, c.role)
		lines, stderr, err := db.followFor(t, c.want+1, 1500*time.Millisecond, "events", "--follow", "--last-event-id", "0", "--format", "json")
		require.NoError(t, err, stderr)
		require.Len(t, lines, c.want, c.role)
		for i := range rest {
			assert.Equal(t, canonicalJSON(t, []byte(rest[i])), canonicalJSON(t, []byte(lines[i])), "%s event %d", c.role, i)
		}
		assert.Contains(t, stderr, "last event id: "+c.last, c.role)

		joined := strings.Join(lines, "\n")
		if c.role == dpkmstest.RoleReader {
			assert.NotContains(t, joined, `"fields"`, "the update's field list reaches the reader")
			assert.NotContains(t, joined, "never-seen", "a delete of an object the reader never saw")
		} else {
			assert.Contains(t, joined, `"fields":["summary"]`)
			assert.Contains(t, joined, "never-seen")
		}
		var ce events.Event
		require.NoError(t, json.Unmarshal([]byte(lines[0]), &ce))
		assert.Equal(t, string(events.TopicObjectIngested), ce.Type)
	}
}
