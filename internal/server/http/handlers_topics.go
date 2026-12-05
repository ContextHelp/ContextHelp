package http

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/topics"
)

// EventSignupTicketMinted is the audit entry of a minted signup ticket;
// like an invite's, it never carries the secret.
const EventSignupTicketMinted = "share.signup_ticket.minted"

// TopicConfig is what the topic routes need of server.topics.
type TopicConfig struct {
	// Groups maps each declared topic slug to the registrant groups
	// whose tickets may carry it.
	Groups map[string][]string
	// DefaultApproval is the approval of a ticket that sets none.
	DefaultApproval string
	// DefaultMaxPending is the pending cap of a ticket that sets none.
	DefaultMaxPending int
}

// topicRoutes serve the owner's signup tickets and a reader's own
// subscriptions (ADR-089).
type topicRoutes struct {
	tickets *authn.SignupTickets
	cfg     TopicConfig
	sharing storage.SharingStore
	reg     storage.AuthStore
	share   *shareRoutes
	changes changeLog
}

func newTopicRoutes(rc RouterConfig, sh *shareRoutes) *topicRoutes {
	return &topicRoutes{
		tickets: rc.SignupTickets, cfg: rc.Topics, sharing: rc.Sharing, reg: rc.Registry, share: sh,
		changes: changeLog{rc.AuditLog},
	}
}

// enabled reports whether this instance declares topics.
func (t *topicRoutes) enabled() bool {
	return t.tickets != nil && len(t.cfg.Groups) > 0 && t.sharing != nil && t.reg != nil
}

// on answers 404 as for a path never mounted while no topics are
// declared, after the route's scope check (a Gate would answer ahead of
// it).
func (t *topicRoutes) on(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !t.enabled() {
			WriteError(w, http.StatusNotFound, CodeNotFound, "resource not found")
			return
		}
		h(w, r)
	})
}

type signupTicketRequest struct {
	Group      string   `json:"group"`
	Topics     []string `json:"topics"`
	Approval   string   `json:"approval"`
	ExpiresIn  int      `json:"expires_in"`
	MaxPending int      `json:"max_pending"`
	MaxTotal   int      `json:"max_total"`
}

type signupTicketResponse struct {
	// Ticket is the secret the blog form carries; shown once.
	Ticket string `json:"ticket,omitempty"`
	authn.SignupTicketInfo
}

// MintSignupTicket handles POST /api/v1/share/signup-tickets: the
// owner's alone, like an invite.
func (t *topicRoutes) MintSignupTicket(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !guardInviteDelivery(w, r) {
		return
	}
	var req signupTicketRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, maxExchangeBody)).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON")
		return
	}
	if req.ExpiresIn < 0 {
		WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "expires_in must be positive")
		return
	}
	req.Group = strings.TrimSpace(req.Group)
	for _, slug := range req.Topics {
		groups, ok := t.cfg.Groups[slug]
		switch {
		case !ok:
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "topic "+slug+" is not declared in server.topics")
			return
		case !slices.Contains(groups, req.Group):
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "topic "+slug+" is not open to group "+req.Group)
			return
		}
	}
	if req.MaxPending == 0 {
		req.MaxPending = t.cfg.DefaultMaxPending
	}
	approval := req.Approval
	if approval == "" {
		approval = t.cfg.DefaultApproval
	}
	secret, tk, err := t.tickets.Mint(r.Context(), authn.SignupMint{
		Group: req.Group, Topics: req.Topics, Approval: approval,
		TTL: time.Duration(req.ExpiresIn) * time.Second, MaxPending: req.MaxPending, MaxTotal: req.MaxTotal,
	})
	if err != nil {
		if strings.HasPrefix(err.Error(), "auth: ") {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", strings.TrimPrefix(err.Error(), "auth: "))
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not mint a signup ticket")
		return
	}
	t.changes.record(r, EventSignupTicketMinted, map[string]any{"ticket_id": tk.ID, "group": tk.Group, "topics": tk.Topics, "approval": tk.Approval})
	WriteJSON(w, http.StatusCreated, signupTicketResponse{Ticket: secret, SignupTicketInfo: tk.Info()})
}

// ListSignupTickets handles GET /api/v1/share/signup-tickets.
func (t *topicRoutes) ListSignupTickets(w http.ResponseWriter, r *http.Request) {
	list, err := t.tickets.List(r.Context())
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not list signup tickets")
		return
	}
	out := make([]authn.SignupTicketInfo, len(list))
	for i, tk := range list {
		out[i] = tk.Info()
	}
	WriteJSON(w, http.StatusOK, map[string]any{"data": out})
}

// RevokeSignupTicket handles DELETE /api/v1/share/signup-tickets/{id}.
func (t *topicRoutes) RevokeSignupTicket(w http.ResponseWriter, r *http.Request) {
	switch err := t.tickets.Revoke(r.Context(), chi.URLParam(r, "id")); {
	case errors.Is(err, storage.ErrNotFound):
		WriteError(w, http.StatusNotFound, CodeNotFound, "no such signup ticket")
	case err != nil:
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not revoke the signup ticket")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// ListSubscriptions handles GET /api/v1/self/subscriptions: the topics
// the caller is a member of.
func (t *topicRoutes) ListSubscriptions(w http.ResponseWriter, r *http.Request) {
	p := caller(r)
	members, err := t.sharing.Audiences().ListMemberships(r.Context(), p.ID, time.Now())
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not list subscriptions")
		return
	}
	out := []string{}
	for _, m := range members {
		a, err := t.sharing.Audiences().Get(r.Context(), m.AudienceID)
		if err == nil && strings.HasPrefix(a.Name, topics.Prefix) {
			out = append(out, strings.TrimPrefix(a.Name, topics.Prefix))
		}
	}
	slices.Sort(out)
	WriteJSON(w, http.StatusOK, map[string]any{"topics": out})
}

// Unsubscribe handles DELETE /api/v1/self/subscriptions/{topic}: the
// caller leaves the topic's audience. It only narrows the caller's own
// view, so it applies at once and is audited like any member removal.
func (t *topicRoutes) Unsubscribe(w http.ResponseWriter, r *http.Request) {
	if t.share == nil || t.share.svc == nil {
		WriteError(w, http.StatusNotFound, CodeNotFound, "this instance has no sharing registry")
		return
	}
	id, err := topics.AudienceID(r.Context(), t.sharing, chi.URLParam(r, "topic"))
	if err != nil {
		writeRegistryError(w, err, "topic")
		return
	}
	p := caller(r)
	members, err := t.sharing.Audiences().ListMemberships(r.Context(), p.ID, time.Now())
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not read memberships")
		return
	}
	if !slices.ContainsFunc(members, func(m *storage.AudienceMember) bool { return m.AudienceID == id }) {
		WriteError(w, http.StatusNotFound, CodeNotFound, "you are not subscribed to this topic")
		return
	}
	if _, err := t.share.svc.Direct(r.Context(), p, sharing.MemberRemove{AudienceID: id, PrincipalID: p.ID}); err != nil {
		writeChangeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// DeleteSelf handles DELETE /api/v1/self: the caller revokes its own
// principal, ending its keys and sessions and its memberships' effect.
// The owner cannot.
func (t *topicRoutes) DeleteSelf(w http.ResponseWriter, r *http.Request) {
	p := caller(r)
	if p.IsOwner() {
		WriteError(w, http.StatusForbidden, "FORBIDDEN", "the owner cannot delete itself")
		return
	}
	if err := t.reg.Principals().Revoke(r.Context(), p.ID, time.Now().UTC()); err != nil {
		writeRegistryError(w, err, "principal")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
