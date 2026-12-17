package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/admission"
)

// A replay refused for its provider is 503 PROVIDER_UNAVAILABLE with
// Retry-After and details {provider, open_until, retry_after_s}.
func TestProviderUnavailableAnswer(t *testing.T) {
	until := time.Date(2026, 12, 1, 12, 0, 30, 0, time.UTC)
	rec := httptest.NewRecorder()
	if !writeAdmissionRefusal(rec, &admission.ProviderUnavailableError{Provider: "provider.embedder", OpenUntil: until, RetryAfter: 30 * time.Second}) {
		t.Fatal("not answered as a refusal")
	}
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "30" {
		t.Fatalf("status %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	var env ErrorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	d := env.Error.Details
	if env.Error.Code != CodeProviderUnavailable || d["provider"] != "provider.embedder" ||
		d["open_until"] != "2026-12-01T12:00:30Z" || d["retry_after_s"] != float64(30) {
		t.Errorf("body %+v", env.Error)
	}
}
