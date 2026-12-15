// Package autopromote is the lateral brain's promotion policy: a
// probationary candidate that two distinct captured objects discovered is
// promoted to an entity. The instance only reports the facts (state,
// distinct discoveries) on the add answer; this package decides. The
// `ctxt lateral candidate add --auto-promote` command and the daemon's
// store adapter both call Apply, so there is one rule.
package autopromote

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
)

// DefaultThreshold is the number of distinct discovering parents that
// promotes a candidate.
const DefaultThreshold = 2

// EventName names the log record written when a candidate is promoted.
const EventName = "lateral.candidate.auto_promoted"

// Promoter is the part of dpkmsclient.Client Apply uses.
type Promoter interface {
	PromoteLateralCandidate(ctx context.Context, id string) (*dpkmsclient.LateralPromotion, error)
}

// Outcome reports what Apply did. Conflict is true when the instance
// refused the promotion with a clash (a slug or identity key held by
// another entity); nothing changed and it is not an error.
type Outcome struct {
	Promoted   bool
	Conflict   bool
	EntitySlug string
}

// Apply promotes the candidate an add answered about when it is
// probationary and at least threshold distinct parents discovered it. A
// threshold of zero or less disables auto-promotion. Any other state, an
// answer without a candidate, or too few discoveries does nothing. A
// clash (409) is logged at warn and reported in the Outcome, never as an
// error; any other promote failure is returned.
func Apply(ctx context.Context, p Promoter, res *dpkmsclient.LateralCandidateResult, identityKey string, threshold int, log *slog.Logger) (Outcome, error) {
	if log == nil {
		log = slog.Default()
	}
	if threshold <= 0 || res == nil || res.CandidateID == "" || res.State != "probationary" || res.Discoveries < threshold {
		return Outcome{}, nil
	}
	got, err := p.PromoteLateralCandidate(ctx, res.CandidateID)
	if err != nil {
		var re *dpkmsclient.RemoteError
		if errors.As(err, &re) && re.StatusCode == http.StatusConflict {
			log.Warn("lateral: auto-promote refused by a clash", "candidate_id", res.CandidateID, "identity_key", identityKey, "discoveries", res.Discoveries, "err", err)
			return Outcome{Conflict: true}, nil
		}
		return Outcome{}, err
	}
	log.Info(EventName, "candidate_id", res.CandidateID, "identity_key", identityKey, "discoveries", res.Discoveries, "entity_slug", got.EntitySlug)
	return Outcome{Promoted: true, EntitySlug: got.EntitySlug}, nil
}
