package http_test

import (
	"net/http"
	"net/http/httptest"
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

func TestCORS_NonChromeExtensionOriginsIgnoredOnLocalhost(t *testing.T) {
	handler := httpserver.CORS(true)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	for _, origin := range []string{
		"moz-extension://0f1e2d3c",
		"safari-web-extension://4E2A1C5B",
	} {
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
}

func TestCORS_NoAllowCredentials(t *testing.T) {
	handler := httpserver.CORS(true)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	origins := []string{
		"chrome-extension://abcdefghijklmnop",
		"http://localhost:5173",
		"http://127.0.0.1:5173",
	}
	hosts := []string{"127.0.0.1:8080", "localhost:8080", "example.com"}
	methods := []string{http.MethodGet, http.MethodPost, http.MethodOptions}

	allowedSeen := false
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
					allowedSeen = true
				}
				if _, ok := rr.Header()["Access-Control-Allow-Credentials"]; ok {
					t.Errorf("%s %s Host=%s: Access-Control-Allow-Credentials sent: %q",
						method, origin, host, rr.Header().Get("Access-Control-Allow-Credentials"))
				}
			}
		}
	}
	if !allowedSeen {
		t.Fatal("no request was allowed; the test checks nothing")
	}
}
