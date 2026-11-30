package vision

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	kitllm "hop.top/kit/go/ai/llm"

	"github.com/ideacrafterslabs/ctxt/internal/providers/errtext"
)

// OllamaProvider uses Ollama's API with a multimodal model (set by providers.vision.model).
type OllamaProvider struct {
	endpoint string
	model    string
	client   *http.Client
}

func NewOllamaProvider(endpoint, model string) *OllamaProvider {
	return &OllamaProvider{endpoint: endpoint, model: model}
}

// WithHTTPClient sets the client used for requests; the default is
// http.DefaultClient. Tests inject a recorded-cassette client.
func (p *OllamaProvider) WithHTTPClient(c *http.Client) *OllamaProvider {
	p.client = c
	return p
}

func (p *OllamaProvider) Name() string { return "ollama" }

// Endpoint is the URL the provider calls.
func (p *OllamaProvider) Endpoint() string { return p.endpoint }

// Model is the model the provider calls; provenance on derived text records it.
func (p *OllamaProvider) Model() string { return p.model }

// ollamaGenerateRequest is the request body for Ollama's /api/generate endpoint.
type ollamaGenerateRequest struct {
	Model  string   `json:"model"`
	Prompt string   `json:"prompt"`
	Images []string `json:"images,omitempty"`
	Stream bool     `json:"stream"`
}

// ollamaGenerateResponse is the response from /api/generate.
type ollamaGenerateResponse struct {
	Response        string `json:"response"`
	Done            bool   `json:"done"`
	PromptEvalCount *int   `json:"prompt_eval_count"`
	EvalCount       int    `json:"eval_count"`
}

func (p *OllamaProvider) Analyze(ctx context.Context, imageData []byte, contentType string) (*Result, error) {
	if p.model == "" {
		return nil, fmt.Errorf("ollama vision: %w (set providers.vision.model)", ErrModelNotConfigured)
	}
	b64 := base64.StdEncoding.EncodeToString(imageData)

	reqBody := ollamaGenerateRequest{
		Model:  p.model,
		Prompt: prompt,
		Images: []string{b64},
		Stream: false,
	}

	bodyJSON, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("ollama vision: marshal request: %w", err)
	}

	url := strings.TrimRight(p.endpoint, "/") + "/api/generate"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(bodyJSON))
	if err != nil {
		return nil, fmt.Errorf("ollama vision: create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	client := p.client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ollama vision: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ollama vision: HTTP %d: %s", resp.StatusCode, errtext.Excerpt(resp.Body))
	}

	var ollamaResp ollamaGenerateResponse
	if err := json.NewDecoder(resp.Body).Decode(&ollamaResp); err != nil {
		return nil, fmt.Errorf("ollama vision: decode response: %w", err)
	}

	description, labels := parseResponse(ollamaResp.Response)

	out := &Result{
		Description: description,
		Labels:      labels,
		Confidence:  0.85,
	}
	if n := ollamaResp.PromptEvalCount; n != nil {
		out.Usage = &kitllm.Usage{PromptTokens: *n, CompletionTokens: ollamaResp.EvalCount, TotalTokens: *n + ollamaResp.EvalCount}
	}
	return out, nil
}
