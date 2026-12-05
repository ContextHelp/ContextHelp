package signup

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/smtp"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

func TestTurnstileVerify(t *testing.T) {
	var got url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		got = r.PostForm
		w.Header().Set("Content-Type", "application/json")
		if r.PostForm.Get("response") == "good" {
			_, _ = w.Write([]byte(`{"success":true}`))
			return
		}
		_, _ = w.Write([]byte(`{"success":false,"error-codes":["invalid-input-response"]}`))
	}))
	defer srv.Close()
	ts := Turnstile{Secret: "s3cret", URL: srv.URL}
	ctx := context.Background()

	require.NoError(t, ts.Verify(ctx, "good", "203.0.113.9"))
	assert.Equal(t, "s3cret", got.Get("secret"))
	assert.Equal(t, "203.0.113.9", got.Get("remoteip"))

	assert.ErrorIs(t, ts.Verify(ctx, "bad", ""), ErrChallengeFailed)
	assert.ErrorIs(t, ts.Verify(ctx, "  ", ""), ErrChallengeFailed, "no token, no call")

	srv.Close()
	assert.Error(t, ts.Verify(ctx, "good", ""), "an unreachable provider refuses")
}

func TestNewChallenge(t *testing.T) {
	c, err := NewChallenge(config.ChallengeConfig{})
	require.NoError(t, err)
	assert.IsType(t, Disabled{}, c)
	require.NoError(t, c.Verify(context.Background(), "", ""))

	c, err = NewChallenge(config.ChallengeConfig{Provider: "turnstile", Secret: "x"})
	require.NoError(t, err)
	assert.IsType(t, Turnstile{}, c)

	_, err = NewChallenge(config.ChallengeConfig{Provider: "recaptcha"})
	assert.Error(t, err)
}

func TestSMTPSendBuildsMessageAndRefusesInjection(t *testing.T) {
	m, err := NewSMTP(config.MailerConfig{Host: "smtp.example.net", Port: 2525, Username: "u", Password: "p", From: "Pub <noreply@example.net>"})
	require.NoError(t, err)
	var addr, from string
	var to []string
	var msg string
	m.send = func(a string, _ smtp.Auth, f string, t []string, b []byte) error {
		addr, from, to, msg = a, f, t, string(b)
		return nil
	}
	require.NoError(t, m.Send(context.Background(), "ann@example.org", "Confirm", "line one\nline two"))
	assert.Equal(t, "smtp.example.net:2525", addr)
	assert.Equal(t, "noreply@example.net", from)
	assert.Equal(t, []string{"ann@example.org"}, to)
	assert.Contains(t, msg, "Subject: Confirm\r\n")
	assert.Contains(t, msg, "line one\r\nline two")

	assert.Error(t, m.Send(context.Background(), "ann@example.org", "x\r\nBcc: evil@example.org", "b"))
	assert.Error(t, m.Send(context.Background(), "not an address", "x", "b"))
	assert.False(t, strings.Contains(msg, "Bcc"))

	_, err = NewSMTP(config.MailerConfig{})
	assert.Error(t, err)
}
