package config

import (
	"fmt"
	"time"
)

// KnowledgeConfig holds the settings of the consolidated knowledge layer
// (ADR-087).
type KnowledgeConfig struct {
	Entities KnowledgeEntitiesConfig `mapstructure:"entities" yaml:"entities"`
	Claims   KnowledgeClaimsConfig   `mapstructure:"claims" yaml:"claims"`
	// Consolidate bounds consolidated retrieval (knowledge.consolidate.*).
	Consolidate KnowledgeConsolidateConfig `mapstructure:"consolidate" yaml:"consolidate"`
	// Compose bounds and gates composition (knowledge.compose.*).
	Compose KnowledgeComposeConfig `mapstructure:"compose" yaml:"compose"`
}

// Defaults of long-form claim extraction (multi-hour transcripts).
const (
	DefaultClaimLongMaxWindows = 60
	DefaultClaimLongMaxClaims  = 160
)

// KnowledgeClaimsConfig holds the claim settings of the knowledge layer.
type KnowledgeClaimsConfig struct {
	// LongMaxWindows caps how many text windows claim_extractor reads on
	// long-form spoken and subtitle pipelines. 0 means DefaultClaimLongMaxWindows.
	LongMaxWindows int `mapstructure:"long_max_windows" yaml:"long_max_windows"`
	// LongMaxClaims caps how many claims claim_extractor keeps per object on
	// long-form spoken and subtitle pipelines. 0 means DefaultClaimLongMaxClaims.
	LongMaxClaims int             `mapstructure:"long_max_claims" yaml:"long_max_claims"`
	Link          ClaimLinkConfig `mapstructure:"link" yaml:"link"`
}

// Validate validates the claim extraction and link settings.
func (c KnowledgeClaimsConfig) Validate() []ValidationError {
	var errs []ValidationError
	if c.LongMaxWindows < 0 {
		errs = append(errs, ValidationError{
			Field:   "knowledge.claims.long_max_windows",
			Message: fmt.Sprintf("must not be negative (0 is the default); got %d", c.LongMaxWindows),
		})
	}
	if c.LongMaxClaims < 0 {
		errs = append(errs, ValidationError{
			Field:   "knowledge.claims.long_max_claims",
			Message: fmt.Sprintf("must not be negative (0 is the default); got %d", c.LongMaxClaims),
		})
	}
	return append(errs, c.Link.Validate()...)
}

// Defaults of the claim linker (ADR-087 section 3).
const (
	DefaultClaimLinkMaxPairs  = 120
	DefaultClaimLinkMaxCalls  = 12
	DefaultClaimLinkBatch     = 8
	DefaultClaimLinkTopK      = 8
	DefaultClaimLinkPool      = 200
	DefaultClaimLinkMinCosine = 0.75
	// DefaultClaimLinkStructureMinCosine is the cosine floor of a pair
	// that states different values of one measurement.
	DefaultClaimLinkStructureMinCosine = 0.5
	DefaultClaimLinkCallTimeout        = 3 * time.Minute
)

// ClaimLinkConfig tunes the claim linker (knowledge.claims.link.*).
type ClaimLinkConfig struct {
	// CrossLanguageOnly keeps only the pairs whose two claims are in
	// different languages. Default false: within-language and
	// cross-language pairs take the same path.
	CrossLanguageOnly bool `mapstructure:"cross_language_only" yaml:"cross_language_only"`
	// MaxPairs and MaxCalls bound what one object costs: the pairs
	// judged and the model calls made. A cut is recorded on the object
	// as link_truncated. Defaults 120 and 12.
	MaxPairs int `mapstructure:"max_pairs" yaml:"max_pairs"`
	MaxCalls int `mapstructure:"max_calls" yaml:"max_calls"`
	// Batch is how many pairs one call judges (1 to 16). Default 8.
	Batch int `mapstructure:"batch" yaml:"batch"`
	// TopK is how many candidates per claim are kept, by cosine, from
	// at most Pool. Defaults 8 and 200.
	TopK int `mapstructure:"top_k" yaml:"top_k"`
	Pool int `mapstructure:"pool" yaml:"pool"`
	// MinCosine drops candidate pairs whose claim vectors are less alike
	// than this. Default 0.5.
	MinCosine float64 `mapstructure:"min_cosine" yaml:"min_cosine"`
	// StructureMinCosine is the cosine floor of a pair whose two claims
	// state different values of one measurement (a figure of the same
	// kind, a date, a count of the same noun): such a pair is judged
	// from this cosine up even when it is under MinCosine. Not under
	// MinCosine turns it off. Default 0.5.
	StructureMinCosine float64 `mapstructure:"structure_min_cosine" yaml:"structure_min_cosine"`
	// QuoteCosine also compares the two claims' quotes and takes the
	// higher cosine, since a terse proposition drops the date or figure
	// that makes two statements alike. Default false.
	QuoteCosine bool `mapstructure:"quote_cosine" yaml:"quote_cosine"`
	// CallTimeout bounds one model call; the model's own token cap is
	// not honored by every provider, so the call is cut at the clock.
	// Default 3m.
	CallTimeout time.Duration `mapstructure:"call_timeout" yaml:"call_timeout"`
}

// Validate refuses a negative bound, a batch above 16 and a cosine
// outside [0, 1]; 0 means the default.
func (c ClaimLinkConfig) Validate() []ValidationError {
	var errs []ValidationError
	for field, v := range map[string]int{
		"knowledge.claims.link.max_pairs": c.MaxPairs,
		"knowledge.claims.link.max_calls": c.MaxCalls,
		"knowledge.claims.link.top_k":     c.TopK,
		"knowledge.claims.link.pool":      c.Pool,
	} {
		if v < 0 {
			errs = append(errs, ValidationError{Field: field, Message: fmt.Sprintf("must not be negative (0 is the default); got %d", v)})
		}
	}
	if c.Batch < 0 || c.Batch > 16 {
		errs = append(errs, ValidationError{Field: "knowledge.claims.link.batch", Message: fmt.Sprintf("must be between 1 and 16 (0 is the default); got %d", c.Batch)})
	}
	if c.MinCosine < 0 || c.MinCosine > 1 {
		errs = append(errs, ValidationError{Field: "knowledge.claims.link.min_cosine", Message: fmt.Sprintf("must be a number from 0 to 1 (0 is the default); got %v", c.MinCosine)})
	}
	if c.StructureMinCosine < 0 || c.StructureMinCosine > 1 {
		errs = append(errs, ValidationError{Field: "knowledge.claims.link.structure_min_cosine", Message: fmt.Sprintf("must be a number from 0 to 1 (0 is the default); got %v", c.StructureMinCosine)})
	}
	if c.CallTimeout < 0 {
		errs = append(errs, ValidationError{Field: "knowledge.claims.link.call_timeout", Message: fmt.Sprintf("must not be negative (0 is the default); got %v", c.CallTimeout)})
	}
	return errs
}

// DefaultEntityMaxWindows caps the number of text windows entity_extractor
// reads across long documents and multi-hour transcripts.
const DefaultEntityMaxWindows = 12

// KnowledgeEntitiesConfig holds the entity settings of the knowledge layer.
type KnowledgeEntitiesConfig struct {
	// MaxWindows caps how many text windows entity_extractor reads on
	// multi-window pipelines. 0 means DefaultEntityMaxWindows (12).
	MaxWindows int               `mapstructure:"max_windows" yaml:"max_windows"`
	Merge      EntityMergeConfig `mapstructure:"merge" yaml:"merge"`
}

// Validate validates the entity extraction and merge settings.
func (e KnowledgeEntitiesConfig) Validate() []ValidationError {
	var errs []ValidationError
	if e.MaxWindows < 0 {
		errs = append(errs, ValidationError{
			Field:   "knowledge.entities.max_windows",
			Message: fmt.Sprintf("must not be negative (0 is the default); got %d", e.MaxWindows),
		})
	}
	return append(errs, e.Merge.Validate()...)
}

// Defaults of the semantic entity merge. They are starting values; the
// consolidation eval fixes the shipped ones (ADR-087 section 2).
const (
	DefaultEntityMergeAutoThreshold   = 0.90
	DefaultEntityMergeReviewThreshold = 0.80
	DefaultEntityMergeJaroWinkler     = 0.92
	DefaultEntityMergeBatch           = 8
)

// EntityMergeConfig tunes the semantic merge of entities named in
// different languages (knowledge.entities.merge.*).
type EntityMergeConfig struct {
	// AutoThreshold is the cosine of two label vectors at or above which
	// a pair may merge on its own evidence (with a corroboration signal
	// and a model verdict "same"). A lexical match needs no cosine.
	// Default 0.90.
	AutoThreshold float64 `mapstructure:"auto_threshold" yaml:"auto_threshold"`
	// ReviewThreshold is the cosine at or above which a pair is a
	// candidate and enters the review queue. Default 0.80.
	ReviewThreshold float64 `mapstructure:"review_threshold" yaml:"review_threshold"`
	// JaroWinkler is the Jaro-Winkler score of two match keys at or
	// above which they are a lexical candidate. Default 0.92.
	JaroWinkler float64 `mapstructure:"jaro_winkler" yaml:"jaro_winkler"`
	// Batch is how many pairs one adjudication call carries (1 to 16).
	// Default 8.
	Batch int `mapstructure:"batch" yaml:"batch"`
}

// Validate refuses a threshold outside [0, 1] (0 means the default), a
// review threshold above the auto one, and a batch outside 0..16 (0
// means the default).
func (m EntityMergeConfig) Validate() []ValidationError {
	var errs []ValidationError
	for field, v := range map[string]float64{
		"knowledge.entities.merge.auto_threshold":   m.AutoThreshold,
		"knowledge.entities.merge.review_threshold": m.ReviewThreshold,
		"knowledge.entities.merge.jaro_winkler":     m.JaroWinkler,
	} {
		if v < 0 || v > 1 {
			errs = append(errs, ValidationError{Field: field, Message: fmt.Sprintf("must be a number from 0 to 1 (0 is the default); got %v", v)})
		}
	}
	if m.ReviewThreshold > m.AutoThreshold && m.AutoThreshold > 0 && m.ReviewThreshold <= 1 {
		errs = append(errs, ValidationError{Field: "knowledge.entities.merge.review_threshold",
			Message: fmt.Sprintf("must not be above auto_threshold (%v); got %v", m.AutoThreshold, m.ReviewThreshold)})
	}
	if m.Batch < 0 || m.Batch > 16 {
		errs = append(errs, ValidationError{Field: "knowledge.entities.merge.batch", Message: fmt.Sprintf("must be between 1 and 16 (0 is the default); got %d", m.Batch)})
	}
	return errs
}

// Validate validates the knowledge settings.
func (k KnowledgeConfig) Validate() []ValidationError {
	return append(k.Entities.Validate(), k.Claims.Validate()...)
}
