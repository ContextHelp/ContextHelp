package http

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Elevation (ADR-083 §3): a steward's browser session reads under one
// grant at a time, and only while elevated. POST stores the grant on
// the session row once the grant passes every check the next request
// will run; from then on the session authenticator names it on every
// request and the request resolves the grant-only viewer. DELETE, the
// idle timeout (steward.elevation_idle) or a request the grant can no
// longer serve ends it; the session lives on. In v1 an API credential
// never elevates.

// reasonBrowserOnly is the refusal reason of an elevation asked with an
// API credential, as the security event records it.
const reasonBrowserOnly = "browser_only"

// reasonElevationActive is the refusal reason of an elevation asked
// while the session is elevated into another grant.
const reasonElevationActive = "elevation_active"

// recordRefusal records a refused elevation into grant id and reports
// whether the caller may answer it; when the entry could not be
// committed the 503 is written and false returned.
func (s *stewardRoutes) recordRefusal(w http.ResponseWriter, r *http.Request, p *authn.Principal, id, reason string) bool {
	if committed, _ := recordRefusedGrant(r, p, id, &sharing.StewardRefusal{Reason: reason}, s.sec, s.audit); !committed {
		writeAuditUnavailable(w, nil)
		return false
	}
	return true
}

// elevationRecord answers an elevation: the grant, the session, the
// matter, when the elevation was last used and when it ends if idle,
// and when the grant itself ends.
type elevationRecord struct {
	GrantID       string    `json:"grant_id"`
	SessionID     string    `json:"session_id"`
	MatterRef     string    `json:"matter_ref,omitempty"`
	ActiveAt      time.Time `json:"active_at"`
	IdleExpiresAt time.Time `json:"idle_expires_at"`
	ExpiresAt     time.Time `json:"expires_at"`
}

// browserSession reports whether p is a web UI browser session this
// router can elevate.
func (s *stewardRoutes) browserSession(p *authn.Principal) bool {
	return s.sessions != nil && p.SessionKind() == authn.SessionKindUI
}

// writeBrowserOnly answers an elevation asked by anything but a web UI
// browser session.
func writeBrowserOnly(w http.ResponseWriter) {
	WriteError(w, http.StatusForbidden, codeElevationBrowserOnly,
		"only a web UI browser session elevates into a steward grant; an API credential never does")
}

// Elevate handles POST /api/v1/steward/grants/{id}/elevate: the
// caller's browser session reads under grant id from its next request.
// The caller must see the grant (404 otherwise) and be its steward, and
// the grant must pass every check of the resolver now (the resolution
// code otherwise); a session elevated into another grant is 409. The
// same grant again refreshes the elevation.
func (s *stewardRoutes) Elevate(w http.ResponseWriter, r *http.Request) {
	ctx, id, p := r.Context(), chi.URLParam(r, "id"), caller(r)
	if !s.browserSession(p) {
		// An API credential never elevates: a refusal like any other,
		// recorded before it is answered.
		if !s.recordRefusal(w, r, p, id, reasonBrowserOnly) {
			return
		}
		writeBrowserOnly(w)
		return
	}
	// A malformed id names no grant that ever existed: nothing to
	// record, and no write for a caller's arbitrary text.
	if !storage.ValidStewardGrantID(id) {
		WriteError(w, http.StatusNotFound, CodeNotFound, "no such steward grant")
		return
	}
	v, err := s.stewards.Get(ctx, id, p)
	if errors.Is(err, storage.ErrNotFound) {
		// Unknown or invisible: recorded, and answered 404 either way,
		// so the answer does not say which.
		if !s.recordRefusal(w, r, p, id, sharing.StewardReasonGrantUnknown) {
			return
		}
		writeStewardError(w, r, err)
		return
	}
	if err != nil {
		writeStewardError(w, r, err)
		return
	}
	if current := p.Meta[authn.MetaStewardGrantID]; current != "" && current != id {
		// One grant at a time (ADR-083 §3): asking for a second is a
		// refused elevation.
		if !s.recordRefusal(w, r, p, id, reasonElevationActive) {
			return
		}
		WriteError(w, http.StatusConflict, codeElevationActive,
			"this session is elevated into another steward grant; end that elevation first")
		return
	}
	if s.svc == nil || s.svc.Viewers() == nil {
		WriteError(w, http.StatusNotFound, CodeNotFound, "resource not found")
		return
	}
	// The check the next request runs, run now: a grant that would be
	// refused is never stored on the session.
	if _, err := s.svc.Viewers().Resolve(ctx, p.ID, p.Kind, p.Meta[authn.MetaIdentityID], sharing.AsSteward(id)); err != nil {
		var refusal *sharing.StewardRefusal
		if errors.As(err, &refusal) {
			committed, _ := recordRefusedGrant(r, p, id, refusal, s.sec, s.audit)
			if !committed {
				writeAuditUnavailable(w, nil)
				return
			}
			writeStewardRefusal(w, p, refusal)
			return
		}
		slog.ErrorContext(ctx, "steward elevation: viewer resolution failed", "principal", p.ID, "request_id", RequestIDFrom(ctx))
		slog.DebugContext(ctx, "steward elevation: viewer resolution failed", "principal", p.ID, "request_id", RequestIDFrom(ctx), "err", err)
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "viewer resolution failed")
		return
	}
	at, err := s.sessions.Elevate(ctx, p, id)
	switch {
	case errors.Is(err, storage.ErrSessionElevated):
		WriteError(w, http.StatusConflict, codeElevationActive,
			"this session is elevated into another steward grant; end that elevation first")
		return
	case errors.Is(err, authn.ErrElevationNeedsSession):
		writeBrowserOnly(w)
		return
	case errors.Is(err, storage.ErrNotFound):
		WriteError(w, http.StatusUnauthorized, "UNAUTHORIZED", "the session ended")
		return
	case err != nil:
		slog.ErrorContext(ctx, "steward elevation failed", "principal", p.ID, "request_id", RequestIDFrom(ctx))
		slog.DebugContext(ctx, "steward elevation failed", "principal", p.ID, "request_id", RequestIDFrom(ctx), "err", err)
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not elevate the session")
		return
	}
	WriteJSON(w, http.StatusOK, elevationRecord{
		GrantID: id, SessionID: p.Meta[authn.MetaSessionID], MatterRef: v.Grant.MatterRef,
		ActiveAt: at, IdleExpiresAt: at.Add(s.sessions.ElevationIdle()), ExpiresAt: v.EffectiveExpiry,
	})
}

// EndElevation handles DELETE /api/v1/steward/grants/{id}/elevate: the
// caller's browser session stops reading under grant id, and its next
// request is the ordinary view. A session not elevated into id is 404.
func (s *stewardRoutes) EndElevation(w http.ResponseWriter, r *http.Request) {
	ctx, id, p := r.Context(), chi.URLParam(r, "id"), caller(r)
	if !s.browserSession(p) {
		writeBrowserOnly(w)
		return
	}
	ended, err := s.sessions.EndElevation(ctx, p, id, authn.ElevationEndedByCaller)
	switch {
	case errors.Is(err, authn.ErrElevationNeedsSession):
		writeBrowserOnly(w)
		return
	case err != nil:
		slog.ErrorContext(ctx, "steward elevation end failed", "principal", p.ID, "request_id", RequestIDFrom(ctx))
		slog.DebugContext(ctx, "steward elevation end failed", "principal", p.ID, "request_id", RequestIDFrom(ctx), "err", err)
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not end the elevation")
		return
	case !ended:
		WriteError(w, http.StatusNotFound, CodeNotFound, "this session is not elevated into that steward grant")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
