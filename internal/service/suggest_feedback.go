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
		slog.Warn("suggest: feedback not read", "err", err)
		return nil
	}
	return t
}

// RecordSuggestFeedback records that the caller accepted or dismissed
// value, a suggested tag or mention. Only the kind, the value in
// compared form and the counters are stored.
func (s *Service) RecordSuggestFeedback(ctx context.Context, kind, value string, accepted bool) error {
	key, err := feedbackKey(kind, value)
	if err != nil {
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
	return fs.Record(ctx, storage.SuggestDecision{
		Principal: principal, Kind: kind, Key: key, Accepted: accepted, At: time.Now(),
	})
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
