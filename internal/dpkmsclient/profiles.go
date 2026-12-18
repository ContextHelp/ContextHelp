package dpkmsclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"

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
	// ETag is the row's version: a profile edit sends it as If-Match.
	ETag string `json:"etag"`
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

// ProfileCreate is a profile create (POST /api/v1/profiles): the only
// fields a create may set. A nil Description writes the instance's
// placeholder.
type ProfileCreate struct {
	Name        string   `json:"name"`
	Description *string  `json:"description,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Default     bool     `json:"default,omitempty"`
}

// ProfilePatch is a profile edit (PATCH /api/v1/profiles/{slug}): each
// set field replaces that field; Tags replaces the whole set.
type ProfilePatch struct {
	Description *string   `json:"description,omitempty"`
	Tags        *[]string `json:"tags,omitempty"`
	Default     *bool     `json:"default,omitempty"`
}

// CodeConfirmRequired is the dpkms error code of a profile delete that
// named no version: nothing was deleted, and the answer carries the
// confirm token.
const CodeConfirmRequired = "CONFIRM_REQUIRED"

// profilePath is the profile's route, the name escaped as a path
// segment.
func profilePath(slug string) string {
	return "/api/v1/profiles/" + url.PathEscape(slug)
}

// ifMatch is the If-Match header naming version, quoted as the ETag
// carries it; nil for none.
func ifMatch(version string) http.Header {
	if version == "" {
		return nil
	}
	return http.Header{"If-Match": {strconv.Quote(version)}}
}

// CreateProfile creates a profile on the instance and returns its
// served row. Needs admin:profiles; owner-only.
func (c *Client) CreateProfile(ctx context.Context, in ProfileCreate) (Profile, error) {
	var out Profile
	err := c.Do(ctx, Request{Method: http.MethodPost, Path: "/api/v1/profiles", Body: in}, &out)
	return out, err
}

// UpdateProfile edits profile slug and returns its served row. version,
// when set, is the version the caller read: a profile at another one is
// refused (412, CONFLICT) and nothing is written. Needs admin:profiles;
// owner-only.
func (c *Client) UpdateProfile(ctx context.Context, slug string, p ProfilePatch, version string) (Profile, error) {
	var out Profile
	err := c.Do(ctx, Request{Method: http.MethodPatch, Path: profilePath(slug), Body: p, Header: ifMatch(version)}, &out)
	return out, err
}

// DeleteProfile deletes profile slug, confirmed by version: the token
// the instance answered a delete without one with (ConfirmToken), or a
// version the caller read. Without version nothing is deleted and the
// error carries the token. Needs admin:profiles; owner-only.
func (c *Client) DeleteProfile(ctx context.Context, slug, version string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: profilePath(slug), Header: ifMatch(version)}, nil)
}

// ConfirmToken is the confirm token of a profile delete the instance
// answered CONFIRM_REQUIRED; false for any other error.
func ConfirmToken(err error) (string, bool) {
	var re *RemoteError
	if !errors.As(err, &re) || re.Code != CodeConfirmRequired {
		return "", false
	}
	var env struct {
		Error struct {
			Details struct {
				ConfirmToken string `json:"confirm_token"`
			} `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(re.Body, &env) != nil || env.Error.Details.ConfirmToken == "" {
		return "", false
	}
	return env.Error.Details.ConfirmToken, true
}
