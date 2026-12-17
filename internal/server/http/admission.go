package http

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/admission"
)

// CodeOverloaded is the error code of a 503 refusal: the instance holds
// too many pending jobs.
const CodeOverloaded = "OVERLOADED"

// CodeProviderUnavailable is the error code of a 503 refusing a replay
// while a provider the failed job needs is unavailable.
const CodeProviderUnavailable = "PROVIDER_UNAVAILABLE"

// writeAdmissionRefusal answers err when it is an admission refusal and
// reports whether it did: 429 RATE_LIMITED, 503 OVERLOADED or 503
// PROVIDER_UNAVAILABLE, with Retry-After. The instance-wide refusals carry no counts: they would
// describe other tenants.
func writeAdmissionRefusal(w http.ResponseWriter, err error) bool {
	var rl *admission.RateLimitedError
	var ov *admission.OverloadedError
	var pu *admission.ProviderUnavailableError
	switch {
	case errors.As(err, &rl):
		secs := admission.RetryAfterSeconds(rl.RetryAfter)
		details := map[string]any{"scope": rl.Scope, "retry_after_s": secs}
		switch rl.Scope {
		case admission.ScopeInstance:
		case admission.ScopePrincipalPending:
			details["pending"] = rl.Pending
			details["limit"] = rl.Limit
		default:
			details["limit"] = rl.Limit
			details["window_s"] = int(rl.Window.Seconds())
		}
		writeRefusal(w, http.StatusTooManyRequests, CodeRateLimited, secs,
			"too many requests: retry after "+strconv.Itoa(secs)+"s", details)
		return true
	case errors.As(err, &ov):
		secs := admission.RetryAfterSeconds(ov.RetryAfter)
		writeRefusal(w, http.StatusServiceUnavailable, CodeOverloaded, secs,
			"server busy: retry after "+strconv.Itoa(secs)+"s", map[string]any{"retry_after_s": secs})
		return true
	case errors.As(err, &pu):
		secs := admission.RetryAfterSeconds(pu.RetryAfter)
		writeRefusal(w, http.StatusServiceUnavailable, CodeProviderUnavailable, secs,
			"provider unavailable: the failed job was not re-run; retry after "+strconv.Itoa(secs)+"s",
			map[string]any{"provider": pu.Provider, "open_until": pu.OpenUntil.UTC().Format(time.RFC3339), "retry_after_s": secs})
		return true
	}
	return false
}

func writeRefusal(w http.ResponseWriter, status int, code string, secs int, msg string, details map[string]any) {
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	WriteJSON(w, status, ErrorEnvelope{Error: ErrorBody{Code: code, Message: msg, Details: details}})
}
