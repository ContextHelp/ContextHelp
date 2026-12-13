package http

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// CodeOwnerOnlyField is the error code of a 403 refusing a restricted
// principal's write of an owner-private field (the stance); details.field
// names the field. Nothing is stored.
const CodeOwnerOnlyField = "OWNER_ONLY_FIELD"

// writeOwnerOnlyField answers err with 403 OWNER_ONLY_FIELD when it wraps
// service.ErrOwnerOnlyField, and reports whether it did.
func writeOwnerOnlyField(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, service.ErrOwnerOnlyField) {
		return false
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	// Past WriteHeader, a failed encode has no recipient (see WriteError).
	_ = json.NewEncoder(w).Encode(ErrorEnvelope{Error: ErrorBody{
		Code:    CodeOwnerOnlyField,
		Message: "stance is owner-private; only the owner sets it",
		Details: map[string]any{"field": "stance"},
	}})
	return true
}
