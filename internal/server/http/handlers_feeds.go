package http

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/youtube"
)

// feedCreated is the answer to a feed creation: the feed, flat as before,
// the collection created with it, and optional backfill / selective counts.
type feedCreated struct {
	*storage.Feed
	Collection            *storage.Collection          `json:"collection,omitempty"`
	Backfill              *service.FeedBackfillSummary `json:"backfill,omitempty"`
	DryRun                bool                         `json:"dry_run,omitempty"`
	FeedURL               string                       `json:"feed_url,omitempty"`
	Matched               []service.EpisodeMatch       `json:"matched,omitempty"`
	TotalCandidates       int                          `json:"total_candidates,omitempty"`
	DateLookups           int                          `json:"date_lookups,omitempty"`
	DateLookupCapped      bool                         `json:"date_lookup_capped,omitempty"`
	TranscriptUnavailable bool                         `json:"transcript_unavailable,omitempty"`
	Note                  string                       `json:"note,omitempty"`
}

// feedRefusal maps a refused feed or settings request to its HTTP status.
func feedRefusal(err error) (status int, code string, ok bool) {
	switch {
	case errors.Is(err, storage.ErrInvalidSettings),
		errors.Is(err, storage.ErrInvalidCollection),
		errors.Is(err, service.ErrInvalidBackfill),
		errors.Is(err, service.ErrInvalidEpisodesSpec):
		return http.StatusBadRequest, "INVALID_REQUEST", true
	case errors.Is(err, service.ErrAmbiguousCollection):
		return http.StatusConflict, "AMBIGUOUS_COLLECTION", true
	case errors.Is(err, storage.ErrAlreadyExists):
		return http.StatusConflict, "CONFLICT", true
	case errors.Is(err, storage.ErrNotFound), errors.Is(err, youtube.ErrNotFound):
		return http.StatusNotFound, CodeNotFound, true
	case errors.Is(err, youtube.ErrAuthRequired):
		return http.StatusForbidden, "YOUTUBE_AUTH_REQUIRED", true
	case errors.Is(err, youtube.ErrRateLimited):
		return http.StatusTooManyRequests, "RATE_LIMITED", true
	case errors.Is(err, youtube.ErrNetwork):
		return http.StatusBadGateway, "UPSTREAM_NETWORK_ERROR", true
	case errors.Is(err, youtube.ErrYTDLPNotInstalled), errors.Is(err, youtube.ErrYTDLPOutdated):
		return http.StatusServiceUnavailable, "DEPENDENCY_UNAVAILABLE", true
	}
	return 0, "", false
}

// CreateFeed handles feed creation. The optional "settings" object sets the
// feed's collection settings (pipeline, language); "backfill" triggers a
// metadata-only YouTube back-catalog listing; "episodes" and "dry_run" enable
// selective episode ingest and preview. An invalid value answers 400 and
// creates no feed.
func CreateFeed(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			URL            string          `json:"url"`
			Format         string          `json:"format"`
			Medium         string          `json:"medium"`
			Profile        string          `json:"profile"`
			Settings       json.RawMessage `json:"settings"`
			Backfill       int             `json:"backfill"`
			Episodes       string          `json:"episodes"`
			DryRun         bool            `json:"dry_run"`
			MaxDateLookups int             `json:"max_date_lookups"`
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
		if req.Backfill < 0 {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "backfill must be >= 0")
			return
		}
		var settings *storage.CollectionSettings
		if len(req.Settings) > 0 && string(req.Settings) != "null" {
			parsed, err := storage.ParseCollectionSettings(req.Settings)
			if err != nil {
				WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
				return
			}
			settings = &parsed
		}

		res, err := svc.CreateFeedWithResult(r.Context(), req.URL, req.Format, service.FeedOptions{
			Medium:         req.Medium,
			ProfileID:      req.Profile,
			Settings:       settings,
			Backfill:       req.Backfill,
			Episodes:       req.Episodes,
			DryRun:         req.DryRun,
			MaxDateLookups: req.MaxDateLookups,
		})
		if err != nil {
			if status, code, ok := feedRefusal(err); ok {
				WriteError(w, status, code, err.Error())
				return
			}
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}

		status := http.StatusCreated
		if res.DryRun {
			status = http.StatusOK
		}
		WriteJSON(w, status, feedCreated{
			Feed:                  res.Feed,
			Collection:            res.Collection,
			Backfill:              res.Backfill,
			DryRun:                res.DryRun,
			FeedURL:               res.FeedURL,
			Matched:               res.Matched,
			TotalCandidates:       res.TotalCandidates,
			DateLookups:           res.DateLookups,
			DateLookupCapped:      res.DateLookupCapped,
			TranscriptUnavailable: res.TranscriptUnavailable,
			Note:                  res.Note,
		})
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

// SyncFeed triggers a sync job for a feed, or runs a selective --episodes
// sync / --dry-run preview when an optional JSON body is supplied.
func SyncFeed(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		opts, err := decodeOptionalSyncOptions(r.Body)
		if err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body")
			return
		}

		res, err := svc.SyncFeedWithOptions(r.Context(), id, opts)
		if err != nil {
			if status, code, ok := feedRefusal(err); ok {
				WriteError(w, status, code, err.Error())
				return
			}
			statusCode := http.StatusInternalServerError
			if strings.Contains(err.Error(), "not found") {
				statusCode = http.StatusNotFound
			}
			WriteError(w, statusCode, "INTERNAL_ERROR", err.Error())
			return
		}
		if res.DryRun {
			WriteJSON(w, http.StatusOK, res)
			return
		}
		if strings.TrimSpace(opts.Episodes) != "" {
			WriteJSON(w, http.StatusAccepted, res)
			return
		}
		WriteJSON(w, http.StatusAccepted, map[string]string{"job_id": res.JobID})
	}
}

func decodeOptionalSyncOptions(body io.ReadCloser) (service.FeedSyncOptions, error) {
	if body == nil {
		return service.FeedSyncOptions{}, nil
	}
	var opts service.FeedSyncOptions
	err := json.NewDecoder(body).Decode(&opts)
	if errors.Is(err, io.EOF) {
		return service.FeedSyncOptions{}, nil
	}
	return opts, err
}

// SyncAllFeeds triggers sync for all active feeds.
func SyncAllFeeds(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		jobIDs, err := svc.SyncAllFeeds(r.Context())
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}
		WriteJSON(w, http.StatusAccepted, map[string]any{"job_ids": jobIDs, "count": len(jobIDs)})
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
