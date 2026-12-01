package config

import (
	"fmt"
	"time"
)

// Defaults of composition (ADR-087 section 5).
const (
	DefaultComposeBudgetUSD   = 0.25
	DefaultComposeMaxCalls    = 10
	DefaultComposeMaxGroups   = 8
	DefaultComposeParallel    = 2
	DefaultComposeInputTokens = 6000
	DefaultComposePages       = 5
	DefaultComposeCallTimeout = 3 * time.Minute
	maxComposeMaxCalls        = 50
)

// KnowledgeComposeConfig bounds and gates composition (knowledge.compose.*).
// A zero value takes the default, except for the two switches, which are
// off.
type KnowledgeComposeConfig struct {
	// BudgetUSD is the most a request may spend at a hosted provider.
	// Default 0.25. A request's --budget overrides it.
	BudgetUSD float64 `mapstructure:"budget_usd" yaml:"budget_usd"`
	// AllowHostedForShared lets a viewer who is not the owner (shared,
	// steward) have their request written by a hosted provider. Default
	// false: it is denied.
	AllowHostedForShared bool `mapstructure:"allow_hosted_for_shared" yaml:"allow_hosted_for_shared"`
	// LocalOnly forces the writer to a local provider: a hosted one is
	// refused with the reason. Default false.
	LocalOnly bool `mapstructure:"local_only" yaml:"local_only"`
	// MaxCalls caps the model calls of one request, retries included.
	// Default 10.
	MaxCalls int `mapstructure:"max_calls" yaml:"max_calls"`
	// MaxGroups caps the group calls of a fat topic. Default 8.
	MaxGroups int `mapstructure:"max_groups" yaml:"max_groups"`
	// Parallel is how many group calls run at once. Default 2.
	Parallel int `mapstructure:"parallel" yaml:"parallel"`
	// InputTokens caps the estimated input tokens of one call. Default
	// 6000, sized for local models.
	InputTokens int `mapstructure:"input_tokens" yaml:"input_tokens"`
	// Pages is how many pages of the knowledge set a request reads before
	// writing. Default 5.
	Pages int `mapstructure:"pages" yaml:"pages"`
	// CallTimeout bounds one model call: not every provider honors a
	// reply-token cap. Default 3m.
	CallTimeout time.Duration `mapstructure:"call_timeout" yaml:"call_timeout"`
}

// Validate refuses a negative bound and a call cap above 50.
func (c KnowledgeComposeConfig) Validate() []ValidationError {
	var errs []ValidationError
	for field, v := range map[string]int{
		"knowledge.compose.max_calls":    c.MaxCalls,
		"knowledge.compose.max_groups":   c.MaxGroups,
		"knowledge.compose.parallel":     c.Parallel,
		"knowledge.compose.input_tokens": c.InputTokens,
		"knowledge.compose.pages":        c.Pages,
	} {
		if v < 0 {
			errs = append(errs, ValidationError{Field: field, Message: fmt.Sprintf("must not be negative (0 is the default); got %d", v)})
		}
	}
	if c.MaxCalls > maxComposeMaxCalls {
		errs = append(errs, ValidationError{Field: "knowledge.compose.max_calls", Message: fmt.Sprintf("must be at most %d; got %d", maxComposeMaxCalls, c.MaxCalls)})
	}
	if c.BudgetUSD < 0 {
		errs = append(errs, ValidationError{Field: "knowledge.compose.budget_usd", Message: fmt.Sprintf("must not be negative (0 is the default); got %v", c.BudgetUSD)})
	}
	if c.CallTimeout < 0 {
		errs = append(errs, ValidationError{Field: "knowledge.compose.call_timeout", Message: fmt.Sprintf("must not be negative (0 is the default); got %v", c.CallTimeout)})
	}
	return errs
}
