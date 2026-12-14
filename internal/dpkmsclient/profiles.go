package dpkmsclient

import (
	"context"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// Profile is one focus profile of the instance (GET /api/v1/profiles).
// It mirrors the server's profile on the wire; a test holds the two in
// step. The inherit sentinels of SearchStrategy arrive verbatim:
// config.ResolveSearchConfig interprets them.
type Profile struct {
	Slug        string   `json:"slug"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
	// Default is true for the instance's default profile.
	Default           bool                  `json:"default"`
	MentionNamespaces []string              `json:"mention_namespaces"`
	RerankBoosts      map[string]float64    `json:"rerank_boosts"`
	SearchStrategy    ProfileSearchStrategy `json:"search_strategy"`
	Schema            config.ProfileSchema  `json:"schema"`
}

// ProfileSearchStrategy is a profile's search_strategy on the wire.
type ProfileSearchStrategy struct {
	Mode          string               `json:"mode"`
	RRF           ProfileRRF           `json:"rrf"`
	CandidatePool ProfileCandidatePool `json:"candidate_pool"`
	MinScore      float64              `json:"min_score"`
}

// ProfileRRF is search_strategy.rrf on the wire.
type ProfileRRF struct {
	K            int     `json:"k"`
	FTSWeight    float64 `json:"fts_weight"`
	VectorWeight float64 `json:"vector_weight"`
}

// ProfileCandidatePool is search_strategy.candidate_pool on the wire.
type ProfileCandidatePool struct {
	FTS    int `json:"fts"`
	Vector int `json:"vector"`
}

// FocusProfile is the definition p was served from, for the code that
// works on config.FocusProfile (search resolution, resurfacing, schema
// evolution). Default carries the row's default marker.
func (p Profile) FocusProfile() config.FocusProfile {
	ss := p.SearchStrategy
	return config.FocusProfile{
		Default:           p.Default,
		Description:       p.Description,
		Tags:              p.Tags,
		MentionNamespaces: p.MentionNamespaces,
		RerankBoosts:      p.RerankBoosts,
		SearchStrategy: config.ProfileSearchStrategy{
			Mode:          ss.Mode,
			RRF:           config.RRFConfig{K: ss.RRF.K, FTSWeight: ss.RRF.FTSWeight, VectorWeight: ss.RRF.VectorWeight},
			CandidatePool: config.CandidatePoolConfig{FTS: ss.CandidatePool.FTS, Vector: ss.CandidatePool.Vector},
			MinScore:      ss.MinScore,
		},
		Schema: p.Schema,
	}
}

// Profiles returns the instance's focus profiles, sorted by slug. The
// route is owner-only: a restricted principal gets UNAUTHORIZED (exit 5).
func (c *Client) Profiles(ctx context.Context) ([]Profile, error) {
	var out []Profile
	if err := c.Get(ctx, "/api/v1/profiles", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Profile returns the instance's profile named name; ok is false when
// the instance defines none by that name.
func (c *Client) Profile(ctx context.Context, name string) (p Profile, ok bool, err error) {
	all, err := c.Profiles(ctx)
	if err != nil {
		return Profile{}, false, err
	}
	for _, p := range all {
		if p.Slug == name {
			return p, true, nil
		}
	}
	return Profile{}, false, nil
}
