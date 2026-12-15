// Package autopromote is the lateral brain's promotion policy: a
// probationary candidate that two distinct posts discovered is promoted
// to an entity. The instance only reports the facts (state, distinct
// discoveries) on the add answer and in the candidate list; this package
// decides. `ctxt lateral candidate add --auto-promote`, the daemon's
// store adapter and the daemon's sweep all call into it, so there is one
// rule.
package autopromote

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
)

// DefaultThreshold is the number of distinct discovering posts that
// promotes a candidate. A threshold of 1 promotes on the first add.
const DefaultThreshold = 2

// EventName names the log record written when a candidate is promoted.
const EventName = "lateral.candidate.auto_promoted"

// Promoter is the part of dpkmsclient.Client Apply uses.
type Promoter interface {
	PromoteLateralCandidate(ctx context.Context, id string) (*dpkmsclient.LateralPromotion, error)
}

// Outcome reports what Apply did. Promoted is true only when this call
// created the entity. EntitySlug is set whenever the entity exists after
// the call. Conflict is true when the instance refused the promotion with
// a clash (a slug or identity key held by another entity); nothing
// changed, Err holds the refusal, and Apply itself still returns nil.
type Outcome struct {
	Promoted   bool
	Conflict   bool
	EntitySlug string
	Err        error
}

// Apply promotes the candidate an add answered about when it is
// probationary and at least threshold distinct posts discovered it. A
// threshold of zero or less disables auto-promotion. Any other state, an
// answer without a candidate, or too few discoveries does nothing. A
// clash (409) is logged at warn and reported in the Outcome, never as an
// error; any other promote failure is returned. An entity that already
// existed (a race or an interrupted promotion finished) is not a new
// promotion and writes no event.
func Apply(ctx context.Context, p Promoter, res *dpkmsclient.LateralCandidateResult, identityKey string, threshold int, log *slog.Logger) (Outcome, error) {
	if res == nil {
		return Outcome{}, nil
	}
	return apply(ctx, p, res.CandidateID, res.State, res.Discoveries, identityKey, threshold, log)
}

func apply(ctx context.Context, p Promoter, id, state string, discoveries int, identityKey string, threshold int, log *slog.Logger) (Outcome, error) {
	if log == nil {
		log = slog.Default()
	}
	if threshold <= 0 || id == "" || state != dpkmsclient.LateralStateProbationary || discoveries < threshold {
		return Outcome{}, nil
	}
	got, err := p.PromoteLateralCandidate(ctx, id)
	if err != nil {
		var re *dpkmsclient.RemoteError
		if errors.As(err, &re) && re.StatusCode == http.StatusConflict {
			log.Warn("lateral: auto-promote refused by a clash", "candidate_id", id, "identity_key", identityKey, "discoveries", discoveries, "err", err)
			return Outcome{Conflict: true, Err: err}, nil
		}
		return Outcome{}, err
	}
	if got.Existing {
		log.Debug("lateral: auto-promote found the entity already there", "candidate_id", id, "identity_key", identityKey, "discoveries", discoveries, "entity_slug", got.EntitySlug, "existing", true)
		return Outcome{EntitySlug: got.EntitySlug}, nil
	}
	log.Info(EventName, "candidate_id", id, "identity_key", identityKey, "discoveries", discoveries, "entity_slug", got.EntitySlug)
	return Outcome{Promoted: true, EntitySlug: got.EntitySlug}, nil
}

// SweepClient is the part of dpkmsclient.Client a Sweeper uses.
type SweepClient interface {
	Promoter
	ListLateralCandidates(ctx context.Context, q dpkmsclient.LateralCandidateQuery) ([]dpkmsclient.LateralCandidateInfo, string, error)
}

// DefaultSweepEvery, DefaultSweepLimit and MaxSweepPages bound a Sweeper:
// at most MaxSweepPages pages of Limit candidates are read at most once
// per Every.
const (
	DefaultSweepEvery = time.Minute
	DefaultSweepLimit = 50
	MaxSweepPages     = 4
)

// Sweeper retries what the add path could not finish: a promotion that
// failed for a reason other than a clash (the instance was down, a
// timeout) leaves a ready candidate that no later add may touch. Each
// Sweep lists the probationary candidates that reached Threshold, a few
// pages from where the last sweep stopped, and applies the rule to them;
// at the end of the list the next sweep starts over. A Sweeper is used
// from one goroutine.
type Sweeper struct {
	Client    SweepClient
	Threshold int
	Limit     int
	Every     time.Duration
	Log       *slog.Logger
	// Now is the clock; nil means time.Now.
	Now    func() time.Time
	last   time.Time
	cursor string
}

// Sweep runs one sweep, unless the previous one was less than Every ago
// or the threshold is off. It returns how many candidates it promoted. A
// failure to promote one candidate is logged and does not stop the rest;
// a failure to list is returned.
func (s *Sweeper) Sweep(ctx context.Context) (int, error) {
	if s.Threshold <= 0 {
		return 0, nil
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	every := s.Every
	if every <= 0 {
		every = DefaultSweepEvery
	}
	if t := now(); !s.last.IsZero() && t.Sub(s.last) < every {
		return 0, nil
	}
	s.last = now()
	limit := s.Limit
	if limit <= 0 {
		limit = DefaultSweepLimit
	}
	log := s.Log
	if log == nil {
		log = slog.Default()
	}
	promoted := 0
	for range MaxSweepPages {
		ready, next, err := s.Client.ListLateralCandidates(ctx, dpkmsclient.LateralCandidateQuery{
			State: dpkmsclient.LateralStateProbationary, MinDiscoveries: s.Threshold, Limit: limit, After: s.cursor,
		})
		if err != nil {
			return promoted, err
		}
		for _, c := range ready {
			out, err := apply(ctx, s.Client, c.CandidateID, c.State, c.Discoveries, c.IdentityKey, s.Threshold, log)
			if err != nil {
				log.Warn("lateral: sweep auto-promote failed", "candidate_id", c.CandidateID, "err", err)
				continue
			}
			if out.Promoted {
				promoted++
			}
		}
		s.cursor = next
		if next == "" {
			break
		}
	}
	return promoted, nil
}
