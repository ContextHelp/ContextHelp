package http

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/federation"
	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// FederationPush handles POST /api/v1/federation/push.
// Accepts bulk objects + edges; applies same dedup logic as LocalPusher.
//
// requirePeer models non-private instances (access != private), where
// the push authenticates like every other request, with an API key, and
// that key must be bound to a principal of kind peer (ADR-079 §1): an
// authenticated owner, person or device is refused with 403
// PEER_REQUIRED, so a device's capture key can never push a whole
// corpus in. The route table already requires write:objects, so the
// peer's roles must grant it. A private instance accepts the push as
// it accepts everything.
//
// A body over federation.max_request_bytes is 413 PAYLOAD_TOO_LARGE,
// read no further: the pusher sends an object over its own request cap
// alone, and fails that object, not the target, on a 413.
//
// An encrypted capture landing on a page that holds a plain set note,
// on an instance whose key is unavailable, is 503 KEY_UNAVAILABLE and
// nothing is stored (service.SealPageNotesFor). A plain note stored on
// such a page while the batch was being stored, that the instance then
// has no key to seal, is 503 KEY_UNAVAILABLE too, saying the batch was
// stored and the note is not sealed: the same push sent again once the
// key is back seals it (service.ErrFederationNoteNotSealed).
//
// Response: 200 OK {"accepted": N} where N = count of newly inserted objects.
func FederationPush(svc *service.Service, requirePeer bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if requirePeer {
			p, ok := authn.FromContext(r.Context())
			if !ok || p.Kind != storage.PrincipalKindPeer {
				WriteError(w, http.StatusForbidden, "PEER_REQUIRED",
					"federation push needs the API key of a peer principal")
				return
			}
		}

		limit := svc.Cfg.Federation.RequestLimit()
		var req federation.FederationPushRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(&req); err != nil {
			if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
				WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", fmt.Sprintf(
					"push body over %d bytes (federation.max_request_bytes)", limit))
				return
			}
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body")
			return
		}

		n, err := svc.FederationAccept(r.Context(), req.Objects, req.Edges, req.Entities)
		// A push carrying an access authority record is refused whole,
		// nothing stored. A plain set note on the page of an incoming
		// encrypted capture could not be sealed, before or after the
		// batch was stored; the answer names no page.
		switch {
		case errors.Is(err, storage.ErrNotAuthority):
			WriteError(w, http.StatusForbidden, CodeNotAuthority, err.Error())
			return
		case errors.Is(err, keys.ErrUnavailable) && errors.Is(err, service.ErrFederationNothingStored):
			WriteError(w, http.StatusServiceUnavailable, "KEY_UNAVAILABLE",
				"an encrypted capture's page holds a plain set note and the key is unavailable to seal it: nothing was stored; push again once the key is back")
			return
		case errors.Is(err, keys.ErrUnavailable) && errors.Is(err, service.ErrFederationNoteNotSealed):
			WriteError(w, http.StatusServiceUnavailable, "KEY_UNAVAILABLE",
				"the batch was stored, but an encrypted capture's page holds a plain set note the key is unavailable to seal, so it is not sealed: push again once the key is back to seal it (objects already stored are not stored twice)")
			return
		}
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}

		WriteJSON(w, http.StatusOK, map[string]int{"accepted": n})
	}
}
