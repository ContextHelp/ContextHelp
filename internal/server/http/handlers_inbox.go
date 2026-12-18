package http

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/ideacrafterslabs/ctxt/internal/mentions"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// CaptureInbox handles POST /api/v1/inbox.
func CaptureInbox(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Content      string     `json:"content"`
			Type         string     `json:"type"`
			Source       string     `json:"source"`
			InboxNote    string     `json:"inbox_note"`
			Hints        []string   `json:"hints"`
			Mentions     []string   `json:"mentions"`
			Profile      string     `json:"profile"`
			ExpiresAt    *time.Time `json:"expires_at,omitempty"`
			ExpiryScope  string     `json:"expiry_scope,omitempty"`
			Encrypt      bool       `json:"encrypt,omitempty"`
			EncryptScope string     `json:"encrypt_scope,omitempty"`
			// IdempotencyKey dedupes a retried note as on the capture
			// bodies: a replay answers the first note, 201 again.
			IdempotencyKey string `json:"idempotency_key,omitempty"`
			Stance         string `json:"stance,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body")
			return
		}
		// Support form encoding from PWA Web Share Target.
		if req.Content == "" {
			req.Content = r.FormValue("content")
			if req.Content == "" {
				req.Content = r.FormValue("text")
			}
		}
		if req.Content == "" {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "content is required")
			return
		}
		captureReq := service.InboxCaptureRequest{
			Content:      req.Content,
			Type:         req.Type,
			Source:       req.Source,
			InboxNote:    req.InboxNote,
			Hints:        req.Hints,
			Mentions:     mentions.ParseSlice(req.Mentions),
			Profile:      req.Profile,
			ExpiresAt:    req.ExpiresAt,
			ExpiryScope:  req.ExpiryScope,
			Encrypt:      req.Encrypt,
			EncryptScope: req.EncryptScope,

			IdempotencyKey: req.IdempotencyKey,
			Stance:         req.Stance,
		}
		obj, err := svc.CaptureToInbox(r.Context(), captureReq)
		if err != nil {
			inboxErrors.write(w, r, err)
			return
		}
		WriteJSON(w, http.StatusCreated, obj)
	}
}

// ListInbox handles GET /api/v1/inbox.
func ListInbox(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit <= 0 {
			limit = 20
		}
		offset, _ := strconv.Atoi(q.Get("offset"))

		filter := service.InboxFilter{
			Limit:  limit,
			Offset: offset,
		}
		if b := q.Get("before"); b != "" {
			if t, err := time.Parse(time.RFC3339, b); err == nil {
				filter.Before = t
			}
		}
		if a := q.Get("after"); a != "" {
			if t, err := time.Parse(time.RFC3339, a); err == nil {
				filter.After = t
			}
		}

		items, total, err := svc.ListInbox(r.Context(), filter)
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
	}
}

// inboxQueueParams are the parameters GET /inbox/queue takes.
var inboxQueueParams = []string{"pending", "failed", "raw", "limit", "offset"}

const defaultInboxQueueLimit = 50

// ListInboxQueue handles GET /api/v1/inbox/queue: pending and running
// jobs, failed jobs and raw (unenriched) objects in one view. pending,
// failed and raw select categories; none selects all three.
func ListInboxQueue(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if perr := checkParams(q, inboxQueueParams); perr != nil {
			writeParamError(w, perr)
			return
		}
		var f service.InboxQueueFilter
		for _, p := range []struct {
			name string
			dst  *bool
		}{{"pending", &f.Pending}, {"failed", &f.Failed}, {"raw", &f.Raw}} {
			v, perr := boolParam(q, p.name)
			if perr != nil {
				writeParamError(w, perr)
				return
			}
			*p.dst = v
		}
		var perr *paramError
		if f.Limit, perr = intParam(q, "limit", defaultInboxQueueLimit, 1, 0); perr != nil {
			writeParamError(w, perr)
			return
		}
		if f.Offset, perr = intParam(q, "offset", 0, 0, 0); perr != nil {
			writeParamError(w, perr)
			return
		}

		items, total, err := svc.ListInboxQueue(r.Context(), f)
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}
		if items == nil {
			items = []*service.InboxQueueItem{}
		}
		WriteJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
	}
}

// boolParam parses true or false; an absent parameter is false.
func boolParam(q url.Values, name string) (bool, *paramError) {
	switch v := q.Get(name); v {
	case "", strconv.FormatBool(false):
		return false, nil
	case strconv.FormatBool(true):
		return true, nil
	default:
		return false, badParam(name, "%s must be true or false", name)
	}
}

// ClearInbox handles POST /api/v1/inbox/clear: every inbox item is
// discarded, and the response reports how many.
func ClearInbox(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		n, err := svc.ClearInbox(r.Context())
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]int{"cleared": n})
	}
}

// writeInboxItemError answers a failed triage or discard of id: 404
// NOT_FOUND when id is not an inbox item (whatever else it may be), 500
// otherwise.
func writeInboxItemError(w http.ResponseWriter, id string, err error) {
	if errors.Is(err, storage.ErrNotFound) {
		WriteError(w, http.StatusNotFound, CodeNotFound, "no inbox item "+id)
		return
	}
	WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
}

// TriageInbox handles POST /api/v1/inbox/{id}/triage. Only an inbox
// item can be triaged; anything else is a 404.
func TriageInbox(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		var req service.TriageRequest
		if err := decodeOptionalBody(r, &req); err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body")
			return
		}

		jobID, err := svc.TriageInbox(r.Context(), id, req)
		if err != nil {
			if writeAdmissionRefusal(w, err) {
				return
			}
			writeInboxItemError(w, id, err)
			return
		}
		WriteJSON(w, http.StatusOK, map[string]string{"job_id": jobID})
	}
}

// DiscardInbox handles POST /api/v1/inbox/{id}/discard. Only an inbox
// item can be discarded; anything else is a 404.
func DiscardInbox(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		if err := svc.DiscardInbox(r.Context(), id); err != nil {
			writeInboxItemError(w, id, err)
			return
		}
		WriteJSON(w, http.StatusNoContent, nil)
	}
}

// ManifestJSON serves the PWA web app manifest at /manifest.json (Web Share Target support).
func ManifestJSON() http.HandlerFunc {
	const manifest = `{
  "name": "ctxt — Knowledge Management",
  "short_name": "ctxt",
  "description": "Local-first knowledge management interface",
  "start_url": "/ui",
  "display": "standalone",
  "orientation": "any",
  "theme_color": "#1a2332",
  "background_color": "#fdfcf9",
  "icons": [
    {"src": "/ui/icons/icon-192.png", "sizes": "192x192", "type": "image/png", "purpose": "maskable any"},
    {"src": "/ui/icons/icon-512.png", "sizes": "512x512", "type": "image/png", "purpose": "maskable any"}
  ],
  "categories": ["productivity", "utilities"],
  "share_target": {
    "action": "/api/v1/inbox",
    "method": "POST",
    "enctype": "application/x-www-form-urlencoded",
    "params": {"title": "title", "text": "text", "url": "url"}
  }
}`
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/manifest+json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(manifest)) //nolint:errcheck
	}
}

// inboxErrors is POST /inbox's error table.
var inboxErrors = errorTable{code: "INTERNAL_ERROR", rules: []errorRule{
	ownerOnlyFieldRule,
	{name: "ErrInvalidSubmission", is: []error{service.ErrInvalidSubmission}, status: http.StatusBadRequest, code: "INVALID_REQUEST"},
	{name: "ErrIdempotencyKeyConflict", is: []error{service.ErrIdempotencyKeyConflict}, status: http.StatusConflict, code: "CONFLICT"},
}}
