package config

import "fmt"

// Defaults of consolidated retrieval (ADR-087 section 4). They are
// starting values; the consolidation eval fixes the shipped ones.
const (
	DefaultConsolidateSeed         = 20
	DefaultConsolidateQueryEntity  = 5
	DefaultConsolidateEntities     = 8
	DefaultConsolidateHubFraction  = 0.20
	DefaultConsolidateCandidates   = 400
	DefaultConsolidateStatements   = 60
	DefaultConsolidateEvidence     = 3
	DefaultConsolidatePerObject    = 5
	maxConsolidateStatementsConfig = 500
)

// KnowledgeConsolidateConfig bounds the knowledge set a consolidated
// retrieval returns (knowledge.consolidate.*). A zero value takes the
// default.
type KnowledgeConsolidateConfig struct {
	// Seed is how many objects of the hybrid search seed the set. Default 20.
	Seed int `mapstructure:"seed" yaml:"seed"`
	// MaxQueryEntities is how many entities the query may link to.
	// Default 5.
	MaxQueryEntities int `mapstructure:"max_query_entities" yaml:"max_query_entities"`
	// MaxEntities is how many entities a set expands. Default 8.
	MaxEntities int `mapstructure:"max_entities" yaml:"max_entities"`
	// HubFraction is the share of objects above which an entity is a hub
	// and is never expanded. Default 0.20.
	HubFraction float64 `mapstructure:"hub_fraction" yaml:"hub_fraction"`
	// MaxCandidates caps the claims a set starts from. Default 400.
	MaxCandidates int `mapstructure:"max_candidates" yaml:"max_candidates"`
	// MaxStatements caps the statements one page returns. Default 60.
	MaxStatements int `mapstructure:"max_statements" yaml:"max_statements"`
	// MaxEvidence caps the evidence entries of one statement. Default 3.
	MaxEvidence int `mapstructure:"max_evidence" yaml:"max_evidence"`
	// MaxPerObject caps the statements of one object on a page. Default 5.
	MaxPerObject int `mapstructure:"max_per_object" yaml:"max_per_object"`
}

// Validate refuses a negative count and a fraction outside [0, 1].
func (c KnowledgeConsolidateConfig) Validate() []ValidationError {
	var errs []ValidationError
	for field, v := range map[string]int{
		"knowledge.consolidate.seed":               c.Seed,
		"knowledge.consolidate.max_query_entities": c.MaxQueryEntities,
		"knowledge.consolidate.max_entities":       c.MaxEntities,
		"knowledge.consolidate.max_candidates":     c.MaxCandidates,
		"knowledge.consolidate.max_statements":     c.MaxStatements,
		"knowledge.consolidate.max_evidence":       c.MaxEvidence,
		"knowledge.consolidate.max_per_object":     c.MaxPerObject,
	} {
		if v < 0 {
			errs = append(errs, ValidationError{Field: field, Message: fmt.Sprintf("must not be negative (0 is the default); got %d", v)})
		}
	}
	if c.MaxStatements > maxConsolidateStatementsConfig {
		errs = append(errs, ValidationError{Field: "knowledge.consolidate.max_statements",
			Message: fmt.Sprintf("must be at most %d; got %d", maxConsolidateStatementsConfig, c.MaxStatements)})
	}
	if c.HubFraction < 0 || c.HubFraction > 1 {
		errs = append(errs, ValidationError{Field: "knowledge.consolidate.hub_fraction",
			Message: fmt.Sprintf("must be a number from 0 to 1 (0 is the default); got %v", c.HubFraction)})
	}
	return errs
}
