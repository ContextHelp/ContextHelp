package http

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// GetObject returns a single object by ID.
func GetObject(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		obj, err := svc.GetObject(r.Context(), id)
		if err != nil {
			objectErrors.write(w, r, err)
			return
		}
		setVersionETag(w, obj.Version)
		WriteJSON(w, http.StatusOK, obj)
	}
}

// setVersionETag sets the ETag header to the object version, quoted: the
// value a conditional PATCH sends back as If-Match.
func setVersionETag(w http.ResponseWriter, version int64) {
	if version > 0 {
		w.Header().Set("ETag", strconv.Quote(strconv.FormatInt(version, 10)))
	}
}

// parseIfMatch reads the If-Match header as a version (an object's, a
// page set note's): quoted as the ETag carries it or bare. Absent or "*" is no
// condition (0); anything else is an error.
func parseIfMatch(r *http.Request) (int64, error) {
	h := strings.TrimSpace(r.Header.Get("If-Match"))
	if h == "" || h == "*" {
		return 0, nil
	}
	if uq, err := strconv.Unquote(h); err == nil {
		h = uq
	}
	v, err := strconv.ParseInt(h, 10, 64)
	if err != nil || v <= 0 {
		return 0, errors.New(`If-Match: want a version, as the ETag carries it ("3") or bare (3)`)
	}
	return v, nil
}

// objectErrors answers a failed object operation: 404 for a missing
// object, 409 for an active hold, 410 for an erased/tombstoned source key,
// 500 otherwise.
var objectErrors = errorTable{code: "INTERNAL_ERROR", rules: []errorRule{
	{name: "ErrNotFound", is: []error{storage.ErrNotFound}, status: http.StatusNotFound, code: CodeNotFound, message: "object not found"},
	{name: "ErrObjectHeld", is: []error{storage.ErrObjectHeld}, status: http.StatusConflict, code: "hold_in_force"},
	sourceErasedRule,
}}

// sourceErasedRule answers a write whose source key was erased for good.
var sourceErasedRule = errorRule{name: "ErrSourceErased", is: []error{storage.ErrSourceErased}, status: http.StatusGone, code: codeSourceErased}

// codeSourceErased: the source key was erased and may not come back (410).
const codeSourceErased = "source_erased"

// eraseErrors is DELETE /objects/by-source's table: an erase refused
// because a sealed set note cannot be named while the key is down
// erased nothing (service.ErrSealedPageNoteUnerasable), one that erased
// the objects and left a page names it (service.ErrErasureIncomplete),
// then the object answers.
var eraseErrors = errorTable{code: "INTERNAL_ERROR", rules: []errorRule{
	{name: "ErrSealedPageNoteUnerasable", is: []error{service.ErrSealedPageNoteUnerasable}, status: http.StatusServiceUnavailable, code: "KEY_UNAVAILABLE",
		message: "a sealed set note cannot be erased while the key is unavailable: nothing was erased"},
	{name: "ErrErasureIncomplete", is: []error{service.ErrErasureIncomplete}, write: writeErasureIncomplete},
}}.with(objectErrors.rules...)

// writeErasureIncomplete answers an erasure that deleted the objects and
// could not scrub something written about them meanwhile: 500 with the
// ids of the entity pages left in details. The reasons go to
// the debug log.
func writeErasureIncomplete(w http.ResponseWriter, err error) {
	pages := []string{}
	var left *service.ErasureIncompleteError
	if errors.As(err, &left) {
		pages = append(pages, left.Pages...)
	}
	slog.Error("erasure incomplete", "pages", pages)
	slog.Debug("erasure incomplete", "error", err)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusInternalServerError)
	// Past WriteHeader, a failed encode has no recipient (see WriteError).
	_ = json.NewEncoder(w).Encode(ErrorEnvelope{Error: ErrorBody{
		Code: "erasure_incomplete", Message: "the objects are erased, but text about them may remain: erase the source key again; details.pages lists pages on hold or not yours to change",
		Details: map[string]any{"pages": pages},
	}})
}

// patchObjectErrors is PATCH /objects/{id}'s table: a stale If-Match is
// matched first, since VersionMismatchError unwraps to
// storage.ErrObjectChanged; then the patch's own refusals, then the
// object answers.
var patchObjectErrors = errorTable{code: "INTERNAL_ERROR", rules: []errorRule{
	{name: "VersionMismatchError", as: func(err error) bool {
		var mismatch *service.VersionMismatchError
		return errors.As(err, &mismatch)
	}, write: writeVersionMismatch},
	ownerOnlyFieldRule,
	{name: "ErrInvalidMention", is: []error{service.ErrInvalidMention}, status: http.StatusBadRequest, code: "INVALID_MENTION"},
	{name: "ErrInvalidPatch", is: []error{service.ErrInvalidPatch, service.ErrInvalidSubmission}, status: http.StatusBadRequest, code: "INVALID_REQUEST"},
}}.with(objectErrors.rules...)

// writeVersionMismatch answers a stale If-Match: 412 naming the current
// version in details and the ETag. Only the owner gets one: a
// restricted principal's If-Match is refused before (OWNER_ONLY_FIELD).
func writeVersionMismatch(w http.ResponseWriter, err error) {
	var mismatch *service.VersionMismatchError
	errors.As(err, &mismatch)
	setVersionETag(w, mismatch.Current)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusPreconditionFailed)
	// Past WriteHeader, a failed encode has no recipient (see WriteError).
	_ = json.NewEncoder(w).Encode(ErrorEnvelope{Error: ErrorBody{
		Code: "PRECONDITION_FAILED", Message: mismatch.Error(),
		Details: map[string]any{"version": mismatch.Current},
	}})
}

// decodeStrict decodes a JSON body into v, rejecting unknown fields and
// trailing data. It writes the 400 and returns false on failure.
func decodeStrict(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body: "+err.Error())
		return false
	}
	if dec.More() {
		WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body: trailing data")
		return false
	}
	return true
}

// UpdateObject handles PATCH /api/v1/objects/{id}: a partial update of
// type, subtype, title, summary, tags, mentions and stance
// (service.ObjectPatch). An unknown field, no field, a stance outside
// the set, or title together with summary is a 400. With If-Match (the
// version the GET's ETag carries), a patch of an object at another
// version is a 412 naming the current one, and nothing is written; a
// restricted principal's If-Match is a 403 OWNER_ONLY_FIELD (the version
// is the owner's) naming no version.
func UpdateObject(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		ifVersion, err := parseIfMatch(r)
		if err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
			return
		}
		var patch service.ObjectPatch
		if !decodeStrict(w, r, &patch) {
			return
		}
		patch.IfVersion = ifVersion
		obj, err := svc.PatchObject(r.Context(), id, patch)
		if err != nil {
			patchObjectErrors.write(w, r, err)
			return
		}
		setVersionETag(w, obj.Version)
		WriteJSON(w, http.StatusOK, obj)
	}
}

// DeleteObject handles DELETE /api/v1/objects/{id}: the object and its
// edges. A missing object is a 404; a held object is a 409.
func DeleteObject(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		if err := svc.DeleteObject(r.Context(), id); err != nil {
			objectErrors.write(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// DeleteBySource handles DELETE /api/v1/objects/by-source?source_key=...&tombstone=true|false.
// It takes no check parameter: a request that asks for a check is
// refused (400) and erases nothing. The check is its own read,
// GET /objects/by-source/check (CheckEraseBySource).
func DeleteBySource(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		sourceKey := q.Get("source_key")
		if sourceKey == "" {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "source_key query parameter is required")
			return
		}
		if q.Has("check") {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST",
				"the erasure takes no check parameter: ask GET /api/v1/objects/by-source/check")
			return
		}
		tombstone := false
		if raw := q.Get("tombstone"); raw != "" {
			b, err := strconv.ParseBool(raw)
			if err != nil {
				WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "tombstone must be true or false")
				return
			}
			tombstone = b
		}
		res, err := svc.EraseBySourceKey(r.Context(), service.EraseBySourceOptions{
			SourceKey: sourceKey,
			Tombstone: tombstone,
			Source:    q.Get("source"),
		})
		if err != nil {
			eraseErrors.write(w, r, err)
			return
		}
		WriteJSON(w, http.StatusOK, res)
	}
}

// eraseCheck is the answer of GET /objects/by-source/check: the erasure
// of SourceKey would not be refused.
type eraseCheck struct {
	SourceKey string `json:"source_key"`
	Erasable  bool   `json:"erasable"`
}

// CheckEraseBySource handles GET /api/v1/objects/by-source/check?source_key=...:
// it erases nothing and answers whether DELETE /objects/by-source of the
// key would be refused (service.CheckEraseBySourceKey), with the refusal
// the erasure itself would answer. It is a read, so a server without it
// answers 404 or 405 and never erases. A check acts as the operator
// only: it takes no source.
func CheckEraseBySource(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		sourceKey := q.Get("source_key")
		if sourceKey == "" {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "source_key query parameter is required")
			return
		}
		if q.Get("source") != "" {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "check takes no source")
			return
		}
		if err := svc.CheckEraseBySourceKey(r.Context(), sourceKey); err != nil {
			eraseErrors.write(w, r, err)
			return
		}
		WriteJSON(w, http.StatusOK, eraseCheck{SourceKey: sourceKey, Erasable: true})
	}
}

// reprocessRequest is the body of POST /api/v1/objects/{id}/reprocess.
type reprocessRequest struct {
	Step string `json:"step"`
}

// ReprocessObject handles POST /api/v1/objects/{id}/reprocess: it
// enqueues a job that re-runs one enrichment step on the object with
// this instance's providers, and answers 202 with the job ID.
func ReprocessObject(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		var req reprocessRequest
		if !decodeStrict(w, r, &req) {
			return
		}
		job, err := svc.ReprocessObject(r.Context(), id, req.Step)
		switch {
		case errors.Is(err, jobs.ErrUnknownReprocessStep):
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
			return
		case err != nil:
			objectErrors.write(w, r, err)
			return
		}
		WriteJSON(w, http.StatusAccepted, map[string]string{
			"job_id":    job.ID,
			"object_id": id,
			"step":      req.Step,
		})
	}
}

func parseIntDefault(s string, def int) int {
	if s == "" {
		return def
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return v
}
