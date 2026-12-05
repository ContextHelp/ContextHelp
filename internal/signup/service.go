package signup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"slices"
	"strings"
	"sync"
	"time"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/topics"
)

// ErrBadRequest is a request that is malformed whatever the ticket or
// address: it is the only refusal the route reports, since the rest
// would tell a caller which tickets and addresses exist.
var ErrBadRequest = errors.New("signup: bad request")

// Defaults of the abuse controls (ADR-089 §5).
const (
	// EmailCooldown is the wait before a second verification mail goes
	// to one address.
	EmailCooldown = time.Hour
	// InvitePath is the web page the verification link opens.
	InvitePath = "/ui/invite"
)

// Request is one signup.
type Request struct {
	Email string
	// Ticket is the signup ticket the blog form carries.
	Ticket string
	// Topics are the slugs asked for; empty means every topic the
	// ticket carries.
	Topics []string
	// ChallengeToken is the bot-challenge token, when a provider is on.
	ChallengeToken string
	// RemoteIP is the client address, for the challenge provider.
	RemoteIP string
}

// Service takes signups: it checks the controls, holds a slot on the
// ticket and mails a verification link, which is a single-use invite
// into the ticket's topic audiences (or into none, when the ticket
// needs approval).
type Service struct {
	Tickets   *authn.SignupTickets
	Invites   *authn.Tickets
	Sharing   storage.SharingStore
	Mailer    Mailer
	Challenge Challenge
	PublicURL string
	VerifyTTL time.Duration
	// DefaultApproval applies to a ticket that sets none.
	DefaultApproval string
	// MailBudget caps verification mails per hour; zero means unlimited.
	MailBudget int
	Now        func() time.Time

	mu       sync.Mutex
	lastMail map[string]time.Time
	sent     []time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Request takes one signup. It returns ErrBadRequest for a malformed
// request and nil for every other outcome, mail sent or not, so the
// answer does not reveal which tickets and addresses are known.
// Refusals are logged for the operator.
func (s *Service) Request(ctx context.Context, req Request) error {
	addr, err := mail.ParseAddress(strings.TrimSpace(req.Email))
	if err != nil || strings.ContainsAny(req.Email, "\r\n") || addr.Name != "" {
		return fmt.Errorf("%w: email", ErrBadRequest)
	}
	email := strings.ToLower(addr.Address)
	if err := s.Challenge.Verify(ctx, req.ChallengeToken, req.RemoteIP); err != nil {
		slog.WarnContext(ctx, "signup: challenge refused", "err", err)
		return nil
	}
	tk, hold, err := s.Tickets.Reserve(ctx, req.Ticket, s.VerifyTTL)
	if err != nil {
		slog.WarnContext(ctx, "signup: ticket refused", "err", err)
		return nil
	}
	if !s.admit(email) {
		_ = s.Tickets.Release(ctx, hold)
		slog.WarnContext(ctx, "signup: throttled", "email_hash", hash(email))
		return nil
	}
	if err := s.send(ctx, email, tk, req.Topics); err != nil {
		_ = s.Tickets.Release(ctx, hold)
		s.refund(email)
		slog.ErrorContext(ctx, "signup: verification not sent", "email_hash", hash(email), "err", err)
	}
	return nil
}

func (s *Service) send(ctx context.Context, email string, tk *authn.SignupTicket, asked []string) error {
	slugs := tk.Topics
	if len(asked) > 0 {
		for _, a := range asked {
			if !slices.Contains(tk.Topics, a) {
				return fmt.Errorf("topic %q is not on the ticket", a)
			}
		}
		slugs = asked
	}
	approval := tk.Approval
	if approval == "" {
		approval = s.DefaultApproval
	}
	var audiences []string
	if approval == config.ApprovalAuto {
		for _, slug := range slugs {
			id, err := topics.AudienceID(ctx, s.Sharing, slug)
			if err != nil {
				return fmt.Errorf("topic %q: %w", slug, err)
			}
			audiences = append(audiences, id)
		}
	}
	name, _, _ := strings.Cut(email, "@")
	issued, err := s.Invites.MintInvite(ctx, &authn.Principal{ID: storage.OwnerPrincipal}, authn.Invite{
		DisplayName: name, AudienceIDs: audiences, TTL: s.VerifyTTL,
	})
	if err != nil {
		return err
	}
	link := strings.TrimRight(s.PublicURL, "/") + InvitePath + "#t=" + issued.Secret
	body := "Confirm your email to subscribe to " + strings.Join(slugs, ", ") + ".\n\n" + link +
		"\n\nThe link works once and expires in " + s.VerifyTTL.Round(time.Hour).String() +
		". If you did not ask for this, ignore this message.\n"
	if err := s.Mailer.Send(ctx, email, "Confirm your subscription", body); err != nil {
		return err
	}
	return nil
}

// admit spends one of the hour's mails and the address's cooldown, or
// reports that either is out. The ticket is checked first, so a flood
// of bad tickets spends neither.
func (s *Service) admit(email string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastMail == nil {
		s.lastMail = map[string]time.Time{}
	}
	now := s.now()
	for k, t := range s.lastMail {
		if now.Sub(t) >= EmailCooldown {
			delete(s.lastMail, k)
		}
	}
	s.sent = slices.DeleteFunc(s.sent, func(t time.Time) bool { return now.Sub(t) >= time.Hour })
	if _, held := s.lastMail[email]; held {
		return false
	}
	if s.MailBudget > 0 && len(s.sent) >= s.MailBudget {
		return false
	}
	s.lastMail[email] = now
	s.sent = append(s.sent, now)
	return true
}

// refund gives back what admit spent for a mail that was not sent.
func (s *Service) refund(email string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.lastMail, email)
	if n := len(s.sent); n > 0 {
		s.sent = s.sent[:n-1]
	}
}

func hash(email string) string {
	sum := sha256.Sum256([]byte(email))
	return hex.EncodeToString(sum[:6])
}
