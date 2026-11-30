package vision

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"

	kitllm "hop.top/kit/go/ai/llm"

	"github.com/ideacrafterslabs/ctxt/internal/providers/errtext"
)

// AnthropicProvider analyzes images using the Anthropic Messages API.
type AnthropicProvider struct {
	apiKey string
	model  string
	client *http.Client
}

// NewAnthropicProvider creates an Anthropic vision provider that authenticates with
// apiKey. An empty apiKey makes every request fail; the caller resolves the key.
func NewAnthropicProvider(apiKey, model string) *AnthropicProvider {
	if model == "" {
		model = DefaultAnthropicModel
	}
	return &AnthropicProvider{
		apiKey: apiKey,
		model:  model,
	}
}

// WithHTTPClient returns a copy of the provider that sends requests through c.
func (p *AnthropicProvider) WithHTTPClient(c *http.Client) *AnthropicProvider {
	cp := *p
	cp.client = c
	return &cp
}

func (p *AnthropicProvider) Name() string { return "anthropic" }

// Model is the model the provider calls; provenance on derived text records it.
func (p *AnthropicProvider) Model() string { return p.model }

func (p *AnthropicProvider) Analyze(ctx context.Context, imageData []byte, contentType string) (*Result, error) {
	if p.apiKey == "" {
		return nil, fmt.Errorf("ANTHROPIC_API_KEY not set in the secrets store or environment")
	}

	b64 := base64.StdEncoding.EncodeToString(imageData)

	reqBody := map[string]interface{}{
		"model":      p.model,
		"max_tokens": 1024,
		"messages": []map[string]interface{}{
			{
				"role": "user",
				"content": []map[string]interface{}{
					{
						"type": "image",
						"source": map[string]string{
							"type":       "base64",
							"media_type": contentType,
							"data":       b64,
						},
					},
					{"type": "text", "text": prompt},
				},
			},
		},
	}

	data, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("anthropic vision: marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.anthropic.com/v1/messages", bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("anthropic vision: create request: %w", err)
	}
	req.Header.Set("x-api-key", p.apiKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("Content-Type", "application/json")

	resp, err := clientOr(p.client).Do(req)
	if err != nil {
		return nil, fmt.Errorf("anthropic vision: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("anthropic vision: HTTP %d: %s", resp.StatusCode, errtext.Excerpt(resp.Body))
	}

	var result struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
		Usage *struct {
			InputTokens              int `json:"input_tokens"`
			OutputTokens             int `json:"output_tokens"`
			CacheReadInputTokens     int `json:"cache_read_input_tokens"`
			CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
		} `json:"usage"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("anthropic vision: decode response: %w", err)
	}
	if result.Error != nil {
		return nil, fmt.Errorf("anthropic vision: %s", errtext.Text(result.Error.Message))
	}
	if len(result.Content) == 0 {
		return nil, fmt.Errorf("anthropic vision: no content returned")
	}

	description, labels := parseResponse(result.Content[0].Text)
	out := &Result{
		Description: description,
		Labels:      labels,
		Confidence:  0.90,
	}
	if u := result.Usage; u != nil {
		out.Usage = &kitllm.Usage{
			PromptTokens: u.InputTokens, CompletionTokens: u.OutputTokens,
			CacheReadTokens: u.CacheReadInputTokens, CacheCreationTokens: u.CacheCreationInputTokens,
			TotalTokens: u.InputTokens + u.OutputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens,
		}
	}
	return out, nil
}
