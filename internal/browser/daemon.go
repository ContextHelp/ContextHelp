// Package browser runs and talks to the IBR browser daemon: Manager starts
// it as a subprocess on a loopback port with a per-run token, and Client
// calls its HTTP API to run intent-driven page extraction.
package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// HealthResponse is the IBR daemon health check response.
type HealthResponse struct {
	Status        string `json:"status"`
	Uptime        int    `json:"uptime"`
	PID           int    `json:"pid"`
	ActiveClients int    `json:"activeClients"`
	QueueDepth    int    `json:"queueDepth"`
}

// TokenUsage tracks AI token consumption.
type TokenUsage struct {
	Prompt     int `json:"prompt"`
	Completion int `json:"completion"`
	Total      int `json:"total"`
}

// ExecuteResult is the result of an IBR task execution.
type ExecuteResult struct {
	Extracts   []map[string]any `json:"extracts"`
	TokenUsage TokenUsage       `json:"tokenUsage"`
	// Head is the page's raw head (meta, link, JSON-LD), present only
	// when the task asked for it and the daemon supports it. An older
	// daemon leaves it nil.
	Head *Head `json:"head,omitempty"`
}

// Head is the page head ibr returns beside an extraction: <meta> and
// <link> tags as attribute maps and the JSON-LD script bodies. Error is
// set instead when the daemon could not read the head.
type Head struct {
	URL       string              `json:"url,omitempty"`
	Title     string              `json:"title,omitempty"`
	Meta      []map[string]string `json:"meta,omitempty"`
	Link      []map[string]string `json:"link,omitempty"`
	JSONLD    []HeadJSONLD        `json:"jsonld,omitempty"`
	Truncated bool                `json:"truncated,omitempty"`
	Error     string              `json:"error,omitempty"`
}

// HeadJSONLD is one JSON-LD script body of a Head.
type HeadJSONLD struct {
	Text      string `json:"text"`
	Bytes     int    `json:"bytes,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

// Client communicates with the IBR daemon HTTP API.
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

// NewClient creates a client pointing at an IBR daemon.
func NewClient(baseURL, token string) *Client {
	return &Client{
		baseURL:    baseURL,
		token:      token,
		httpClient: &http.Client{Timeout: 120 * time.Second},
	}
}

// Health checks if the daemon is alive.
func (c *Client) Health(ctx context.Context) (*HealthResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/health", nil)
	if err != nil {
		return nil, fmt.Errorf("browser: build health request: %w", err)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("browser: health check: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("browser: health check returned %d", resp.StatusCode)
	}
	var h HealthResponse
	if err := json.NewDecoder(resp.Body).Decode(&h); err != nil {
		return nil, fmt.Errorf("browser: decode health: %w", err)
	}
	return &h, nil
}

// Execute sends a task prompt to the IBR daemon and returns structured results.
func (c *Client) Execute(ctx context.Context, prompt string) (*ExecuteResult, error) {
	return c.execute(ctx, prompt, false)
}

// ExecuteWithHead is Execute asking the daemon for the page's raw head
// too (the "head" task field, ibr 93e3e40 and later; an older daemon
// ignores it and the result has no Head).
func (c *Client) ExecuteWithHead(ctx context.Context, prompt string) (*ExecuteResult, error) {
	return c.execute(ctx, prompt, true)
}

func (c *Client) execute(ctx context.Context, prompt string, head bool) (*ExecuteResult, error) {
	payload := map[string]any{
		"command": "task",
		"args":    []string{prompt},
	}
	if head {
		payload["head"] = true
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/command", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("browser: build execute request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("browser: execute: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("browser: execute returned %d", resp.StatusCode)
	}

	var result ExecuteResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("browser: decode result: %w", err)
	}
	return &result, nil
}
