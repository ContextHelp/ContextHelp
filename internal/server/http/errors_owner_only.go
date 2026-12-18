package http

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// CodeOwnerOnlyField is the error code of a 403 refusing a restricted
// principal's write of an owner-private field (the stance, a note, a
// highlight colour), its If-Match on PATCH /objects/{id} (a condition on
// the owner-private version, field "version"), or its read of the
// stance spread; details.field names the field. The refusal carries no
// version, whatever If-Match named. Nothing is stored and nothing
// counted.
const CodeOwnerOnlyField = "OWNER_ONLY_FIELD"

// CodeOwnerOnlySort is the error code of a 400 refusing a restricted
// viewer's list sorted by the owner-private stance; details.param is
// "sort". Nothing is listed.
const CodeOwnerOnlySort = "OWNER_ONLY_SORT"

// writeOwnerOnlyField answers err with 403 OWNER_ONLY_FIELD when it wraps
// service.ErrOwnerOnlyField, and reports whether it did.
func writeOwnerOnlyField(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, service.ErrOwnerOnlyField) {
		return false
	}
	field := "stance"
	if fe, ok := errors.AsType[*service.OwnerOnlyFieldError](err); ok {
		field = fe.Field
	}
	message := field + " is owner-private; only the owner sets or reads it"
	if field == "version" {
		message = "If-Match conditions the write on the version, which is owner-private; only the owner sends it"
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	// Past WriteHeader, a failed encode has no recipient (see WriteError).
	_ = json.NewEncoder(w).Encode(ErrorEnvelope{Error: ErrorBody{
		Code:    CodeOwnerOnlyField,
		Message: message,
		Details: map[string]any{"field": field},
	}})
	return true
}

// writeOwnerOnlySort answers err with 400 OWNER_ONLY_SORT when it wraps
// service.ErrOwnerOnlySort, and reports whether it did.
func writeOwnerOnlySort(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, service.ErrOwnerOnlySort) {
		return false
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	// Past WriteHeader, a failed encode has no recipient (see WriteError).
	_ = json.NewEncoder(w).Encode(ErrorEnvelope{Error: ErrorBody{
		Code:    CodeOwnerOnlySort,
		Message: "sort=stance is the owner's alone: the stance is owner-private",
		Details: map[string]any{"param": "sort"},
	}})
	return true
}
