package vision_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/providers/vision"
)

// roundTripFunc answers every request without a network.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// An error response is cut to a short excerpt on one line: a proxy page or
// an echoed request must not fill the error text, the logs or the status.
func TestAnalyze_ErrorTextIsBounded(t *testing.T) {
	body := "line one\n  line two " + strings.Repeat("x", 5000) + "TAIL-MARKER"
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})}
	providers := map[string]vision.Provider{
		"ollama":     vision.NewOllamaProvider("http://vision.invalid", "m").WithHTTPClient(client),
		"openai":     vision.NewOpenAIProvider("k", "m").WithHTTPClient(client),
		"openrouter": vision.NewOpenRouterProvider("k", "m").WithHTTPClient(client),
		"anthropic":  vision.NewAnthropicProvider("k", "m").WithHTTPClient(client),
		"gemini":     vision.NewGeminiProvider("k", "m").WithHTTPClient(client),
	}
	for name, p := range providers {
		t.Run(name, func(t *testing.T) {
			_, err := p.Analyze(context.Background(), []byte("img"), "image/png")
			if err == nil {
				t.Fatal("a 503 must fail")
			}
			text := err.Error()
			if !strings.Contains(text, "HTTP 503: line one line two x") {
				t.Errorf("error %q lost the status or the start of the body", text)
			}
			if len(text) > 300 || strings.Contains(text, "TAIL-MARKER") || strings.Contains(text, "\n") {
				t.Errorf("error text not bounded to one short line: %d bytes", len(text))
			}
		})
	}
}

// An error message inside a 200 response is bounded the same way.
func TestAnalyze_ErrorMessageInBodyIsBounded(t *testing.T) {
	body := `{"error":{"message":"` + strings.Repeat("y", 5000) + `TAIL-MARKER"}}`
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})}
	providers := map[string]vision.Provider{
		"openai":     vision.NewOpenAIProvider("k", "m").WithHTTPClient(client),
		"openrouter": vision.NewOpenRouterProvider("k", "m").WithHTTPClient(client),
		"anthropic":  vision.NewAnthropicProvider("k", "m").WithHTTPClient(client),
		"gemini":     vision.NewGeminiProvider("k", "m").WithHTTPClient(client),
	}
	for name, p := range providers {
		t.Run(name, func(t *testing.T) {
			_, err := p.Analyze(context.Background(), []byte("img"), "image/png")
			if err == nil {
				t.Fatal("an error message must fail")
			}
			if text := err.Error(); len(text) > 300 || strings.Contains(text, "TAIL-MARKER") {
				t.Errorf("error text not bounded: %d bytes", len(text))
			}
		})
	}
}
