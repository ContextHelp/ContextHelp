package http

import (
	"context"
	"fmt"
	"net/http"
	"regexp"

	"github.com/google/uuid"
)

// validRequestID is the shape a client X-Request-ID must have to be
// used. Anything else (empty, longer than 64 bytes, any other byte)
// would let a caller decide the content of a log record and of an error
// message, so it is replaced.
var validRequestID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

type requestIDKey struct{}

// RequestID gives each request one id: the client's X-Request-ID when
// it is valid (see validRequestID), else a minted UUID. The same value
// is set on the response header and in the request context
// (RequestIDFrom), where 500 messages and log records read it.
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if !validRequestID.MatchString(id) {
			id = uuid.New().String()
		}
		w.Header().Set("X-Request-ID", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id)))
	})
}

// RequestIDFrom returns the request id RequestID put in ctx, or "".
func RequestIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// Recoverer catches panics and answers them as the error table answers
// a 500 (writeServerError): the generic message naming the request id;
// the panic value, which can carry user content, is logged at debug
// only.
func Recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				writeServerError(w, r, "INTERNAL_ERROR", "panic", fmt.Errorf("panic: %v", rec))
			}
		}()
		next.ServeHTTP(w, r)
	})
}
