package http

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"

	"github.com/ideacrafterslabs/ctxt/internal/signup"
)

// SignupPath is the public signup route (ADR-089 §4): a ceremony beside
// the invite and sign-in-link redemptions, with no auth chain, rate
// limited per client address.
const SignupPath = "/ui/auth/signup"

// signupRoute serves POST SignupPath. Every well-formed request is
// answered 202 with the same body, whether a mail went out or not.
type signupRoute struct {
	svc *signup.Service
	// origins are the browser origins (the blog) allowed to post
	// cross-origin.
	origins []string
}

type signupRequest struct {
	Email          string   `json:"email"`
	Ticket         string   `json:"ticket"`
	Topics         []string `json:"topics"`
	ChallengeToken string   `json:"challenge_token"`
}

// originAllowed applies the cross-origin rule: a browser request
// carries Origin and must be on the list; a request with none (a
// server-side form handler, curl) passes.
func (s *signupRoute) originAllowed(r *http.Request) (origin string, ok bool) {
	origin = r.Header.Get("Origin")
	return origin, origin == "" || slices.Contains(s.origins, origin)
}

func (s *signupRoute) cors(w http.ResponseWriter, origin string) {
	if origin == "" {
		return
	}
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", origin)
	h.Set("Vary", "Origin")
	h.Set("Access-Control-Allow-Methods", "POST, OPTIONS")
	h.Set("Access-Control-Allow-Headers", "Content-Type")
	h.Set("Access-Control-Max-Age", "600")
}

// preflight answers OPTIONS.
func (s *signupRoute) preflight(w http.ResponseWriter, r *http.Request) {
	origin, ok := s.originAllowed(r)
	if !ok {
		WriteError(w, http.StatusForbidden, "CROSS_ORIGIN_REQUEST", "this origin may not sign up here")
		return
	}
	s.cors(w, origin)
	w.WriteHeader(http.StatusNoContent)
}

func (s *signupRoute) post(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	origin, ok := s.originAllowed(r)
	if !ok {
		WriteError(w, http.StatusForbidden, "CROSS_ORIGIN_REQUEST", "this origin may not sign up here")
		return
	}
	s.cors(w, origin)
	var req signupRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, maxExchangeBody)).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON")
		return
	}
	err := s.svc.Request(r.Context(), signup.Request{
		Email: req.Email, Ticket: req.Ticket, Topics: req.Topics,
		ChallengeToken: req.ChallengeToken, RemoteIP: remoteHost(r),
	})
	switch {
	case errors.Is(err, signup.ErrBadRequest):
		WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "a valid email address is required")
	case err != nil:
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not take the signup")
	default:
		WriteJSON(w, http.StatusAccepted, map[string]string{"status": "if the address and ticket are valid, a confirmation link is on its way"})
	}
}
