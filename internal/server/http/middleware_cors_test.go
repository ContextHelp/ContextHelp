package http_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	httpserver "github.com/ideacrafterslabs/ctxt/internal/server/http"
)

func TestCORS_ExtensionOrigin(t *testing.T) {
	handler := httpserver.CORS(false)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/objects", nil)
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Origin", "chrome-extension://abcdefghijklmnop")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	got := rr.Header().Get("Access-Control-Allow-Origin")
	if got != "chrome-extension://abcdefghijklmnop" {
		t.Errorf("expected CORS header for extension origin, got %q", got)
	}
}

func TestCORS_ExternalOriginBlocked(t *testing.T) {
	handler := httpserver.CORS(false)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/objects", nil)
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Origin", "https://evil.example.com")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("expected no CORS header for external origin, got %q", got)
	}
}

func TestCORS_DevOriginBlockedWithoutFlag(t *testing.T) {
	handler := httpserver.CORS(false)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/objects", nil)
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Origin", "http://localhost:5173")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("expected no CORS header without --dev flag, got %q", got)
	}
}

func TestCORS_DevOriginAllowedWithFlag(t *testing.T) {
	handler := httpserver.CORS(true)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/objects", nil)
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Origin", "http://localhost:5173")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
		t.Errorf("expected CORS header with --dev flag, got %q", got)
	}
}

func TestCORS_RemoteHostIgnored(t *testing.T) {
	handler := httpserver.CORS(true)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/objects", nil)
	req.Host = "example.com"
	req.Header.Set("Origin", "chrome-extension://abc")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("expected no CORS header for remote host, got %q", got)
	}
}

func TestCORS_FirefoxExtensionOriginAllowedOnLocalhost(t *testing.T) {
	handler := httpserver.CORS(false)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	origin := "moz-extension://0f1e2d3c-4b5a-6978-8a9b-0c1d2e3f4a5b"
	for _, host := range []string{"127.0.0.1:8080", "localhost:8080"} {
		for _, method := range []string{http.MethodGet, http.MethodOptions} {
			req := httptest.NewRequest(method, "/api/v1/objects", nil)
			req.Host = host
			req.Header.Set("Origin", origin)
			if method == http.MethodOptions {
				req.Header.Set("Access-Control-Request-Method", http.MethodPost)
			}
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)

			if got := rr.Header().Get("Access-Control-Allow-Origin"); got != origin {
				t.Errorf("%s Host=%s: expected Access-Control-Allow-Origin %q, got %q", method, host, origin, got)
			}
			if got := rr.Header().Get("Access-Control-Allow-Methods"); got == "" {
				t.Errorf("%s Host=%s: expected Access-Control-Allow-Methods", method, host)
			}
			if got := rr.Header().Get("Vary"); got != "Origin" {
				t.Errorf("%s Host=%s: expected Vary: Origin, got %q", method, host, got)
			}
		}
	}
}

func TestCORS_FirefoxExtensionOriginIgnoredOnRemoteHost(t *testing.T) {
	handler := httpserver.CORS(true)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/objects", nil)
	req.Host = "example.com"
	req.Header.Set("Origin", "moz-extension://0f1e2d3c")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("expected no CORS header for remote host, got %q", got)
	}
}

func TestCORS_SafariExtensionOriginIgnoredOnLocalhost(t *testing.T) {
	handler := httpserver.CORS(true)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	origin := "safari-web-extension://4E2A1C5B"
	for _, method := range []string{http.MethodGet, http.MethodOptions} {
		req := httptest.NewRequest(method, "/api/v1/objects", nil)
		req.Host = "127.0.0.1:8080"
		req.Header.Set("Origin", origin)
		if method == http.MethodOptions {
			req.Header.Set("Access-Control-Request-Method", http.MethodPost)
		}
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)

		for _, h := range []string{
			"Access-Control-Allow-Origin",
			"Access-Control-Allow-Methods",
			"Access-Control-Allow-Headers",
			"Access-Control-Expose-Headers",
		} {
			if got := rr.Header().Get(h); got != "" {
				t.Errorf("%s %s: expected no %s, got %q", method, origin, h, got)
			}
		}
	}
}

func TestCORS_NoAllowCredentials(t *testing.T) {
	handler := httpserver.CORS(true)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	origins := []string{
		"chrome-extension://abcdefghijklmnop",
		"moz-extension://0f1e2d3c",
		"http://localhost:5173",
		"http://127.0.0.1:5173",
	}
	hosts := []string{"127.0.0.1:8080", "localhost:8080", "example.com"}
	methods := []string{http.MethodGet, http.MethodPost, http.MethodOptions}

	allowedSeen := map[string]bool{}
	for _, origin := range origins {
		for _, host := range hosts {
			for _, method := range methods {
				req := httptest.NewRequest(method, "/api/v1/objects", nil)
				req.Host = host
				req.Header.Set("Origin", origin)
				if method == http.MethodOptions {
					req.Header.Set("Access-Control-Request-Method", http.MethodPost)
				}
				rr := httptest.NewRecorder()
				handler.ServeHTTP(rr, req)

				if rr.Header().Get("Access-Control-Allow-Origin") == origin {
					allowedSeen[origin] = true
				}
				if _, ok := rr.Header()["Access-Control-Allow-Credentials"]; ok {
					t.Errorf("%s %s Host=%s: Access-Control-Allow-Credentials sent: %q",
						method, origin, host, rr.Header().Get("Access-Control-Allow-Credentials"))
				}
			}
		}
	}
	for _, origin := range origins {
		if !allowedSeen[origin] {
			t.Errorf("%s was never allowed; the test checks nothing for it", origin)
		}
	}
}

// An extension reads X-Search-History (lookups only start once a server
// confirms it skips search history) and X-Request-ID from a cross-origin
// answer: both must be exposed, on every extension origin, preflight too.
func TestCORS_ExposesSearchHistoryHeader(t *testing.T) {
	handler := httpserver.CORS(false)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(httpserver.HeaderSearchHistory, "off")
		w.WriteHeader(http.StatusOK)
	}))

	for _, origin := range []string{"chrome-extension://abcdefghijklmnop", "moz-extension://0f1e2d3c"} {
		for _, method := range []string{http.MethodGet, http.MethodOptions} {
			req := httptest.NewRequest(method, "/api/v1/search?q=x&history=false", nil)
			req.Host = "localhost:8080"
			req.Header.Set("Origin", origin)
			if method == http.MethodOptions {
				req.Header.Set("Access-Control-Request-Method", http.MethodGet)
			}
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)

			exposed := map[string]bool{}
			for _, h := range strings.Split(rr.Header().Get("Access-Control-Expose-Headers"), ",") {
				exposed[http.CanonicalHeaderKey(strings.TrimSpace(h))] = true
			}
			for _, want := range []string{httpserver.HeaderSearchHistory, "X-Request-ID"} {
				if !exposed[http.CanonicalHeaderKey(want)] {
					t.Errorf("%s %s: %s not in Access-Control-Expose-Headers %q",
						method, origin, want, rr.Header().Get("Access-Control-Expose-Headers"))
				}
			}
		}
	}
}
