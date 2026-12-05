package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// A signup ticket (ADR-089) is the multi-use counterpart of an invite:
// the owner mints one per registrant group, the blog's signup form
// carries it, and every visitor who verifies an email under it becomes
// a person in the ticket's topic audiences. It is not a secret, since
// it sits in a public page; it only says which topics a signup may
// ask for. Tickets live in the instance's key-value store, hashed like
// every ticket secret; redemption (the emailed verification link) is
// an ordinary single-use invite.

// Approval modes of a signup ticket.
const (
	SignupApprovalAuto   = "auto"
	SignupApprovalManual = "manual"
)

// ErrSignupTicketFull is a signup against a ticket whose pending cap or
// redemption cap is reached. It is not ErrInvalidTicket: the caller
// answers the same 202 either way, but the service logs it.
var ErrSignupTicketFull = errors.New("auth: signup ticket is full")

const signupTicketPrefix = "signup/ticket/"

// SignupTicket is a stored signup ticket. The secret is never stored;
// ID is the first characters of its hash.
type SignupTicket struct {
	ID string `json:"id"`
	// Hash is the full SHA-256 of the secret.
	Hash string `json:"hash"`
	// Group is the registrant group (blog, customers).
	Group string `json:"group"`
	// Topics are the topic slugs a signup under it may join.
	Topics []string `json:"topics"`
	// Approval is auto or manual; empty takes the server default.
	Approval  string    `json:"approval,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	// ExpiresAt is zero for a ticket that does not expire.
	ExpiresAt time.Time `json:"expires_at,omitempty"`
	Revoked   bool      `json:"revoked,omitempty"`
	// MaxPending caps unverified signups held; MaxTotal caps all
	// signups ever taken; zero means no cap of that kind (the service
	// applies its default pending cap).
	MaxPending int `json:"max_pending,omitempty"`
	MaxTotal   int `json:"max_total,omitempty"`
	// Pending counts signups reserved and not yet released; Total
	// counts every reservation.
	Pending int `json:"pending"`
	Total   int `json:"total"`
}

// SignupMint is what Mint takes.
type SignupMint struct {
	Group      string
	Topics     []string
	Approval   string
	TTL        time.Duration
	MaxPending int
	MaxTotal   int
}

// SignupTickets stores signup tickets over a key-value store.
type SignupTickets struct {
	kv  storage.KVStore
	now func() time.Time
	mu  sync.Mutex
}

// NewSignupTickets returns the store over kv; now nil means time.Now.
func NewSignupTickets(kv storage.KVStore, now func() time.Time) *SignupTickets {
	if now == nil {
		now = time.Now
	}
	return &SignupTickets{kv: kv, now: now}
}

// Mint stores a ticket and returns its secret, shown once.
func (s *SignupTickets) Mint(ctx context.Context, m SignupMint) (string, *SignupTicket, error) {
	m.Group = strings.TrimSpace(m.Group)
	switch {
	case m.Group == "":
		return "", nil, errors.New("auth: a signup ticket needs a group")
	case len(m.Topics) == 0:
		return "", nil, errors.New("auth: a signup ticket needs at least one topic")
	case m.Approval != "" && m.Approval != SignupApprovalAuto && m.Approval != SignupApprovalManual:
		return "", nil, fmt.Errorf("auth: approval must be %s or %s", SignupApprovalAuto, SignupApprovalManual)
	case m.TTL < 0 || m.MaxPending < 0 || m.MaxTotal < 0:
		return "", nil, errors.New("auth: ttl and caps must not be negative")
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", nil, fmt.Errorf("auth: signup secret: %w", err)
	}
	secret := base64.RawURLEncoding.EncodeToString(buf)
	hash := storage.TicketHash(secret)
	now := s.now().UTC()
	tk := &SignupTicket{
		ID: hash[:12], Hash: hash, Group: m.Group, Topics: slices.Clone(m.Topics), Approval: m.Approval,
		CreatedAt: now, MaxPending: m.MaxPending, MaxTotal: m.MaxTotal,
	}
	if m.TTL > 0 {
		tk.ExpiresAt = now.Add(m.TTL)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return secret, tk, s.put(ctx, tk)
}

func (s *SignupTickets) put(ctx context.Context, tk *SignupTicket) error {
	b, err := json.Marshal(tk)
	if err != nil {
		return err
	}
	return s.kv.Put(ctx, signupTicketPrefix+tk.Hash, b)
}

func (s *SignupTickets) get(ctx context.Context, hash string) (*SignupTicket, error) {
	b, ok, err := s.kv.Get(ctx, signupTicketPrefix+hash)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, storage.ErrNotFound
	}
	var tk SignupTicket
	if err := json.Unmarshal(b, &tk); err != nil {
		return nil, fmt.Errorf("auth: decode signup ticket: %w", err)
	}
	return &tk, nil
}

// Reserve takes one signup slot under the ticket for secret and returns
// the ticket. An unknown, expired or revoked ticket is ErrInvalidTicket;
// a ticket at a cap is ErrSignupTicketFull.
func (s *SignupTickets) Reserve(ctx context.Context, secret string) (*SignupTicket, error) {
	if secret == "" {
		return nil, ErrInvalidTicket
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tk, err := s.get(ctx, storage.TicketHash(secret))
	if errors.Is(err, storage.ErrNotFound) {
		return nil, ErrInvalidTicket
	}
	if err != nil {
		return nil, err
	}
	if tk.Revoked || (!tk.ExpiresAt.IsZero() && !tk.ExpiresAt.After(s.now())) {
		return nil, ErrInvalidTicket
	}
	if (tk.MaxPending > 0 && tk.Pending >= tk.MaxPending) || (tk.MaxTotal > 0 && tk.Total >= tk.MaxTotal) {
		return nil, ErrSignupTicketFull
	}
	tk.Pending++
	tk.Total++
	return tk, s.put(ctx, tk)
}

// Release gives back a pending slot of ticket id: a verification mail
// that was not sent, or a signup verified or expired.
func (s *SignupTickets) Release(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tk, err := s.byID(ctx, id)
	if err != nil {
		return err
	}
	if tk.Pending > 0 {
		tk.Pending--
	}
	return s.put(ctx, tk)
}

// Revoke ends the ticket with id; unknown is storage.ErrNotFound.
func (s *SignupTickets) Revoke(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tk, err := s.byID(ctx, id)
	if err != nil {
		return err
	}
	tk.Revoked = true
	return s.put(ctx, tk)
}

func (s *SignupTickets) byID(ctx context.Context, id string) (*SignupTicket, error) {
	if len(id) < 8 {
		return nil, storage.ErrNotFound
	}
	keys, err := s.kv.List(ctx, signupTicketPrefix+id)
	if err != nil {
		return nil, err
	}
	if len(keys) != 1 {
		return nil, storage.ErrNotFound
	}
	return s.get(ctx, strings.TrimPrefix(keys[0], signupTicketPrefix))
}

// List returns every ticket, oldest first. The secret is not stored, so
// it is never listed.
func (s *SignupTickets) List(ctx context.Context) ([]*SignupTicket, error) {
	keys, err := s.kv.List(ctx, signupTicketPrefix)
	if err != nil {
		return nil, err
	}
	out := make([]*SignupTicket, 0, len(keys))
	for _, k := range keys {
		tk, err := s.get(ctx, strings.TrimPrefix(k, signupTicketPrefix))
		if err != nil {
			return nil, err
		}
		out = append(out, tk)
	}
	slices.SortFunc(out, func(a, b *SignupTicket) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out, nil
}

// SignupTicketInfo is a ticket as listed: everything but the hash.
type SignupTicketInfo struct {
	ID         string     `json:"id"`
	Group      string     `json:"group"`
	Topics     []string   `json:"topics"`
	Approval   string     `json:"approval,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	Revoked    bool       `json:"revoked,omitempty"`
	MaxPending int        `json:"max_pending,omitempty"`
	MaxTotal   int        `json:"max_total,omitempty"`
	Pending    int        `json:"pending"`
	Total      int        `json:"total"`
}

// Info is the listing form of the ticket.
func (t *SignupTicket) Info() SignupTicketInfo {
	i := SignupTicketInfo{
		ID: t.ID, Group: t.Group, Topics: t.Topics, Approval: t.Approval, CreatedAt: t.CreatedAt, Revoked: t.Revoked,
		MaxPending: t.MaxPending, MaxTotal: t.MaxTotal, Pending: t.Pending, Total: t.Total,
	}
	if !t.ExpiresAt.IsZero() {
		e := t.ExpiresAt
		i.ExpiresAt = &e
	}
	return i
}
