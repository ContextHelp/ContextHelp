package service

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/mentions"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
)

// suggestFeedbackStore is the driver's feedback store; nil when it keeps
// none.
func (s *Service) suggestFeedbackStore() storage.SuggestFeedbackStore {
	if p, ok := s.store.(storage.SuggestFeedbackProvider); ok {
		return p.SuggestFeedback()
	}
	return nil
}

// suggestTallies is the caller's feedback for keys. Feedback only
// ranks: a caller without a principal, a driver without the store or a
// failed read ranks without it.
func (s *Service) suggestTallies(ctx context.Context, kind string, keys []string) map[string]storage.SuggestTally {
	fs := s.suggestFeedbackStore()
	principal, err := feedbackPrincipal(ctx)
	if fs == nil || err != nil {
		return nil
	}
	t, err := fs.Tallies(ctx, principal, kind, keys)
	if err != nil {
		slog.WarnContext(ctx, "suggest: feedback not read", "class", storage.ErrorClass(err))
		slog.DebugContext(ctx, "suggest: feedback not read", "err", err)
		return nil
	}
	return t
}

// SuggestFeedbackMax caps the decisions one capture carries.
const SuggestFeedbackMax = 100

// SuggestionFeedback is one accept or dismiss of a suggested tag or
// mention, as a capture body carries it (suggestions_feedback).
type SuggestionFeedback struct {
	Value    string `json:"value"`
	Kind     string `json:"kind"`
	Accepted bool   `json:"accepted"`
}

// CheckSuggestionsFeedback validates a capture's suggestions_feedback
// without recording it, so a capture handler can refuse a bad body
// before it enqueues anything. ErrInvalidSuggest names the bad item.
// Feedback is the owner's: any from another caller is refused with
// storage.ErrRestrictedViewer (storage.ErrNoViewer without a viewer).
// An empty fb is always accepted.
func CheckSuggestionsFeedback(ctx context.Context, fb []SuggestionFeedback) error {
	if _, err := feedbackDecisions(fb); err != nil || len(fb) == 0 {
		return err
	}
	v, ok := sharing.FromContext(ctx)
	if !ok {
		return fmt.Errorf("suggest feedback: %w", storage.ErrNoViewer)
	}
	if !v.IsUnrestricted() {
		return fmt.Errorf("suggest feedback: owner only: %w", storage.ErrRestrictedViewer)
	}
	return nil
}

// RecordSuggestionsFeedback records the decisions a submitted capture
// carries (suggestions_feedback), for the caller. Feedback is recorded
// only with a capture: a draft never submitted leaves nothing. All items
// are checked first; one bad item records none (ErrInvalidSuggest).
// Only the kind, the value in compared form and the counters are
// stored. An empty fb records nothing and needs no viewer.
//
// A capture handler calls it after the capture is accepted, and treats
// a failure as the capture's success with feedback dropped.
func (s *Service) RecordSuggestionsFeedback(ctx context.Context, fb []SuggestionFeedback) error {
	ds, err := feedbackDecisions(fb)
	if err != nil || len(ds) == 0 {
		return err
	}
	principal, err := feedbackPrincipal(ctx)
	if err != nil {
		return err
	}
	fs := s.suggestFeedbackStore()
	if fs == nil {
		return fmt.Errorf("suggest feedback: %w", storage.ErrNotImplemented)
	}
	now := time.Now()
	for _, d := range ds {
		d.Principal, d.At = principal, now
		if err := fs.Record(ctx, d); err != nil {
			return fmt.Errorf("suggest feedback: %w", err)
		}
	}
	return nil
}

// feedbackDecisions is fb as decisions, every value in compared form.
func feedbackDecisions(fb []SuggestionFeedback) ([]storage.SuggestDecision, error) {
	if len(fb) > SuggestFeedbackMax {
		return nil, fmt.Errorf("%w: %d feedback items: at most %d", ErrInvalidSuggest, len(fb), SuggestFeedbackMax)
	}
	out := make([]storage.SuggestDecision, 0, len(fb))
	for i, f := range fb {
		key, err := feedbackKey(f.Kind, f.Value)
		if err != nil {
			return nil, fmt.Errorf("suggestions_feedback[%d]: %w", i, err)
		}
		out = append(out, storage.SuggestDecision{Kind: f.Kind, Key: key, Accepted: f.Accepted})
	}
	return out, nil
}

// feedbackKey is value in compared form: a tag's match key, a mention as
// a lower-case @namespace.name (the @ optional on input).
func feedbackKey(kind, value string) (string, error) {
	switch kind {
	case SuggestKindTag:
		label, err := taglabel.ParseOne(value)
		if err != nil {
			return "", fmt.Errorf("%w: %w", ErrInvalidSuggest, err)
		}
		return taglabel.MatchKey(label), nil
	case SuggestKindMention:
		v := strings.TrimSpace(value)
		if !strings.HasPrefix(v, "@") {
			v = "@" + v
		}
		if !mentions.IsToken(v) {
			return "", fmt.Errorf("%w: %q is not an @namespace.name mention", ErrInvalidSuggest, value)
		}
		return v, nil
	}
	return "", fmt.Errorf("%w: kind %q: want tag or mention", ErrInvalidSuggest, kind)
}

// feedbackPrincipal is whose feedback ctx carries: "" for the owner, the
// principal of a restricted viewer. A caller with no viewer is refused
// with storage.ErrNoViewer, the zero viewer (no principal) with
// storage.ErrRestrictedViewer: neither may write as the owner.
func feedbackPrincipal(ctx context.Context) (string, error) {
	v, ok := sharing.FromContext(ctx)
	if !ok {
		return "", fmt.Errorf("suggest feedback: %w", storage.ErrNoViewer)
	}
	if v.IsUnrestricted() {
		return "", nil
	}
	if id := v.PrincipalID(); id != "" {
		return id, nil
	}
	return "", fmt.Errorf("suggest feedback: no principal: %w", storage.ErrRestrictedViewer)
}
