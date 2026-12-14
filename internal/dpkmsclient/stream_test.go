package dpkmsclient_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
)

// sseServer answers every request with the SSE frames in body, flushed
// at once, then ends the response, or holds it open until the client
// leaves when hold is set. It records the last request.
func sseServer(t *testing.T, body string, hold bool) (*httptest.Server, *http.Request) {
	t.Helper()
	var seen http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = *r.Clone(context.Background())
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, body)
		w.(http.Flusher).Flush()
		if hold {
			<-r.Context().Done()
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

// collect runs Stream and returns the events it handed over.
func collect(ctx context.Context, t *testing.T, c *dpkmsclient.Client, r dpkmsclient.Request) ([]dpkmsclient.Event, error) {
	t.Helper()
	var got []dpkmsclient.Event
	err := c.Stream(ctx, r, func(e dpkmsclient.Event) error {
		got = append(got, e)
		return nil
	})
	return got, err
}

// Each frame is one event with its id and data; comments (heartbeats)
// and a frame without data are skipped; a clean end of the response
// ends the stream with no error.
func TestStream_FramesUntilServerCloses(t *testing.T) {
	body := ": heartbeat\n\n" +
		"id: 7\ndata: {\"type\":\"a\"}\n\n" +
		"id: 8\n\n" +
		"data: {\"type\":\"b\"}\r\n\r\n" +
		"data: line one\ndata: line two\n\n" +
		"data: never terminated"
	srv, seen := sseServer(t, body, false)
	c := newClient(t, dpkmsclient.Endpoint{URL: srv.URL, Token: "tok"})

	got, err := collect(context.Background(), t, c, dpkmsclient.Request{
		Path: "/api/v1/events", Query: url.Values{"x": {"1"}},
		Header: http.Header{"Last-Event-ID": {"5"}},
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	want := []dpkmsclient.Event{
		{ID: "7", Data: []byte(`{"type":"a"}`)},
		{ID: "", Data: []byte(`{"type":"b"}`)},
		{ID: "", Data: []byte("line one\nline two")},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d events %q, want %d", len(got), got, len(want))
	}
	for i := range want {
		if got[i].ID != want[i].ID || string(got[i].Data) != string(want[i].Data) {
			t.Errorf("event %d = {%q %q}, want {%q %q}", i, got[i].ID, got[i].Data, want[i].ID, want[i].Data)
		}
	}
	if seen.Method != http.MethodGet || seen.URL.Path != "/api/v1/events" || seen.URL.Query().Get("x") != "1" {
		t.Errorf("request %s %s", seen.Method, seen.URL)
	}
	if h := seen.Header.Get("Accept"); h != "text/event-stream" {
		t.Errorf("Accept %q, want text/event-stream", h)
	}
	if h := seen.Header.Get("Authorization"); h != "Bearer tok" {
		t.Errorf("Authorization %q", h)
	}
	if h := seen.Header.Get("Last-Event-ID"); h != "5" {
		t.Errorf("Last-Event-ID %q, want 5", h)
	}
}

// The client's request timeout never cuts a stream: an open stream
// outlives it and ends when ctx is canceled, with ctx's error
// unclassified.
func TestStream_OutlivesTimeoutEndsOnCancel(t *testing.T) {
	srv, _ := sseServer(t, "data: {}\n\n", true)
	c := newClient(t, dpkmsclient.Endpoint{URL: srv.URL}, dpkmsclient.WithTimeout(50*time.Millisecond))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	n := 0
	err := c.Stream(ctx, dpkmsclient.Request{Path: "/api/v1/events"}, func(dpkmsclient.Event) error {
		n++
		time.AfterFunc(200*time.Millisecond, cancel)
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if n != 1 {
		t.Errorf("%d events, want 1", n)
	}
}

// The handler's error ends the stream and is returned as is.
func TestStream_HandlerErrorStops(t *testing.T) {
	srv, _ := sseServer(t, "data: 1\n\ndata: 2\n\n", true)
	c := newClient(t, dpkmsclient.Endpoint{URL: srv.URL})
	stop := errors.New("stop")
	n := 0
	err := c.Stream(context.Background(), dpkmsclient.Request{Path: "/e"}, func(dpkmsclient.Event) error {
		n++
		return stop
	})
	if !errors.Is(err, stop) || n != 1 {
		t.Fatalf("err = %v after %d events, want stop after 1", err, n)
	}
}

// A refusal before the stream starts follows the shared table: 401 is
// exit 5, 5xx exit 6, 400 exit 2, and the dpkms code is kept.
func TestStream_RefusalsFollowTheTable(t *testing.T) {
	for _, c := range []struct {
		status int
		code   string
		exit   int
	}{
		{http.StatusUnauthorized, "UNAUTHORIZED", output.ExitUnauthorized},
		{http.StatusForbidden, "NOT_SHARED", output.ExitUnauthorized},
		{http.StatusBadRequest, "INVALID_EVENT_ID", output.ExitUsage},
		{http.StatusInternalServerError, "INTERNAL_ERROR", output.ExitTransient},
	} {
		srv, _ := countingServer(t, func(w http.ResponseWriter, _ *http.Request) {
			dpkmsError(w, c.status, c.code, "refused")
		})
		cl := newClient(t, dpkmsclient.Endpoint{URL: srv.URL})
		_, err := collect(context.Background(), t, cl, dpkmsclient.Request{Path: "/api/v1/events"})
		e := envelope(t, err)
		if e.ExitCode != c.exit {
			t.Errorf("%d: exit %d, want %d", c.status, e.ExitCode, c.exit)
		}
		var re *dpkmsclient.RemoteError
		if !errors.As(err, &re) || re.Code != c.code {
			t.Errorf("%d: remote error %v, want code %s", c.status, re, c.code)
		}
	}
}

// A 410 for an event id the server no longer holds keeps its code and
// says to run again without the id.
func TestStream_ExpiredEventID(t *testing.T) {
	srv, _ := countingServer(t, func(w http.ResponseWriter, _ *http.Request) {
		dpkmsError(w, http.StatusGone, dpkmsclient.CodeEventIDExpired, "the event id is older than the retained events")
	})
	cl := newClient(t, dpkmsclient.Endpoint{URL: srv.URL})
	_, err := collect(context.Background(), t, cl, dpkmsclient.Request{Path: "/api/v1/events"})
	e := envelope(t, err)
	var re *dpkmsclient.RemoteError
	if !errors.As(err, &re) || re.Code != dpkmsclient.CodeEventIDExpired {
		t.Fatalf("remote error %v", err)
	}
	if !strings.Contains(e.SuggestedFix, "without") {
		t.Errorf("suggested fix %q does not say to reconnect without the id", e.SuggestedFix)
	}
}

// A stream the server ends with a closing comment is not a clean end:
// a credential no longer valid is exit 5, any other reason exit 6, and
// the events before it were handed over.
func TestStream_ClosedByServer(t *testing.T) {
	for _, c := range []struct {
		reason string
		exit   int
	}{
		{"credential no longer valid", output.ExitUnauthorized},
		{"events no longer retained", output.ExitTransient},
	} {
		srv, _ := sseServer(t, "data: {}\n\n: closed: "+c.reason+"\n\n", false)
		cl := newClient(t, dpkmsclient.Endpoint{URL: srv.URL})
		got, err := collect(context.Background(), t, cl, dpkmsclient.Request{Path: "/api/v1/events"})
		if len(got) != 1 {
			t.Errorf("%s: %d events before the close, want 1", c.reason, len(got))
		}
		e := envelope(t, err)
		if e.ExitCode != c.exit {
			t.Errorf("%s: exit %d, want %d", c.reason, e.ExitCode, c.exit)
		}
		if !strings.Contains(err.Error(), c.reason) {
			t.Errorf("%s: error %q does not name the reason", c.reason, err)
		}
	}
}

// A response cut off mid-stream (the connection dropped) is transient,
// exit 6, never a clean end.
func TestStream_DroppedConnection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "data: {}\n\n")
		w.(http.Flusher).Flush()
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	t.Cleanup(srv.Close)
	cl := newClient(t, dpkmsclient.Endpoint{URL: srv.URL})
	got, err := collect(context.Background(), t, cl, dpkmsclient.Request{Path: "/api/v1/events"})
	if len(got) != 1 {
		t.Errorf("%d events before the drop, want 1", len(got))
	}
	if e := envelope(t, err); e.ExitCode != output.ExitTransient {
		t.Errorf("exit %d, want %d", e.ExitCode, output.ExitTransient)
	}
}
