package http

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// ListProfiles handles GET /api/v1/profiles: the instance's focus
// profiles (service.Profile) as a JSON array. Owner-only.
func ListProfiles(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		profiles, err := svc.Profiles(r.Context())
		if err != nil {
			internalErrors.write(w, r, err)
			return
		}
		WriteJSON(w, http.StatusOK, profiles)
	}
}

// Served profile writes (ADR-093, "Served profile writes"): owner-only
// routes under admin:profiles. The body is decoded strictly, so a key
// outside the writable fields (name at create, description, tags,
// default) is a 400 and nothing is written.

// Profile write error codes.
const (
	CodeProfileExists     = "PROFILE_EXISTS"
	CodeProfileNotInLayer = "PROFILE_NOT_IN_LAYER"
	CodeDefaultOverruled  = "DEFAULT_OVERRULED"
	CodeReloadRefused     = "RELOAD_REFUSED"
	CodeConfigNotWritable = "CONFIG_NOT_WRITABLE"
	CodeConfirmRequired   = "CONFIRM_REQUIRED"
)

// profileWriteErrors answers a refused profile write. Every message is
// the service's fixed text: none quotes a path or a value from the
// instance's config file.
var profileWriteErrors = errorTable{code: "INTERNAL_ERROR", rules: []errorRule{
	{name: "ProfileChangedError", as: func(err error) bool {
		var changed *service.ProfileChangedError
		return errors.As(err, &changed)
	}, write: writeProfileChanged},
	{name: "ConfirmRequiredError", as: func(err error) bool {
		var confirm *service.ConfirmRequiredError
		return errors.As(err, &confirm)
	}, write: writeConfirmRequired},
	{name: "ErrInvalidProfile", is: []error{service.ErrInvalidProfile}, status: http.StatusBadRequest, code: "INVALID_REQUEST"},
	{name: "ErrProfileNotFound", is: []error{service.ErrProfileNotFound}, status: http.StatusNotFound, code: CodeNotFound},
	{name: "ErrProfileExists", is: []error{service.ErrProfileExists}, status: http.StatusConflict, code: CodeProfileExists},
	{name: "ErrProfileNotInLayer", is: []error{service.ErrProfileNotInLayer}, status: http.StatusConflict, code: CodeProfileNotInLayer},
	{name: "ErrProfileDefaultOverruled", is: []error{service.ErrProfileDefaultOverruled}, status: http.StatusConflict, code: CodeDefaultOverruled},
	{name: "ErrProfileReloadRefused", is: []error{service.ErrProfileReloadRefused}, status: http.StatusConflict, code: CodeReloadRefused},
	{name: "ErrProfileConfigNotWritable", is: []error{service.ErrProfileConfigNotWritable}, status: http.StatusServiceUnavailable,
		code: CodeConfigNotWritable, message: service.ErrProfileConfigNotWritable.Error()},
}}

// setProfileETag sets the ETag header to a profile row's version,
// quoted.
func setProfileETag(w http.ResponseWriter, version string) {
	if version != "" {
		w.Header().Set("ETag", strconv.Quote(version))
	}
}

// profileIfMatch reads If-Match as a profile version: quoted as the
// ETag carries it, or bare. Absent and "*" name no version.
func profileIfMatch(r *http.Request) string {
	h := strings.TrimSpace(r.Header.Get("If-Match"))
	if h == "*" {
		return ""
	}
	if uq, err := strconv.Unquote(h); err == nil {
		return uq
	}
	return h
}

// profileSlug is the {slug} path parameter, percent-decoded.
func profileSlug(r *http.Request) string {
	slug := chi.URLParam(r, "slug")
	if s, err := url.PathUnescape(slug); err == nil {
		return s
	}
	return slug
}

// writeProfileChanged answers a write naming another version: 412 with
// the current version in details and ETag.
func writeProfileChanged(w http.ResponseWriter, err error) {
	var changed *service.ProfileChangedError
	errors.As(err, &changed)
	setProfileETag(w, changed.Current)
	writeErrorDetails(w, http.StatusPreconditionFailed, "PRECONDITION_FAILED", changed.Error(),
		map[string]any{"etag": changed.Current})
}

// writeConfirmRequired answers a delete without a version: 428 with the
// confirm token (the profile's current version) in details and ETag.
func writeConfirmRequired(w http.ResponseWriter, err error) {
	var confirm *service.ConfirmRequiredError
	errors.As(err, &confirm)
	setProfileETag(w, confirm.Token)
	writeErrorDetails(w, http.StatusPreconditionRequired, CodeConfirmRequired, confirm.Error(),
		map[string]any{"confirm_token": confirm.Token})
}

// CreateProfile handles POST /api/v1/profiles: a new profile
// (service.ProfileInput) in the instance's config file. 201 with the
// served row, its version in ETag.
func CreateProfile(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in service.ProfileInput
		if !decodeStrict(w, r, &in) {
			return
		}
		row, err := svc.CreateProfile(r.Context(), in)
		if err != nil {
			profileWriteErrors.write(w, r, err)
			return
		}
		setProfileETag(w, row.ETag)
		w.Header().Set("Location", "/api/v1/profiles/"+url.PathEscape(row.Slug))
		WriteJSON(w, http.StatusCreated, row)
	}
}

// PatchProfile handles PATCH /api/v1/profiles/{slug}: description,
// tags and default (service.ProfilePatch); every other key of the
// definition stays. With If-Match, a profile at another version is 412
// and nothing is written. 200 with the served row, its version in
// ETag.
func PatchProfile(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var patch service.ProfilePatch
		if !decodeStrict(w, r, &patch) {
			return
		}
		row, err := svc.UpdateProfile(r.Context(), profileSlug(r), patch, profileIfMatch(r))
		if err != nil {
			profileWriteErrors.write(w, r, err)
			return
		}
		setProfileETag(w, row.ETag)
		WriteJSON(w, http.StatusOK, row)
	}
}

// DeleteProfile handles DELETE /api/v1/profiles/{slug}, in two steps
// the server holds: without If-Match nothing is deleted and the answer
// is 428 CONFIRM_REQUIRED with the confirm token; sent again with the
// token as If-Match the profile is deleted (204). A token for an older
// version is 412.
func DeleteProfile(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := svc.DeleteProfile(r.Context(), profileSlug(r), profileIfMatch(r)); err != nil {
			profileWriteErrors.write(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
