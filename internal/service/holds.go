package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

var (
	// ErrInvalidHold is returned when a hold request is missing required
	// fields or violates reason length bounds (1..1000 chars).
	ErrInvalidHold = errors.New("invalid hold request")

	// ErrHoldAuthority is returned when a caller attempts to release a hold
	// owned by another authority (e.g., an operator releasing a bos hold).
	ErrHoldAuthority = errors.New("caller lacks authority over this hold")
)

const (
	maxHoldReasonLen      = 1000
	defaultOperatorSource = "operator"
)

// PlaceHoldOptions configures placing an object or source_key hold.
type PlaceHoldOptions struct {
	ObjectID  string `json:"object_id,omitempty"`
	SourceKey string `json:"source_key,omitempty"`
	HoldID    string `json:"hold_id"`
	Source    string `json:"source,omitempty"`
	Reason    string `json:"reason"`
	PlacedBy  string `json:"placed_by,omitempty"`
}

// ReleaseHoldOptions configures releasing an active hold.
type ReleaseHoldOptions struct {
	ObjectID   string `json:"object_id,omitempty"`
	SourceKey  string `json:"source_key,omitempty"`
	HoldID     string `json:"hold_id"`
	Source     string `json:"source,omitempty"`
	ReleasedBy string `json:"released_by,omitempty"`
	Reason     string `json:"reason"`
}

// PlaceHold validates and places an active hold on an object (by ObjectID)
// or all objects matching SourceKey. Returns the hold record(s) in force:
// an active hold is keyed by (object, source, hold id), so the operator and
// the access authority may each hold an object under the same hold id, and
// placing a hold its source already placed answers the stored hold.
// Only a context acting for the access authority places a hold under the
// authority's source; any other caller places operator holds.
func (s *Service) PlaceHold(ctx context.Context, opts PlaceHoldOptions) ([]storage.ObjectHold, error) {
	holdID := strings.TrimSpace(opts.HoldID)
	reason := strings.TrimSpace(opts.Reason)
	if holdID == "" {
		return nil, fmt.Errorf("%w: hold_id is required", ErrInvalidHold)
	}
	if reason == "" || len(reason) > maxHoldReasonLen {
		return nil, fmt.Errorf("%w: reason must be 1..%d characters", ErrInvalidHold, maxHoldReasonLen)
	}
	objID := strings.TrimSpace(opts.ObjectID)
	srcKey := strings.TrimSpace(opts.SourceKey)
	if objID == "" && srcKey == "" {
		return nil, fmt.Errorf("%w: object_id or source_key is required", ErrInvalidHold)
	}
	src, placedBy, err := actingAs(ctx, opts.Source, opts.PlacedBy)
	if err != nil {
		return nil, err
	}

	drv := s.Store(ctx)
	targets, err := resolveHoldTargets(ctx, drv, objID, srcKey)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	placed := make([]storage.ObjectHold, 0, len(targets))
	for _, target := range targets {
		h := &storage.ObjectHold{
			ObjectID:  target.id,
			SourceKey: target.sourceKey,
			HoldID:    holdID,
			Source:    src,
			Reason:    reason,
			PlacedBy:  placedBy,
			PlacedAt:  now,
		}
		stored, err := drv.Holds().Place(ctx, h)
		if err != nil {
			return nil, fmt.Errorf("place hold: %w", err)
		}
		// h is the hold in force under (object, source, hold id): the one
		// just stored, or the one this source placed before.
		placed = append(placed, *h)
		if !stored {
			continue
		}
		s.logHoldAudit(ctx, "hold.placed", h.ObjectID, placedBy, map[string]any{
			"hold_id":    holdID,
			"source":     src,
			"source_key": h.SourceKey,
			"reason":     reason,
		})
	}
	return placed, nil
}

// ReleaseHold releases the matching active hold(s) of the caller's source
// only: a hold another source placed under the same hold id stays in
// force. The authority's source is honored only from a context acting for
// the authority (WithAuthority); any other caller acts as the operator,
// and asking for the authority's source is refused with ErrNotAuthority
// before any hold is looked up. An operator release that matches only
// another source's holds is refused with ErrHoldAuthority.
func (s *Service) ReleaseHold(ctx context.Context, opts ReleaseHoldOptions) (int, error) {
	plan, err := s.planRelease(ctx, opts)
	if err != nil {
		return 0, err
	}
	drv := s.Store(ctx)
	now := time.Now().UTC()
	released := 0
	for _, h := range plan.holds {
		ok, rerr := drv.Holds().Release(ctx, h.ObjectID, h.Source, h.HoldID, plan.releasedBy, plan.reason, now)
		if rerr != nil {
			return released, fmt.Errorf("release hold %s on %s: %w", h.HoldID, h.ObjectID, rerr)
		}
		if ok {
			released++
			s.logHoldAudit(ctx, "hold.released", h.ObjectID, plan.releasedBy, map[string]any{
				"hold_id":        h.HoldID,
				"source":         plan.src,
				"source_key":     h.SourceKey,
				"release_reason": plan.reason,
			})
		}
	}
	return released, nil
}

// CheckReleaseHold reports, releasing nothing, whether ReleaseHold(opts)
// would be refused, with the same error. A caller releasing several
// source keys as one checks every key first, so a refusal on a later key
// leaves the holds on the earlier keys in force.
func (s *Service) CheckReleaseHold(ctx context.Context, opts ReleaseHoldOptions) error {
	_, err := s.planRelease(ctx, opts)
	return err
}

// holdRelease is what a release frees: the caller's source and actor,
// the release reason, and the active holds of that source it matches.
type holdRelease struct {
	src, releasedBy, reason string
	holds                   []storage.ObjectHold
}

// planRelease validates opts, resolves the caller's source and reads the
// holds a release would free, refusing as ReleaseHold does.
func (s *Service) planRelease(ctx context.Context, opts ReleaseHoldOptions) (holdRelease, error) {
	holdID := strings.TrimSpace(opts.HoldID)
	if holdID == "" {
		return holdRelease{}, fmt.Errorf("%w: hold_id is required", ErrInvalidHold)
	}
	objID := strings.TrimSpace(opts.ObjectID)
	srcKey := strings.TrimSpace(opts.SourceKey)
	src, releasedBy, err := actingAs(ctx, opts.Source, opts.ReleasedBy)
	if err != nil {
		return holdRelease{}, err
	}
	reason := strings.TrimSpace(opts.Reason)
	if len(reason) > maxHoldReasonLen {
		return holdRelease{}, fmt.Errorf("%w: reason exceeds %d characters", ErrInvalidHold, maxHoldReasonLen)
	}

	drv := s.Store(ctx)
	active, err := drv.Holds().ListAllActive(ctx, storage.HoldFilter{
		ObjectID:  objID,
		SourceKey: srcKey,
		HoldID:    holdID,
		Source:    src,
	})
	if err != nil {
		return holdRelease{}, fmt.Errorf("release hold: list active: %w", err)
	}
	if len(active) == 0 && src == defaultOperatorSource {
		if err := refuseOthersHold(ctx, drv, storage.HoldFilter{ObjectID: objID, SourceKey: srcKey, HoldID: holdID}); err != nil {
			return holdRelease{}, err
		}
	}
	return holdRelease{src: src, releasedBy: releasedBy, reason: reason, holds: active}, nil
}

// refuseOthersHold returns ErrHoldAuthority when filter matches an active
// hold of a source other than the operator's, so an operator release that
// finds none of its own says why rather than answering zero. (The
// authority releasing a hold it no longer holds answers zero: obligations
// are replayed and must not fail on an operator hold of the same id.)
func refuseOthersHold(ctx context.Context, drv storage.StorageDriver, filter storage.HoldFilter) error {
	filter.Limit = 1
	others, err := drv.Holds().ListAllActive(ctx, filter)
	if err != nil {
		return fmt.Errorf("release hold: list active: %w", err)
	}
	if len(others) > 0 {
		return fmt.Errorf("%w: hold %s belongs to authority %q", ErrHoldAuthority, others[0].HoldID, others[0].Source)
	}
	return nil
}

// ListHolds lists active holds matching filter.
func (s *Service) ListHolds(ctx context.Context, filter storage.HoldFilter) ([]storage.ObjectHold, error) {
	return s.Store(ctx).Holds().ListAllActive(ctx, filter)
}

type holdTarget struct {
	id        string
	sourceKey string
}

func resolveHoldTargets(ctx context.Context, drv storage.StorageDriver, objID, srcKey string) ([]holdTarget, error) {
	if objID != "" {
		obj, err := drv.Objects().Get(ctx, objID)
		if err != nil {
			return nil, err
		}
		sk := srcKey
		if sk == "" {
			sk = obj.SourceKey
		}
		return []holdTarget{{id: obj.ID, sourceKey: sk}}, nil
	}
	objs, _, err := drv.Objects().List(ctx, storage.ObjectFilter{
		SourceKey: srcKey,
		Status:    storage.ObjectStatusAll,
	})
	if err != nil {
		return nil, fmt.Errorf("resolve hold targets for %q: %w", srcKey, err)
	}
	if len(objs) == 0 {
		// Record an address-level hold anchored on source_key even if no object exists yet.
		return []holdTarget{{id: "source:" + srcKey, sourceKey: srcKey}}, nil
	}
	out := make([]holdTarget, 0, len(objs))
	for _, o := range objs {
		out = append(out, holdTarget{id: o.ID, sourceKey: srcKey})
	}
	return out, nil
}

func (s *Service) logHoldAudit(ctx context.Context, eventType, objectID, actor string, payload map[string]any) {
	auditStore := s.Store(ctx).AuditLog()
	if auditStore == nil {
		return
	}
	entry := &storage.AuditEntry{
		ID:        uuid.New().String(),
		EventType: eventType,
		ObjectID:  objectID,
		Actor:     actor,
		Payload:   payload,
		CreatedAt: time.Now().UTC(),
	}
	if err := auditStore.Append(ctx, entry); err != nil {
		slog.Warn("hold: audit append (non-fatal)", "event", eventType, "object_id", objectID, "err", err)
	}
}
