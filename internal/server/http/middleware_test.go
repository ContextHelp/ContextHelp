package http

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/ideacrafterslabs/ctxt/internal/storage"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A panic answers through the error table's 500: the generic message
// naming the request id, never the panic value, which is logged at
// debug only; the error record carries exactly class, code, route
// pattern and request id.
func TestRecovererMiddleware(t *testing.T) {
	r := chi.NewRouter()
	r.Use(RequestID)
	r.Use(Recoverer)
	r.Get("/api/v1/objects/{id}", func(http.ResponseWriter, *http.Request) {
		panic("render " + userMarker)
	})

	records := recordLogs(t, slog.LevelDebug)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/objects/"+rawSegment, nil)
	req.Header.Set("X-Request-ID", "boom-1")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.NotContains(t, w.Body.String(), userMarker)
	var env ErrorEnvelope
	require.NoError(t, json.NewDecoder(w.Body).Decode(&env))
	assert.Equal(t, "INTERNAL_ERROR", env.Error.Code)
	assert.Equal(t, internalErrorMessage("boom-1"), env.Error.Message)
	assertServerErrorLogged(t, records(), "panic", "INTERNAL_ERROR", "GET /api/v1/objects/{id}", "boom-1")
}

func TestRecovererMiddlewareNoPanic(t *testing.T) {
	// A normal handler should pass through unmodified.
	normal := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	})

	handler := Recoverer(normal)

	req := httptest.NewRequest(http.MethodGet, "/ok", nil)
	w := httptest.NewRecorder()

	handler.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "ok", w.Body.String())
}

func TestRequestIDMiddlewareGeneratesID(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	handler := RequestID(inner)

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	w := httptest.NewRecorder()

	handler.ServeHTTP(w, req)

	id := w.Header().Get("X-Request-ID")
	assert.NotEmpty(t, id, "should generate a request ID when none is provided")
}

func TestRequestIDMiddlewarePreservesExisting(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	handler := RequestID(inner)

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("X-Request-ID", "custom-id-123")
	w := httptest.NewRecorder()

	handler.ServeHTTP(w, req)

	assert.Equal(t, "custom-id-123", w.Header().Get("X-Request-ID"),
		"should preserve the caller-provided request ID")
}

// A client X-Request-ID is used only if it matches
// ^[A-Za-z0-9._-]{1,64}$; any other value is replaced by a minted UUID,
// and that one value reaches the request context and the response
// header alike.
func TestRequestIDMiddlewareValidatesClientID(t *testing.T) {
	const marker = "user-content-marker"
	cases := []struct {
		name, id string
		echoed   bool
	}{
		{"valid", "abc-123.X_y", true},
		{"64 bytes", strings.Repeat("a", 64), true},
		{"65 bytes", strings.Repeat("a", 65), false},
		{"space", "abc 123", false},
		{"newline", "abc\n123", false},
		{"sentinel text", storage.ErrRestrictedViewer.Error(), false},
		{"marker with spaces", "note title: " + marker, false},
		{"slash", "a/b", false},
		{"empty", "", false},
	}
	uuidShape := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var inContext string
			handler := RequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				inContext = RequestIDFrom(r.Context())
			}))
			req := httptest.NewRequest(http.MethodGet, "/test", nil)
			if c.id != "" {
				req.Header.Set("X-Request-ID", c.id)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			got := w.Header().Get("X-Request-ID")
			if got != inContext {
				t.Errorf("header %q and context %q differ", got, inContext)
			}
			if c.echoed {
				if got != c.id {
					t.Errorf("valid id %q not echoed: got %q", c.id, got)
				}
				return
			}
			if !uuidShape.MatchString(got) {
				t.Errorf("invalid id %q: got %q, want a minted UUID", c.id, got)
			}
		})
	}
}

// Outside the middleware there is no request id.
func TestRequestIDFromEmptyContext(t *testing.T) {
	if got := RequestIDFrom(context.Background()); got != "" {
		t.Errorf("RequestIDFrom(background) = %q, want empty", got)
	}
}
