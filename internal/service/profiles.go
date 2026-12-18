package service

import (
	"context"
	"maps"
	"sort"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// Profile is one focus profile of the instance, as GET /profiles serves
// it and ctxt reads it (dpkmsclient.Profile mirrors it). The instance's config is the only copy of a
// definition (ADR-077 §6); clients read it here and keep none.
//
// Every key is always present: collections encode as [] or {}, never
// null, and the inherit sentinels of SearchStrategy (zero, or a
// negative MinScore) travel verbatim. config.ResolveSearchConfig is the
// one place that interprets them.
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
	// ETag is the row's version (profileVersion): what a profile edit
	// sends back as If-Match, and a delete as its confirm token.
	ETag string `json:"etag"`
}

// ProfileSearchStrategy is a profile's search_strategy on the wire. The
// config type carries no JSON names.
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

// WithConfigSnapshot makes snapshot the one place the service reads
// profile definitions and the instance default from: the running
// instance's Reloadable.Snapshot. A call takes one snapshot and passes
// the values down, so a request that started before a reload answers
// from the old profiles and the next one from the new.
func WithConfigSnapshot(snapshot func() *config.Config) Option {
	return func(s *Service) { s.configSnapshot = snapshot }
}

// WithStartDefaultProfile fixes the instance's default profile to name,
// "" for none: the operator's choice at start (dpkms serve --profile,
// or the start picker). It holds until restart, whatever a reload
// brings.
func WithStartDefaultProfile(name string) Option {
	return func(s *Service) { s.startDefault = &name }
}

// Profiles returns the instance's focus profiles, sorted by slug. The
// route serving it is owner-only.
func (s *Service) Profiles(_ context.Context) ([]Profile, error) {
	pc := s.profileSection()
	def := s.defaultProfile(pc)
	out := make([]Profile, 0, len(pc.Profiles))
	for slug, p := range pc.Profiles {
		out = append(out, newProfile(slug, p, slug == def))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out, nil
}

// profile is the definition named name, the one source Profiles and
// Suggest read.
func (s *Service) profile(name string) (config.FocusProfile, bool) {
	p, ok := s.profileSection().Profiles[name]
	return p, ok
}

// checkProfileName refuses a profile name a request carries when it
// breaks the profile name rule (config.ValidateProfileName); "" names
// no profile and passes. The shape alone decides, for any caller, so
// the refusal says nothing about which profiles exist.
func checkProfileName(name string) error {
	if name == "" {
		return nil
	}
	return config.ValidateProfileName(name)
}

// profileSection is the instance's profile section: from the current
// snapshot when one is set, else the service's config.
func (s *Service) profileSection() config.ProfileConfig {
	if s.configSnapshot != nil {
		return s.configSnapshot().Profile
	}
	return s.Cfg.Profile
}

// defaultProfile is the instance's default profile: the operator's start
// choice when there is one, else the section's effective default.
func (s *Service) defaultProfile(pc config.ProfileConfig) string {
	if s.startDefault != nil {
		return *s.startDefault
	}
	return pc.EffectiveDefault()
}

// newProfile is profile slug's served row, its version included.
func newProfile(slug string, p config.FocusProfile, isDefault bool) Profile {
	boosts := make(map[string]float64, len(p.RerankBoosts))
	maps.Copy(boosts, p.RerankBoosts)
	ss := p.SearchStrategy
	row := Profile{
		Slug:              slug,
		Description:       p.Description,
		Tags:              nonNil(p.Tags),
		Default:           isDefault,
		MentionNamespaces: nonNil(p.MentionNamespaces),
		RerankBoosts:      boosts,
		SearchStrategy: ProfileSearchStrategy{
			Mode:          ss.Mode,
			RRF:           ProfileRRF{K: ss.RRF.K, FTSWeight: ss.RRF.FTSWeight, VectorWeight: ss.RRF.VectorWeight},
			CandidatePool: ProfileCandidatePool{FTS: ss.CandidatePool.FTS, Vector: ss.CandidatePool.Vector},
			MinScore:      ss.MinScore,
		},
		Schema: config.ProfileSchema{
			Version:             p.Schema.Version,
			EntityTypes:         nonNil(p.Schema.EntityTypes),
			TopicVocabulary:     nonNil(p.Schema.TopicVocabulary),
			ClassificationRules: nonNil(p.Schema.ClassificationRules),
		},
	}
	row.ETag = profileVersion(row)
	return row
}

// nonNil is a copy of s that encodes as [] when s is empty.
func nonNil[T any](s []T) []T {
	return append(make([]T, 0, len(s)), s...)
}
