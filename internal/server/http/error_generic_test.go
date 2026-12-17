package http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// userMarker stands for user content a store error can carry (a note
// title a driver echoes back): it must reach no body and no record
// above debug.
const userMarker = "note title: otters-at-dusk-7f3a"

var errUserContent = fmt.Errorf("objects: insert %q: UNIQUE constraint failed", userMarker)

// logRecord is one captured slog record, flattened.
type logRecord struct {
	level slog.Level
	msg   string
	attrs map[string]string
}

func (r logRecord) text() string {
	keys := make([]string, 0, len(r.attrs))
	for k := range r.attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(r.msg)
	for _, k := range keys {
		fmt.Fprintf(&b, " %s=%s", k, r.attrs[k])
	}
	return b.String()
}

// captureHandler records every record at or above its level.
type captureHandler struct {
	mu      *sync.Mutex
	level   slog.Level
	records *[]logRecord
}

func (h captureHandler) Enabled(_ context.Context, l slog.Level) bool { return l >= h.level }
func (h captureHandler) WithAttrs([]slog.Attr) slog.Handler           { return h }
func (h captureHandler) WithGroup(string) slog.Handler                { return h }
func (h captureHandler) Handle(_ context.Context, r slog.Record) error {
	rec := logRecord{level: r.Level, msg: r.Message, attrs: map[string]string{}}
	r.Attrs(func(a slog.Attr) bool {
		rec.attrs[a.Key] = a.Value.String()
		return true
	})
	h.mu.Lock()
	*h.records = append(*h.records, rec)
	h.mu.Unlock()
	return nil
}

// recordLogs sends the default logger's records at level and above to
// the returned func until the test ends. Tests using it do not run in
// parallel: the default logger is process-wide.
func recordLogs(t *testing.T, level slog.Level) func() []logRecord {
	t.Helper()
	var (
		mu      sync.Mutex
		records []logRecord
	)
	prev := slog.Default()
	slog.SetDefault(slog.New(captureHandler{mu: &mu, level: level, records: &records}))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return func() []logRecord {
		mu.Lock()
		defer mu.Unlock()
		return append([]logRecord(nil), records...)
	}
}

// serveWith is Serve with request headers (pairs).
func (d d9Route) serveWith(t *testing.T, err error, header ...string) *httptest.ResponseRecorder {
	t.Helper()
	if d.writer != nil {
		return d.writer(err)
	}
	e := newGEnv(t)
	if d.setup != nil {
		d.setup(t, e)
	}
	e.drv.fail(err, d.faults...)
	return e.do(d.method, d.path, d.body, header...)
}

func errorBody(t *testing.T, rr *httptest.ResponseRecorder) ErrorBody {
	t.Helper()
	var env ErrorEnvelope
	if err := json.Unmarshal(rr.Body.Bytes(), &env); err != nil {
		t.Fatalf("body is not an error envelope: %s", rr.Body.String())
	}
	return env.Error
}

// On each of the 25 routes whose 500 used to echo the error, a store
// failure answers 500 with the route's code and the generic message
// naming the request id; the error text reaches no body, for the owner
// and for a restricted principal.
func TestD9RoutesAnswerGeneric500(t *testing.T) {
	const id = "abc-123.X_y"
	for _, d := range d9Routes {
		t.Run(d.Key, func(t *testing.T) {
			rr := d.serveWith(t, errUserContent, "X-Request-ID", id)
			if strings.Contains(rr.Body.String(), userMarker) || strings.Contains(rr.Body.String(), "UNIQUE") {
				t.Fatalf("body echoes the error: %s", rr.Body.String())
			}
			body := errorBody(t, rr)
			if rr.Code != http.StatusInternalServerError || body.Code != d.Code {
				t.Fatalf("got %d %s, want 500 %s", rr.Code, body.Code, d.Code)
			}
			want := internalErrorMessage(id)
			if d.writer != nil {
				// Reached only through the route's error writer, outside
				// a request: no id to name.
				want = internalErrorMessage("")
			} else if got := rr.Header().Get("X-Request-ID"); got != id {
				t.Errorf("X-Request-ID = %q, want %q", got, id)
			}
			if body.Message != want {
				t.Errorf("message = %q, want %q", body.Message, want)
			}

			rr = d.ServeAs(t, principalViewer(t, "prn_alice"), errUserContent)
			if strings.Contains(rr.Body.String(), userMarker) || strings.Contains(rr.Body.String(), "UNIQUE") {
				t.Fatalf("restricted principal: body echoes the error: %s", rr.Body.String())
			}
			if rr.Code == http.StatusInternalServerError {
				if body := errorBody(t, rr); body.Code != d.Code || !strings.HasPrefix(body.Message, "internal error") {
					t.Errorf("restricted principal: got %s %q, want %s and the generic message", body.Code, body.Message, d.Code)
				}
			}
		})
	}
}

// A 500 from a store error leaves no user content in any record above
// debug: the error-level record carries exactly the class, the code,
// the route pattern and the request id; the error text is only in the
// debug record, and with debug off it is in none.
func TestStoreErrorLogsNoUserContent(t *testing.T) {
	for _, d := range d9Routes {
		if d.writer != nil {
			continue
		}
		t.Run(d.Key, func(t *testing.T) {
			records := recordLogs(t, slog.LevelDebug)
			rr := d.serveWith(t, errUserContent, "X-Request-ID", "req-7")
			if rr.Code != http.StatusInternalServerError {
				t.Fatalf("got %d, want 500", rr.Code)
			}
			assertServerErrorLogged(t, records(), "unclassified", d.Code, d.method+" /api/v1"+d.pattern, "req-7")

			records = recordLogs(t, slog.LevelInfo)
			d.serveWith(t, errUserContent)
			for _, r := range records() {
				if strings.Contains(r.text(), userMarker) {
					t.Errorf("debug off: record carries user content: %s", r.text())
				}
			}
		})
	}
}

// assertServerErrorLogged checks the records of one failed request.
func assertServerErrorLogged(t *testing.T, records []logRecord, class, code, route, requestID string) {
	t.Helper()
	var errorLevel, debugWithText int
	for _, r := range records {
		text := r.text()
		if r.level >= slog.LevelWarn && strings.Contains(text, userMarker) {
			t.Errorf("%s record carries user content: %s", r.level, text)
		}
		if r.level >= slog.LevelError {
			errorLevel++
			want := map[string]string{"class": class, "code": code, "route": route, "request_id": requestID}
			if len(r.attrs) != len(want) {
				t.Errorf("error record keys: %s, want exactly class, code, route, request_id", text)
			}
			for k, v := range want {
				if r.attrs[k] != v {
					t.Errorf("error record %s = %q, want %q (%s)", k, r.attrs[k], v, text)
				}
			}
		}
		if r.level == slog.LevelDebug && strings.Contains(text, userMarker) {
			debugWithText++
		}
	}
	if errorLevel != 1 {
		t.Errorf("%d error records, want 1", errorLevel)
	}
	if debugWithText != 1 {
		t.Errorf("%d debug records carry the error, want 1", debugWithText)
	}
}

var uuidShape = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// An X-Request-ID outside ^[A-Za-z0-9._-]{1,64}$ never reaches the
// header, the message or a record: the server's own UUID does. A valid
// one is echoed in all three.
func TestRequestIDReachesMessageAndLogsOnlyWhenValid(t *testing.T) {
	d := d9Routes[0]
	for _, bad := range []string{userMarker, strings.Repeat("a", 65), "abc 123", "abc\n123"} {
		records := recordLogs(t, slog.LevelDebug)
		rr := d.serveWith(t, errGoldenInternal, "X-Request-ID", bad)
		got := rr.Header().Get("X-Request-ID")
		if !uuidShape.MatchString(got) {
			t.Errorf("id %q: header %q, want a minted UUID", bad, got)
		}
		if msg := errorBody(t, rr).Message; msg != internalErrorMessage(got) {
			t.Errorf("id %q: message %q, want %q", bad, msg, internalErrorMessage(got))
		}
		for _, r := range records() {
			if strings.Contains(r.text(), bad) {
				t.Errorf("id %q reached a record: %s", bad, r.text())
			}
		}
	}

	records := recordLogs(t, slog.LevelDebug)
	rr := d.serveWith(t, errGoldenInternal, "X-Request-ID", "abc-123.X_y")
	if got := rr.Header().Get("X-Request-ID"); got != "abc-123.X_y" {
		t.Errorf("valid id: header %q", got)
	}
	if msg := errorBody(t, rr).Message; msg != internalErrorMessage("abc-123.X_y") {
		t.Errorf("valid id: message %q", msg)
	}
	logged := false
	for _, r := range records() {
		if r.level == slog.LevelError && r.attrs["request_id"] == "abc-123.X_y" {
			logged = true
		}
	}
	if !logged {
		t.Error("valid id: no error record names it")
	}
}

// An id holding the restricted-viewer refusal's text cannot turn an
// unclassified 500 into 403 NOT_SHARED through the string backstop.
func TestRequestIDCannotFlipA500(t *testing.T) {
	for _, d := range d9Routes {
		if d.writer != nil {
			continue
		}
		rr := d.serveWith(t, errGoldenInternal, "X-Request-ID", storage.ErrRestrictedViewer.Error())
		if body := errorBody(t, rr); rr.Code != http.StatusInternalServerError || body.Code != d.Code {
			t.Errorf("%s: got %d %s, want 500 %s", d.Key, rr.Code, body.Code, d.Code)
		}
	}
}

// The capture routes log their 500 under the same rule: the route
// pattern, never the raw path, and no error text above debug.
func TestCaptureServerErrorLogs(t *testing.T) {
	for _, c := range []gCaptureRoute{gPage, gSelection, gElement, gItem} {
		t.Run(c.path, func(t *testing.T) {
			records := recordLogs(t, slog.LevelDebug)
			e := newGEnv(t)
			e.drv.fail(errUserContent, "Jobs.Create")
			rr := e.do(http.MethodPost, c.path+"?ref=otters", c.body(nil), "X-Request-ID", "cap-1")
			if rr.Code != http.StatusInternalServerError {
				t.Fatalf("got %d, want 500: %s", rr.Code, rr.Body.String())
			}
			if strings.Contains(rr.Body.String(), userMarker) {
				t.Fatalf("body echoes the error: %s", rr.Body.String())
			}
			assertServerErrorLogged(t, records(), "unclassified", "ANALYZE_FAILED", http.MethodPost+" "+c.path, "cap-1")
		})
	}
}

// A capture whose suggestion feedback is not recorded logs a warning
// with the route pattern and the error's class only.
func TestCaptureFeedbackNotRecordedLogs(t *testing.T) {
	records := recordLogs(t, slog.LevelDebug)
	e := newGEnv(t)
	rr := gPage.post(e, gPage.body(map[string]any{"suggestions_feedback": sampleFeedback()}))
	if rr.Code != http.StatusAccepted {
		t.Fatalf("got %d, want 202: %s", rr.Code, rr.Body.String())
	}
	var warned bool
	for _, r := range records() {
		if r.msg != "capture: suggestions feedback not recorded" {
			continue
		}
		warned = true
		if r.level != slog.LevelWarn || len(r.attrs) != 2 || r.attrs["route"] != "POST /api/v1/capture/page" || r.attrs["err_type"] == "" {
			t.Errorf("feedback warning: %s %s, want warn with route pattern and err_type only", r.level, r.text())
		}
	}
	if !warned {
		t.Fatal("no feedback warning logged")
	}
}

// errorTable.write classifies before it answers: no viewer is a 500,
// a scoped refusal 403 NOT_SHARED, then the route's rules, then a 500.
func TestErrorTableClassificationOrder(t *testing.T) {
	sentinel := errors.New("route sentinel")
	table := errorTable{code: "ROUTE_FAILED", rules: []errorRule{
		{name: "sentinel", is: []error{sentinel}, status: http.StatusConflict, code: "CONFLICT"},
		{name: "fatal", is: []error{errGoldenInternal}, status: http.StatusInternalServerError, code: "ROUTE_FATAL"},
	}}
	cases := []struct {
		name   string
		err    error
		status int
		code   string
		class  string
	}{
		{"no viewer", fmt.Errorf("%w: %w", storage.ErrNoViewer, storage.ErrRestrictedViewer), 500, "ROUTE_FAILED", "no_viewer"},
		{"restricted", fmt.Errorf("x: %w", storage.ErrRestrictedViewer), 403, CodeNotShared, ""},
		{"restricted beats a rule", fmt.Errorf("%w: %w", sentinel, storage.ErrRestrictedViewer), 403, CodeNotShared, ""},
		{"rule", fmt.Errorf("x: %w", sentinel), 409, "CONFLICT", ""},
		{"rule answering 500", errGoldenInternal, 500, "ROUTE_FATAL", "sentinel:fatal"},
		{"unclassified", errors.New("boom"), 500, "ROUTE_FAILED", "unclassified"},
	}
	for _, c := range cases {
		records := recordLogs(t, slog.LevelError)
		rr := httptest.NewRecorder()
		table.write(rr, httptest.NewRequest(http.MethodGet, "/x", nil), c.err)
		if body := errorBody(t, rr); rr.Code != c.status || body.Code != c.code {
			t.Errorf("%s: got %d %s, want %d %s", c.name, rr.Code, body.Code, c.status, c.code)
		}
		var class string
		for _, r := range records() {
			class = r.attrs["class"]
		}
		if class != c.class {
			t.Errorf("%s: logged class %q, want %q", c.name, class, c.class)
		}
	}
}

// An importer run the service refuses as owner-only answers 403
// FORBIDDEN, the same as the route gate, if a caller ever gets past it.
func TestImporterErrorsOwnerOnlyIsForbidden(t *testing.T) {
	rr := httptest.NewRecorder()
	importerErrors.write(rr, httptest.NewRequest(http.MethodPost, "/api/v1/importers/slack/run", nil),
		fmt.Errorf("run: %w", service.ErrOwnerOnlyImporter))
	if body := errorBody(t, rr); rr.Code != http.StatusForbidden || body.Code != "FORBIDDEN" {
		t.Fatalf("got %d %s, want 403 FORBIDDEN", rr.Code, body.Code)
	}
}
