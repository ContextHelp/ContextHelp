package signup

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// Mailer sends one plain-text message.
type Mailer interface {
	Send(ctx context.Context, to, subject, body string) error
}

// SMTP sends through the relay of server.auth.links.email. The
// standard library's SendMail upgrades to TLS when the server offers
// STARTTLS and authenticates only over TLS or to localhost.
type SMTP struct {
	cfg config.MailerConfig
	// send is smtp.SendMail; tests replace it.
	send func(addr string, a smtp.Auth, from string, to []string, msg []byte) error
}

// NewSMTP returns the relay mailer for cfg.
func NewSMTP(cfg config.MailerConfig) (*SMTP, error) {
	if !cfg.Configured() {
		return nil, errors.New("signup: the mail relay needs host and from")
	}
	if _, err := mail.ParseAddress(cfg.From); err != nil {
		return nil, fmt.Errorf("signup: from: %w", err)
	}
	return &SMTP{cfg: cfg, send: smtp.SendMail}, nil
}

// Send mails body to the address to. Header values may not carry line
// breaks.
func (m *SMTP) Send(_ context.Context, to, subject, body string) error {
	rcpt, err := mail.ParseAddress(to)
	if err != nil {
		return fmt.Errorf("signup: recipient: %w", err)
	}
	from, err := mail.ParseAddress(m.cfg.From)
	if err != nil {
		return err
	}
	for _, v := range []string{subject, rcpt.Address, from.String()} {
		if strings.ContainsAny(v, "\r\n") {
			return errors.New("signup: header value with a line break")
		}
	}
	port := m.cfg.Port
	if port == 0 {
		port = 587
	}
	var auth smtp.Auth
	if m.cfg.Username != "" {
		auth = smtp.PlainAuth("", m.cfg.Username, m.cfg.Password, m.cfg.Host)
	}
	msg := "From: " + from.String() + "\r\nTo: " + rcpt.Address + "\r\nSubject: " + subject +
		"\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" +
		strings.ReplaceAll(body, "\n", "\r\n") + "\r\n"
	return m.send(m.cfg.Host+":"+strconv.Itoa(port), auth, from.Address, []string{rcpt.Address}, []byte(msg))
}
