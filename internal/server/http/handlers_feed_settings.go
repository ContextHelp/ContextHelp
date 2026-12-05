package http

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// feedSettingsResponse is the answer to a settings update: the feed, its
// collection and the settings now in force.
type feedSettingsResponse struct {
	FeedID       string                     `json:"feed_id"`
	CollectionID string                     `json:"collection_id"`
	Settings     storage.CollectionSettings `json:"settings"`
}

// UpdateFeedSettings changes some of the settings of a feed's collection.
// The body names the settings to change (pipeline, language); one it leaves
// out keeps its value, and an empty string clears the setting. A feed added
// before collections existed gets its collection here, on first use.
func UpdateFeedSettings(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Pipeline *string `json:"pipeline"`
			Language *string `json:"language"`
		}
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body: "+err.Error())
			return
		}
		patch := service.CollectionSettingsPatch{
			Pipeline: req.Pipeline,
			Language: req.Language,
		}
		if patch.Empty() {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "no settings to change")
			return
		}

		id := chi.URLParam(r, "id")
		col, err := svc.UpdateFeedSettings(r.Context(), id, patch)
		if err != nil {
			if status, code, ok := feedRefusal(err); ok {
				WriteError(w, status, code, err.Error())
				return
			}
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, feedSettingsResponse{
			FeedID:       id,
			CollectionID: col.ID,
			Settings:     col.Settings,
		})
	}
}
