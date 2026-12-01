package config

import "fmt"

// KnowledgeConfig holds the settings of the consolidated knowledge layer
// (ADR-087).
type KnowledgeConfig struct {
	Entities KnowledgeEntitiesConfig `mapstructure:"entities" yaml:"entities"`
}

// KnowledgeEntitiesConfig holds the entity settings of the knowledge layer.
type KnowledgeEntitiesConfig struct {
	Merge EntityMergeConfig `mapstructure:"merge" yaml:"merge"`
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
func (k KnowledgeConfig) Validate() []ValidationError { return k.Entities.Merge.Validate() }
