package http

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// errorRule is one row of a route's error table: the errors it matches
// and the answer they get.
type errorRule struct {
	// name is the matched sentinel's name, the class a 500 logs
	// ("sentinel:<name>").
	name string
	// is matches when errors.Is(err, e) for any e.
	is []error
	// as matches a typed error (errors.As); used instead of is.
	as func(error) bool
	// status and code answer a match through WriteError.
	status int
	code   string
	// message is the answer's fixed message; "" sends the error's own
	// text, which a 4xx sentinel carries for the caller to act on.
	message string
	// write, when set, writes the whole answer instead (details,
	// headers).
	write func(w http.ResponseWriter, err error)
}

func (rule errorRule) matches(err error) bool {
	if rule.as != nil {
		return rule.as(err)
	}
	for _, e := range rule.is {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// errorTable is one route's error answers (ADR-093 §4): its ordered
// sentinel rules and the code of its 500. Routes that answer the same
// sentinel differently keep their own tables, so no status or code
// changes when a handler moves onto one.
type errorTable struct {
	rules []errorRule
	// code is the route's 500 code (INTERNAL_ERROR, PREVIEW_FAILED, ...).
	code string
}

// with returns a copy of t with rules appended after its own.
func (t errorTable) with(rules ...errorRule) errorTable {
	return errorTable{rules: append(append([]errorRule(nil), t.rules...), rules...), code: t.code}
}

// write answers err in this order: a read refused because no viewer was
// attached (a transport bug) is a 500; a read the viewer's scope
// refused is 403 NOT_SHARED; a caller acting as the access authority
// without being it (storage.ErrNotAuthority) is 403 NOT_AUTHORITY; then
// the route's own rules; anything else
// is a 500 with the route's code. An admission refusal is answered the
// same on every route (429 or 503 with Retry-After) before the route's
// rules. A 500 never carries the error text:
// its message is generic and names the request id, and the error goes to
// the logs (see writeServerError).
func (t errorTable) write(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, storage.ErrNoViewer):
		writeServerError(w, r, t.code, "no_viewer", err)
		return
	case errors.Is(err, storage.ErrRestrictedViewer):
		WriteError(w, http.StatusForbidden, CodeNotShared, notSharedMessage)
		return
	case errors.Is(err, storage.ErrNotAuthority):
		WriteError(w, http.StatusForbidden, CodeNotAuthority, err.Error())
		return
	}
	if writeAdmissionRefusal(w, err) {
		return
	}
	for _, rule := range t.rules {
		if !rule.matches(err) {
			continue
		}
		switch {
		case rule.write != nil:
			rule.write(w, err)
		case rule.status == http.StatusInternalServerError:
			writeServerError(w, r, rule.code, "sentinel:"+rule.name, err)
		case rule.status > http.StatusInternalServerError:
			writeGatewayError(w, r, rule)
		default:
			msg := rule.message
			if msg == "" {
				msg = err.Error()
			}
			WriteError(w, rule.status, rule.code, msg)
		}
		return
	}
	writeServerError(w, r, t.code, "unclassified", err)
}

// writeGatewayError answers a matched rule past 500 (a failure upstream
// of the server, 501 to 504): never the error's text, which can quote
// what was fetched or the backend's detail, but the rule's fixed message
// (the generic one when it has none). The class alone is logged, at
// debug; the error itself is not logged.
func writeGatewayError(w http.ResponseWriter, r *http.Request, rule errorRule) {
	id := RequestIDFrom(r.Context())
	slog.DebugContext(r.Context(), "request failed", "class", "sentinel:"+rule.name, "code", rule.code,
		"route", logRoute(r), "request_id", id)
	msg := rule.message
	if msg == "" {
		msg = internalErrorMessage(id)
	}
	WriteError(w, rule.status, rule.code, msg)
}

// internalErrorMessage is the message of every 500 the error table
// writes: generic, with the request id the caller can quote.
func internalErrorMessage(requestID string) string {
	if requestID == "" {
		return "internal error"
	}
	return "internal error (request id " + requestID + ")"
}

// logRoute names r's route for logs: the method and the matched
// pattern, never the raw path, which can carry ids and query text.
func logRoute(r *http.Request) string { return routeLabel(r.Context(), r.Method) }

// routeLabel is method and the pattern chi matched in ctx so far.
func routeLabel(ctx context.Context, method string) string {
	if rctx := chi.RouteContext(ctx); rctx != nil {
		if p := rctx.RoutePattern(); p != "" {
			return method + " " + p
		}
	}
	return method + " (unrouted)"
}

// writeServerError answers a 500 with code and the generic message, and
// logs it twice: at error level only the class, the code, the route
// pattern and the request id; at debug level the same and the error
// text. An error from the store can carry user content (a title, a
// note, a query a driver echoes), so its text never reaches a record
// above debug.
func writeServerError(w http.ResponseWriter, r *http.Request, code, class string, err error) {
	id := RequestIDFrom(r.Context())
	route := logRoute(r)
	slog.Error("request failed", "class", class, "code", code, "route", route, "request_id", id)
	slog.Debug("request failed", "class", class, "code", code, "route", route, "request_id", id, "err", err)
	WriteError(w, http.StatusInternalServerError, code, internalErrorMessage(id))
}

// Rules more than one route shares.
var (
	ownerOnlyFieldRule = errorRule{name: "ErrOwnerOnlyField", is: []error{service.ErrOwnerOnlyField},
		write: func(w http.ResponseWriter, err error) { writeOwnerOnlyField(w, err) }}
	ownerOnlySortRule = errorRule{name: "ErrOwnerOnlySort", is: []error{service.ErrOwnerOnlySort},
		write: func(w http.ResponseWriter, err error) { writeOwnerOnlySort(w, err) }}
)

// internalErrors is the table of a route with no sentinel of its own.
var internalErrors = errorTable{code: "INTERNAL_ERROR"}
