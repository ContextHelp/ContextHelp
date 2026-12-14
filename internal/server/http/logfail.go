package http

import (
	"context"
	"log/slog"

	"github.com/go-chi/chi/v5"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Codes of failures the caller is not answered for: the request went
// on, and what it lost is named here.
const (
	// codeAuditNotRecorded: a change was made but its audit entry was
	// not written.
	codeAuditNotRecorded = "AUDIT_NOT_RECORDED"
	// codeElevationNotEnded: a refused steward elevation could not be
	// ended on its session.
	codeElevationNotEnded = "ELEVATION_NOT_ENDED"
)

// logFailure logs a failure under the logging rule (ADR-093 §4): at
// level, only the error's class (a fixed label, errClass), code, the
// route pattern and the request id; at debug, the same, the detail
// pairs and the error text. code is the answer's code, or one of the
// codes above when the caller is not answered for the failure.
func logFailure(ctx context.Context, level slog.Level, msg, code, route string, err error, detail ...any) {
	class, id := errClass(err), RequestIDFrom(ctx)
	slog.Log(ctx, level, msg, "class", class, "code", code, "route", route, "request_id", id)
	args := append([]any{"class", class, "code", code, "route", route, "request_id", id}, detail...)
	slog.DebugContext(ctx, msg, append(args, "err", err)...)
}

// errClass names err by a fixed label, never its text
// (storage.ErrorClass).
func errClass(err error) string { return storage.ErrorClass(err) }

// logRouteCtx is logRoute for a site that has only the request's
// context: the method chi routed on and the matched pattern.
func logRouteCtx(ctx context.Context) string {
	method := ""
	if rctx := chi.RouteContext(ctx); rctx != nil {
		method = rctx.RouteMethod
	}
	return routeLabel(ctx, method)
}
