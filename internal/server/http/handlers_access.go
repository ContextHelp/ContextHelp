package http

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/bosaccess"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// accessBodyLimit bounds an access set body.
const accessBodyLimit = 64 << 20

// AccessReceiver is the access state an external authority provisions: the
// peer side of bos.access/v1 (internal/bosaccess.Peer).
type AccessReceiver interface {
	Apply(bosaccess.Set) (bosaccess.Ack, error)
	State() bosaccess.Report
	Profile() bosaccess.Profile
	Scope() string
}

// accessStatus is the HTTP status of each error code of the contract.
var accessStatus = map[string]int{
	bosaccess.CodeEpochStale:     http.StatusConflict,
	bosaccess.CodeBaseEpoch:      http.StatusConflict,
	bosaccess.CodeDigestMismatch: http.StatusUnprocessableEntity,
	bosaccess.CodeSetInvalid:     http.StatusBadRequest,
	bosaccess.CodeUnavailable:    http.StatusServiceUnavailable,
	"scope_unknown":              http.StatusNotFound,
	"forbidden":                  http.StatusForbidden,
}

type accessError struct {
	Code         string `json:"code"`
	Message      string `json:"message"`
	AppliedEpoch *int64 `json:"applied_epoch,omitempty"`
}

func writeAccessError(w http.ResponseWriter, err error) {
	var ae *bosaccess.Error
	if !errors.As(err, &ae) {
		ae = &bosaccess.Error{Code: bosaccess.CodeUnavailable, Message: err.Error()}
	}
	status, ok := accessStatus[ae.Code]
	if !ok {
		status = http.StatusBadRequest
	}
	body := accessError{Code: ae.Code, Message: ae.Message}
	if ae.AppliedEpoch > 0 {
		body.AppliedEpoch = &ae.AppliedEpoch
	}
	WriteJSON(w, status, body)
}

// accessRoutes serves the routes bos calls to provision access
// (bos.access/v1): PUT replaces the set of the scope, PATCH applies a delta,
// GET .../state says what is held, and the profile is served for the
// handshake. On a non-private instance the caller is a principal of kind
// peer, as for the federation push; a private instance accepts its owner.
type accessRoutes struct {
	rc  RouterConfig
	rcv AccessReceiver
}

// route mounts a provisioning route: guard behind a receipt. A caller
// that is not the owner (the guard then refuses it unless it is the
// configured authority) leaves one read audit entry (ADR-080 §9) with
// authn and the guard's decision as route_access: these routes answer
// about the caller's own provisioning, not a viewer's rows, so no
// response filtering applies and no share-policy or backstop check is
// recorded. The access semantics are the guard's, unchanged.
func (a accessRoutes) route(method, pattern string, next http.HandlerFunc) http.HandlerFunc {
	guarded := a.guard(next)
	route := routeKey(method, "/bos/v1"+pattern)
	return func(w http.ResponseWriter, r *http.Request) {
		v, ok := sharing.FromContext(r.Context())
		if ok && v.IsUnrestricted() {
			guarded(w, r)
			return
		}
		rcpt := sharing.NewReceipt(operationFor(r, route, v))
		if rcpt.Elevated() {
			// A steward elevation reads under its grant and nothing
			// else: it is never the authority. Recorded durably, then
			// refused; the guard never runs.
			rcpt.Refuse(sharing.CheckRouteAccess, sharing.ReasonNotAuthority)
			if err := rcpt.Commit(r.Context(), a.rc.Audit); err != nil {
				writeAuditUnavailable(w, nil)
				return
			}
			writeAccessError(w, &bosaccess.Error{Code: "forbidden", Message: "not the access authority"})
			return
		}
		defer func() {
			if err := rcpt.Finish(a.rc.Audit); err != nil {
				logFailure(r.Context(), slog.LevelWarn, "audit: entry committed after the answer failed", codeAuditNotRecorded,
					logRoute(r), err)
			}
		}()
		guarded(w, r.WithContext(sharing.WithReceipt(r.Context(), rcpt)))
	}
}

// guard admits only the one authority configured: provisioning is bound to
// the principal named by sharing.authority.principal (a peer principal) and
// to the scope named by sharing.authority.scope. Unconfigured, it refuses
// everything: no caller claims a scope by being first.
func (a accessRoutes) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rcpt := sharing.ReceiptFrom(r.Context())
		switch authorityOf(r.Context(), a.rc) {
		case authorityUnconfigured:
			rcpt.Refuse(sharing.CheckRouteAccess, sharing.ReasonAuthorityUnconfigured)
			writeAccessError(w, &bosaccess.Error{Code: "forbidden", Message: "access provisioning is not configured"})
			return
		case authorityOther:
			rcpt.Refuse(sharing.CheckRouteAccess, sharing.ReasonNotAuthority)
			writeAccessError(w, &bosaccess.Error{Code: "forbidden", Message: "access provisioning is for the configured authority only"})
			return
		}
		rcpt.Pass(sharing.CheckRouteAccess, sharing.ReasonAuthorityMatched)
		next(w, r)
	}
}

// authorityCheck is what authorityOf says of a caller.
type authorityCheck int

const (
	// authorityUnconfigured: no authority is bound, so no caller is it.
	authorityUnconfigured authorityCheck = iota
	// authorityOther: an authority is bound and the caller is not it.
	authorityOther
	// authorityMatched: the caller is the bound authority.
	authorityMatched
)

// authorityOf decides whether the caller of ctx is the one access
// authority configured: the peer principal named by
// sharing.authority.principal, with sharing.authority.scope set. A
// private instance (no authentication) accepts its owner. The access
// guard and markAuthority both decide by it, so the routes outside the
// access mount recognise the same caller as the authority and no other.
func authorityOf(ctx context.Context, rc RouterConfig) authorityCheck {
	if rc.AccessPrincipal == "" || rc.AccessScope == "" {
		return authorityUnconfigured
	}
	if rc.Auth == nil {
		return authorityMatched
	}
	p, ok := authn.FromContext(ctx)
	if !ok || p.Kind != storage.PrincipalKindPeer || p.ID != rc.AccessPrincipal {
		return authorityOther
	}
	return authorityMatched
}

// markAuthority marks the request's context as acting for the access
// authority when its caller is the configured authority (authorityOf),
// so the service honors the authority's source on the hold and erase
// routes. A source named in the request never marks it.
func markAuthority(rc RouterConfig) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if authorityOf(r.Context(), rc) == authorityMatched {
				r = r.WithContext(service.WithAuthority(r.Context()))
			}
			next.ServeHTTP(w, r)
		})
	}
}

// scopeOK reports whether the business of the path is the configured scope:
// the part of its address after the last slash.
func (a accessRoutes) scopeOK(business string) bool {
	s := a.rc.AccessScope
	return business != "" && s[strings.LastIndex(s, "/")+1:] == business
}

func (a accessRoutes) apply(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, accessBodyLimit))
	if err != nil {
		writeAccessError(w, &bosaccess.Error{Code: bosaccess.CodeSetInvalid, Message: "body unreadable or too large"})
		return
	}
	set, err := bosaccess.ParseSet(raw)
	if err != nil {
		a.audit(r, bosaccess.Set{}, bosaccess.Ack{}, err)
		writeAccessError(w, err)
		return
	}
	business := chi.URLParam(r, "business")
	if !a.scopeOK(business) || set.Scope != a.rc.AccessScope {
		err := &bosaccess.Error{Code: "scope_unknown", Message: "the peer is not bound to that scope"}
		a.audit(r, set, bosaccess.Ack{}, err)
		writeAccessError(w, err)
		return
	}
	if (r.Method == http.MethodPut) != (set.Mode == bosaccess.ModeFull) {
		err := &bosaccess.Error{Code: bosaccess.CodeSetInvalid, Message: "PUT carries a full set, PATCH a delta"}
		a.audit(r, set, bosaccess.Ack{}, err)
		writeAccessError(w, err)
		return
	}
	ack, err := a.rcv.Apply(set)
	a.audit(r, set, ack, err)
	if err != nil {
		writeAccessError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, ack)
}

func (a accessRoutes) state(w http.ResponseWriter, r *http.Request) {
	if !a.scopeOK(chi.URLParam(r, "business")) {
		writeAccessError(w, &bosaccess.Error{Code: "scope_unknown", Message: "the peer holds nothing for that scope"})
		return
	}
	WriteJSON(w, http.StatusOK, a.rcv.State())
}

// audit records what bos sent and what ctxt answered; never the content of a
// set, only counts and ids of the refusal.
func (a accessRoutes) audit(r *http.Request, set bosaccess.Set, ack bosaccess.Ack, err error) {
	if a.rc.AuditLog == nil {
		return
	}
	actor := storage.OwnerPrincipal
	if p, ok := authn.FromContext(r.Context()); ok {
		actor = p.ID
	}
	payload := map[string]any{"epoch": set.Epoch, "mode": set.Mode, "digest": set.Digest,
		"grants": len(set.Grants), "record_access": len(set.RecordAccess)}
	event := "access.applied"
	if err != nil {
		event = "access.refused"
		var ae *bosaccess.Error
		if errors.As(err, &ae) {
			payload["code"] = ae.Code
		}
	} else {
		payload["state"] = ack.State
		payload["unrepresentable"] = len(ack.Unrepresentable)
		if ack.RecordAccess != nil {
			payload["unrepresentable_entries"] = len(ack.RecordAccess.Unrepresentable)
		}
	}
	_ = a.rc.AuditLog.Append(r.Context(), &storage.AuditEntry{
		ID: storage.NewULID(), EventType: event, Actor: actor, Payload: payload, CreatedAt: time.Now().UTC(),
	})
}

func (a accessRoutes) profile(w http.ResponseWriter, _ *http.Request) {
	WriteJSON(w, http.StatusOK, a.rcv.Profile())
}
