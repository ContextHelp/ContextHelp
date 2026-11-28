// Package vision analyzes images beyond OCR (scene description, labels)
// through a local Ollama model or a hosted API (OpenAI, Anthropic, Gemini,
// OpenRouter).
package vision

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
)

// ErrModelNotConfigured reports a local backend with no model to run.
var ErrModelNotConfigured = errors.New("model not configured")

// Result holds the output of a vision analysis.
type Result struct {
	Description string   // Scene description
	Labels      []string // Detected labels/objects
	Confidence  float64
}

// Provider analyzes image content beyond OCR.
type Provider interface {
	Name() string
	Analyze(ctx context.Context, imageData []byte, contentType string) (*Result, error)
}

// StubProvider returns placeholder analysis.
type StubProvider struct{}

func NewStubProvider() *StubProvider { return &StubProvider{} }

func (p *StubProvider) Name() string { return "stub" }

func (p *StubProvider) Analyze(_ context.Context, _ []byte, _ string) (*Result, error) {
	return &Result{
		Description: "[Vision analysis of image content]",
		Labels:      []string{"image"},
		Confidence:  0.90,
	}, nil
}

// prompt is the shared prompt used by all vision providers.
const prompt = "Describe this image in detail. List the main objects, text, colors, and overall scene. Then list detected labels as a comma-separated list after 'Labels:'."

// parseResponse splits an LLM response into description and labels.
func parseResponse(response string) (string, []string) {
	lower := strings.ToLower(response)
	idx := strings.Index(lower, "labels:")
	if idx < 0 {
		return strings.TrimSpace(response), []string{}
	}

	description := strings.TrimSpace(response[:idx])
	labelsStr := strings.TrimSpace(response[idx+7:])

	var labels []string
	for _, l := range strings.Split(labelsStr, ",") {
		l = strings.TrimSpace(l)
		if l != "" {
			labels = append(labels, l)
		}
	}

	return description, labels
}

// clientOr returns c, or http.DefaultClient when c is nil.
func clientOr(c *http.Client) *http.Client {
	if c == nil {
		return http.DefaultClient
	}
	return c
}

// maxExcerpt bounds how much of an error body is kept in an error message.
const maxExcerpt = 200

// BodyExcerpt is the start of an error body on one line, at most
// maxExcerpt bytes: enough to tell "model not found" from a proxy page,
// not enough to echo content.
func BodyExcerpt(r io.Reader) string {
	b, _ := io.ReadAll(io.LimitReader(r, maxExcerpt))
	return strings.Join(strings.Fields(strings.ToValidUTF8(string(b), "")), " ")
}
