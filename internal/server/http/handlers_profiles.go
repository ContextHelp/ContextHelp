package http

import (
	"net/http"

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
