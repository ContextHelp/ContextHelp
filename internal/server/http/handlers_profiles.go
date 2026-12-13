package http

import (
	"net/http"
	"sort"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// profileDTO is one entry of GET /api/v1/profiles. The config types
// carry mapstructure/yaml tags only, hence the separate wire shape.
type profileDTO struct {
	Slug        string   `json:"slug"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
	Default     bool     `json:"default"`
}

// profileDTOs converts the configured profiles to their wire shape,
// sorted by slug. Tags is never nil so it encodes as [].
func profileDTOs(pc config.ProfileConfig) []profileDTO {
	out := make([]profileDTO, 0, len(pc.Profiles))
	for slug, p := range pc.Profiles {
		tags := make([]string, 0, len(p.Tags))
		tags = append(tags, p.Tags...)
		out = append(out, profileDTO{
			Slug:        slug,
			Description: p.Description,
			Tags:        tags,
			Default:     p.Default || slug == pc.Default,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out
}

// ListProfiles handles GET /api/v1/profiles: the configured focus
// profiles as a JSON array.
func ListProfiles(rc RouterConfig) http.HandlerFunc {
	profiles := profileDTOs(rc.Profiles)
	return func(w http.ResponseWriter, _ *http.Request) {
		WriteJSON(w, http.StatusOK, profiles)
	}
}
