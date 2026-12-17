package dpkmsclient

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync/atomic"

	"hop.top/kit/go/console/output"
)

// CodeEventIDExpired is the dpkms error code of the 410 GET /events
// answers for a Last-Event-ID it no longer holds (internal/server/http
// mirrors it).
const CodeEventIDExpired = "EVENT_ID_EXPIRED"

// closedComment starts the comment dpkms writes before it ends a stream
// itself; the reason follows it.
const closedComment = "closed: "

// closedCredential is the reason dpkms gives when the caller's key or
// session stopped authenticating mid-stream.
const closedCredential = "credential no longer valid"

// maxStreamLine caps one line of a Server-Sent Events stream.
const maxStreamLine = 4 << 20

// Event is one Server-Sent Event as the stream framed it.
type Event struct {
	// ID is the frame's id: line, "" when it had none.
	ID string
	// Data is the frame's data: lines, joined by "\n".
	Data []byte
}

// Stream sends r as a GET that answers Server-Sent Events and hands each
// event to fn, in order, until the stream ends. Comment lines
// (heartbeats) and frames without data are skipped. The client's
// request timeout does not apply: a stream stays open until it ends.
//
// It returns nil when the server ends the response cleanly, ctx's error
// unclassified when ctx is canceled, and fn's error as is. A refusal
// before the stream starts follows the package's exit table, as Do. A
// stream the server ends with a "closed:" comment is UNAUTHORIZED (5)
// for a credential no longer valid and TRANSIENT (6) otherwise; a
// connection dropped mid-stream is TRANSIENT. Nothing read from the
// stream is logged.
func (c *Client) Stream(ctx context.Context, r Request, fn func(Event) error) error {
	r.Method = http.MethodGet
	r.Body = nil
	req, err := c.newRequest(ctx, r)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	var connected atomic.Bool
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
	}))

	hc := *c.hc
	hc.Timeout = 0
	resp, err := hc.Do(req) // #nosec G107,G704 -- operator-configured dpkms endpoint
	if err != nil {
		return c.transportError(ctx, err, connected.Load())
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		return c.statusError(resp.StatusCode, resp.Header, body)
	}

	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64<<10), maxStreamLine)
	var (
		id     string
		data   [][]byte
		closed string
	)
	for sc.Scan() {
		line := sc.Bytes()
		switch {
		case len(line) == 0:
			if data != nil {
				if err := fn(Event{ID: id, Data: bytes.Join(data, []byte("\n"))}); err != nil {
					return err
				}
			}
			id, data = "", nil
		case line[0] == ':':
			if reason, ok := strings.CutPrefix(strings.TrimSpace(string(line[1:])), closedComment); ok {
				closed = reason
			}
		default:
			field, value, _ := bytes.Cut(line, []byte(":"))
			value = bytes.TrimPrefix(value, []byte(" "))
			switch string(field) {
			case "data":
				data = append(data, append([]byte(nil), value...))
			case "id":
				id = string(value)
			}
		}
	}
	if err := sc.Err(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return c.transportError(ctx, err, true)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if closed != "" {
		return c.closedError(closed)
	}
	return nil
}

// closedError is the error of a stream dpkms ended itself, for reason.
func (c *Client) closedError(reason string) error {
	err := fmt.Errorf("dpkms at %s closed the event stream: %s", c.shown, reason)
	if reason == closedCredential {
		e := output.WrapError(err, output.CodeUnauthorized, output.ExitUnauthorized)
		e.SuggestedFix = "the key or session was revoked or expired; check the token configured for " + c.shown
		return e
	}
	return output.WrapError(err, output.CodeTransient, output.ExitTransient)
}
