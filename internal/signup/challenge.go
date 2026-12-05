// Package signup is the self-registration flow of a publisher instance
// (ADR-089): a bot challenge, a mailer, and the service behind the
// public signup route.
package signup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// Challenge verifies the bot-challenge token a signup request carries.
type Challenge interface {
	// Verify returns nil when token passes for the client at remoteIP,
	// an error when it does not or the provider cannot be reached.
	Verify(ctx context.Context, token, remoteIP string) error
}

// ErrChallengeFailed is a token the provider rejected.
var ErrChallengeFailed = errors.New("signup: challenge failed")

// Disabled is the default provider: nothing is required.
type Disabled struct{}

// Verify always passes.
func (Disabled) Verify(context.Context, string, string) error { return nil }

// TurnstileURL is Cloudflare Turnstile's server-side verification
// endpoint.
const TurnstileURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"

// Turnstile verifies tokens with Cloudflare Turnstile over plain HTTPS.
type Turnstile struct {
	Secret string
	// URL overrides TurnstileURL (tests).
	URL string
	// Client overrides the HTTP client (tests); nil gets a 5s timeout.
	Client *http.Client
}

// Verify posts the token to siteverify and requires success.
func (t Turnstile) Verify(ctx context.Context, token, remoteIP string) error {
	if strings.TrimSpace(token) == "" {
		return fmt.Errorf("%w: no token", ErrChallengeFailed)
	}
	form := url.Values{"secret": {t.Secret}, "response": {token}}
	if remoteIP != "" {
		form.Set("remoteip", remoteIP)
	}
	endpoint := t.URL
	if endpoint == "" {
		endpoint = TurnstileURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	c := t.Client
	if c == nil {
		c = &http.Client{Timeout: 5 * time.Second}
	}
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("signup: turnstile: %w", err)
	}
	defer resp.Body.Close()
	var out struct {
		Success bool `json:"success"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&out); err != nil {
		return fmt.Errorf("signup: turnstile answer: %w", err)
	}
	if !out.Success {
		return ErrChallengeFailed
	}
	return nil
}

// NewChallenge builds the provider cfg selects.
func NewChallenge(cfg config.ChallengeConfig) (Challenge, error) {
	switch cfg.Provider {
	case "", config.ChallengeDisabled:
		return Disabled{}, nil
	case config.ChallengeTurnstile:
		return Turnstile{Secret: cfg.Secret}, nil
	}
	return nil, fmt.Errorf("signup: unknown challenge provider %q", cfg.Provider)
}
