package http

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/ideacrafterslabs/ctxt/internal/admission"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// CreateFeed handles feed creation.
func CreateFeed(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			URL    string `json:"url"`
			Format string `json:"format"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body")
			return
		}
		if req.URL == "" {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "url is required")
			return
		}
		if !strings.HasPrefix(req.URL, "http://") && !strings.HasPrefix(req.URL, "https://") {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "url must be a valid http/https URL")
			return
		}

		feed, err := svc.CreateFeed(r.Context(), req.URL, req.Format)
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}

		WriteJSON(w, http.StatusCreated, feed)
	}
}

// ListFeeds returns all feed subscriptions.
func ListFeeds(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		feeds, err := svc.ListFeeds(r.Context(), storage.FeedFilter{
			Status: r.URL.Query().Get("status"),
		})
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"feeds": feeds,
			"total": len(feeds),
		})
	}
}

// SyncFeed triggers a sync job for a feed.
func SyncFeed(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		jobID, err := svc.SyncFeed(r.Context(), id)
		if err != nil {
			if writeAdmissionRefusal(w, err) {
				return
			}
			statusCode := http.StatusInternalServerError
			if strings.Contains(err.Error(), "not found") {
				statusCode = http.StatusNotFound
			}
			WriteError(w, statusCode, "INTERNAL_ERROR", err.Error())
			return
		}
		WriteJSON(w, http.StatusAccepted, map[string]string{"job_id": jobID})
	}
}

// syncAllFeedsErrors is POST /feeds/sync's error table: admission
// refusals (answered by every table) and a generic 500.
var syncAllFeedsErrors = errorTable{code: "INTERNAL_ERROR"}

// SyncAllFeeds triggers sync for all active feeds (ctxt feed sync
// --all). Some feeds admitted and then a refusal: 202 with the jobs,
// not_admitted, not_admitted_code, retry_after_s and Retry-After.
func SyncAllFeeds(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res, err := svc.SyncAllFeeds(r.Context())
		if err != nil {
			syncAllFeedsErrors.write(w, r, err)
			return
		}
		body := map[string]any{"job_ids": res.JobIDs, "count": len(res.JobIDs)}
		if res.Refusal != nil {
			// Some feeds were admitted: 202 with what was left and when
			// to send it again.
			wait, _ := admission.RetryAfter(res.Refusal)
			secs := admission.RetryAfterSeconds(wait)
			body["not_admitted"] = res.NotAdmitted
			body["not_admitted_code"] = CodeRateLimited
			if errors.Is(res.Refusal, admission.ErrOverloaded) {
				body["not_admitted_code"] = CodeOverloaded
			}
			body["retry_after_s"] = secs
			w.Header().Set("Retry-After", strconv.Itoa(secs))
		}
		WriteJSON(w, http.StatusAccepted, body)
	}
}

// DeleteFeed deletes a feed subscription.
func DeleteFeed(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		if err := svc.DeleteFeed(r.Context(), id); err != nil {
			statusCode := http.StatusInternalServerError
			if strings.Contains(err.Error(), "not found") {
				statusCode = http.StatusNotFound
			}
			WriteError(w, statusCode, "INTERNAL_ERROR", err.Error())
			return
		}
		WriteJSON(w, http.StatusNoContent, nil)
	}
}
