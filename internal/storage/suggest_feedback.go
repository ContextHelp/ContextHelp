package storage

import (
	"context"
	"time"
)

// SuggestFeedbackStore keeps, per principal, how often each suggested
// tag or mention was accepted and dismissed, for ranking later
// suggestions. It stores the decision counters only: never the content,
// URL or title the suggestion was made for.
//
// It is an optional driver surface (SuggestFeedbackProvider): callers
// pass the principal explicitly and read through the unscoped driver.
// Rows are recorded only from a submitted capture, and a principal's
// rows are deleted when it is revoked (PrincipalStore.Revoke).
type SuggestFeedbackStore interface {
	// Record adds one decision to the counters of (Principal, Kind, Key)
	// and sets its last-decided time to At.
	Record(ctx context.Context, d SuggestDecision) error
	// Tallies returns the counters stored for principal and kind, keyed
	// by key, for those of keys that have any. An empty keys returns an
	// empty map.
	Tallies(ctx context.Context, principal, kind string, keys []string) (map[string]SuggestTally, error)
}

// SuggestFeedbackProvider is a driver that keeps suggestion feedback.
type SuggestFeedbackProvider interface {
	SuggestFeedback() SuggestFeedbackStore
}

// SuggestDecision is one accept or dismiss of a suggested value.
type SuggestDecision struct {
	// Principal is who decided; empty is the instance owner.
	Principal string
	// Kind is "tag" or "mention".
	Kind string
	// Key is the value in compared form: a tag's match key, a mention's
	// @namespace.name.
	Key      string
	Accepted bool
	At       time.Time
}

// SuggestTally is how often a value was accepted and dismissed.
type SuggestTally struct {
	Accepted  int
	Dismissed int
}
