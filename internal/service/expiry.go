package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/expiry"
	pipesteps "github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blobref"
)

const expiredRedactionPlaceholder = "[EXPIRED]"

// ExpirySweepResult summarizes one pass of SweepExpired.
type ExpirySweepResult struct {
	Checked           int      `json:"checked"`
	DeletedIDs        []string `json:"deleted_ids"`
	DerivedDeletedIDs []string `json:"derived_deleted_ids,omitempty"`
	RedactedIDs       []string `json:"redacted_ids,omitempty"`
	SkippedHeld       int      `json:"skipped_held"`
	// KeyUnavailable counts the objects left because a sealed set note
	// cannot be erased while the key is down; each counts in Errors too.
	KeyUnavailable int `json:"key_unavailable"`
	Errors         int `json:"errors"`
}

// SetExpirySpanLocator installs an optional LLM-backed SpanLocator used for
// free-form natural-language expiry_scope instructions.
func (s *Service) SetExpirySpanLocator(loc expiry.SpanLocator) {
	s.expiryLocator = loc
}

// SetObjectExpiry sets expires_at (UTC) and optional natural-language
// expiry_scope on an existing object. Refuses held objects with ErrObjectHeld.
func (s *Service) SetObjectExpiry(ctx context.Context, id string, at time.Time, scope string) error {
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("%w: object id is required", ErrInvalidSubmission)
	}
	if at.IsZero() {
		return fmt.Errorf("%w: expires_at is required", ErrInvalidSubmission)
	}
	if err := s.refuseAuthorityRecordByID(ctx, id); err != nil {
		return err
	}
	return s.Store(ctx).Objects().SetExpiry(ctx, id, at.UTC(), strings.TrimSpace(scope))
}

// ClearObjectExpiry removes expires_at and expiry_scope from an existing
// object. Refuses held objects with ErrObjectHeld.
func (s *Service) ClearObjectExpiry(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("%w: object id is required", ErrInvalidSubmission)
	}
	if err := s.refuseAuthorityRecordByID(ctx, id); err != nil {
		return err
	}
	return s.Store(ctx).Objects().ClearExpiry(ctx, id)
}

// EraseObject erases a single object by ID along with its derived closure
// (derives_from / discovered_by), scrubs or deletes affected entity pages and
// topic_index entries, deletes the set notes of the pages the erased
// objects were the last captures of (pagesLeftBare, erasePageNotes),
// deletes unreferenced blobs immediately (grace=0), and enforces
// all-or-nothing hold protection across the closure and, for the notes
// it deletes, the set note rule (eraseNotesFirst). A page with another
// capture left keeps its note, and that note's holds do not stop the
// erasure. Unlike EraseBySourceKey, it does not write an erasure
// tombstone, and an erasure by source key deletes the note of every
// page it names, other captures left or not. As there, only the
// owner's erasure (the expiry sweep runs as the owner) has the set
// note step: any other caller's never touches or counts a note.
func (s *Service) EraseObject(ctx context.Context, id, reason string) (*EraseResult, error) {
	return s.eraseObject(ctx, id, reason, true)
}

// eraseObject is EraseObject; without sweep it leaves the placeholder
// entities to the caller, which erases several objects and sweeps once
// (sweepPlaceholders).
func (s *Service) eraseObject(ctx context.Context, id, reason string, sweep bool) (*EraseResult, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, fmt.Errorf("%w: object id is required", ErrInvalidSubmission)
	}
	drv := s.Store(ctx)
	res := &EraseResult{
		MatchedIDs: []string{id},
		DeletedIDs: []string{},
	}

	closureOrder, closureSet, err := collectDerivedClosure(ctx, drv.Edges(), []string{id})
	if err != nil {
		return nil, fmt.Errorf("erase object %s: collect derived: %w", id, err)
	}
	affectedPages, err := findAffectedEntityPages(ctx, drv.Objects(), closureSet)
	if err != nil {
		return nil, fmt.Errorf("erase object %s: find entity pages: %w", id, err)
	}
	if err := checkClosureHolds(ctx, drv.Holds(), closureOrder, affectedPages); err != nil {
		return nil, err
	}
	notes, err := s.objectNoteStep(ctx, drv, closureOrder, closureSet)
	if err != nil {
		return nil, fmt.Errorf("erase object %s: %w", id, err)
	}
	if res.PageNotesDeleted, err = s.eraseNotesFirst(ctx, notes); err != nil {
		return nil, fmt.Errorf("erase object %s: %w", id, err)
	}

	if err := s.redactEvents(ctx, closureOrder); err != nil {
		return nil, fmt.Errorf("erase object %s: %w", id, err)
	}
	if err := s.scrubReferences(ctx, drv, affectedPages, closureSet, res); err != nil {
		return nil, fmt.Errorf("erase object %s: %w", id, err)
	}
	if err := s.deleteErased(ctx, drv, "service.expiry", closureOrder, map[string]bool{id: true}, res); err != nil {
		return nil, fmt.Errorf("erase object %s: %w", id, err)
	}

	left := s.scrubLate(ctx, drv, closureOrder, closureSet, res)
	again, err := s.eraseNotesAfter(ctx, notes)
	res.PageNotesDeleted += again
	if err != nil {
		left.add(fmt.Errorf("set notes: %w", err))
	}

	payload := map[string]any{
		"reason":             reason,
		"deleted_count":      len(res.DeletedIDs),
		"derived_deleted":    len(res.DerivedDeletedIDs),
		"scrubbed_pages":     res.ScrubbedPages,
		"deleted_pages":      res.DeletedPages,
		"scrubbed_topic_ix":  res.ScrubbedTopicIndex,
		"page_notes_deleted": res.PageNotesDeleted,
	}
	if sweep {
		if res.DeletedEntities, err = sweepPlaceholders(ctx, drv); err != nil {
			left.add(err)
		}
		payload["deleted_entities"] = res.DeletedEntities
	}
	payload["incomplete"] = left.err() != nil
	if drv.AuditLog() != nil {
		_ = drv.AuditLog().Append(ctx, &storage.AuditEntry{
			ID:        uuid.New().String(),
			EventType: "object.expired",
			ObjectID:  id,
			Actor:     "system:expiry",
			Payload:   payload,
			CreatedAt: time.Now().UTC(),
		})
	}
	if err := left.err(); err != nil {
		return res, fmt.Errorf("erase object %s: %w", id, err)
	}
	return res, nil
}

// objectNoteStep is the set note step of the owner's erasure by id: the
// pages the erased objects were the last captures of (pagesLeftBare).
// Any other caller's erasure has none.
func (s *Service) objectNoteStep(ctx context.Context, drv storage.StorageDriver, closureOrder []string, closureSet map[string]bool) (*eraseNoteStep, error) {
	own, ok := s.asOwner(ctx)
	if !ok {
		return nil, nil
	}
	erased, err := erasedPages(ctx, drv.Objects(), closureOrder, "")
	if err != nil {
		return nil, err
	}
	pages, err := pagesLeftBare(ctx, own, erased, closureSet)
	if err != nil {
		return nil, err
	}
	return &eraseNoteStep{own: own, pages: pages}, nil
}

// SweepExpired processes up to limit objects whose expires_at <= now.
// Objects with an empty ExpiryScope are fully erased via EraseObject.
// Objects with a non-empty natural-language ExpiryScope are selectively
// redacted in place and their ExpiresAt/ExpiryScope cleared. The
// placeholder entities nothing mentions any more go once, at the end.
// Objects under an active hold are skipped cleanly until the hold is released.
// Objects left because the key is down (ErrSealedPageNoteUnerasable)
// count as errors and in KeyUnavailable, logged once per sweep with
// their count.
func (s *Service) SweepExpired(ctx context.Context, now time.Time, limit int) (*ExpirySweepResult, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	drv := s.Store(ctx)
	expired, err := drv.Objects().ListExpired(ctx, now.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("sweep expired: list: %w", err)
	}
	out := &ExpirySweepResult{
		Checked:    len(expired),
		DeletedIDs: []string{},
	}
	for _, obj := range expired {
		if strings.TrimSpace(obj.ExpiryScope) == "" {
			res, eerr := s.eraseObject(ctx, obj.ID, "ttl_expired", false)
			if eerr != nil {
				if errors.Is(eerr, storage.ErrObjectHeld) {
					out.SkippedHeld++
					slog.Debug("expiry sweep: skipping held object", "object_id", obj.ID)
					continue
				}
				out.Errors++
				if errors.Is(eerr, ErrSealedPageNoteUnerasable) {
					out.KeyUnavailable++
					slog.Debug("expiry sweep: object left until the key is available", "object_id", obj.ID)
					continue
				}
				slog.Debug("expiry sweep: erase failed", "object_id", obj.ID, "error", eerr)
				var left *ErasureIncompleteError
				if !errors.As(eerr, &left) {
					slog.Warn("expiry sweep: object not erased", "object_id", obj.ID)
					continue
				}
				slog.Warn("expiry sweep: object erased, but text about it may remain", "object_id", obj.ID, "pages", left.Pages)
			}
			out.DeletedIDs = append(out.DeletedIDs, res.DeletedIDs...)
			out.DerivedDeletedIDs = append(out.DerivedDeletedIDs, res.DerivedDeletedIDs...)
			continue
		}

		if rerr := s.redactExpiredObject(ctx, obj, now.UTC()); rerr != nil {
			if errors.Is(rerr, storage.ErrObjectHeld) {
				out.SkippedHeld++
				slog.Debug("expiry sweep: skipping held object for selective redaction", "object_id", obj.ID)
				continue
			}
			out.Errors++
			slog.Warn("expiry sweep: selective redaction failed", "object_id", obj.ID, "scope", obj.ExpiryScope, "error", rerr)
			continue
		}
		out.RedactedIDs = append(out.RedactedIDs, obj.ID)
	}
	if len(expired) > 0 || s.sweepOwed.Load() {
		_, err := sweepPlaceholders(ctx, drv)
		s.sweepOwed.Store(err != nil)
		if err != nil {
			out.Errors++
			slog.Warn("expiry sweep: placeholder entities left for the next run")
			slog.Debug("expiry sweep: placeholder sweep failed", "error", err)
		}
	}
	// One warning per sweep for what the key being down left: the
	// sweep runs every interval, and the objects are named at debug.
	if out.KeyUnavailable > 0 {
		slog.Warn("expiry sweep: expired objects left until the key is available: a sealed set note cannot be erased",
			"count", out.KeyUnavailable)
	}
	return out, nil
}

func (s *Service) redactExpiredObject(ctx context.Context, obj *storage.KnowledgeObject, now time.Time) error {
	drv := s.Store(ctx)
	if drv.Holds() != nil {
		held, err := drv.Holds().IsHeld(ctx, obj.ID)
		if err != nil {
			return err
		}
		if held {
			return fmt.Errorf("object %s: %w", obj.ID, storage.ErrObjectHeld)
		}
	}

	scope := strings.TrimSpace(obj.ExpiryScope)
	plan := expiry.ClassifyScope(scope)

	// A scope that redacts within the content has to read it. Sealed
	// content is not read here, so such an object is left as it is, its
	// expiry set, and reported on every sweep.
	examines := !plan.RawContent && (len(plan.Patterns) > 0 || plan.NeedsLLM)
	if examines && obj.Encrypted {
		return fmt.Errorf("object %s: %w", obj.ID, errExpirySealed)
	}
	// The blobs the row holds as it is, those only metadata names
	// included: what it no longer holds once written is released.
	held := blob.Keys(obj)
	blobKey, _ := obj.Metadata[storage.ArtifactMetaBlobKey].(string)
	blobType, hasBlobType := obj.Metadata["blob_content_type"]

	// Hydrate blob-backed RawContent before pattern redaction if needed.
	hydrated := false
	if _, ok := obj.ContentRef(obj.RawContent); ok && examines {
		if err := s.hydrateForExpiry(ctx, obj); err != nil {
			return fmt.Errorf("hydrate content for selective expiry: %w", err)
		}
		hydrated = true
	}
	// Text that is the content stays it after redaction.
	textIsContent := obj.TextContent == obj.RawContent

	replacements, err := applyExpiryRedaction(ctx, obj, scope, plan, s.expiryLocator)
	if err != nil {
		return err
	}

	obj.ExpiresAt = nil
	obj.ExpiryScope = ""
	obj.UpdatedAt = now
	if obj.Metadata == nil {
		obj.Metadata = map[string]any{}
	}
	obj.Metadata[storage.ExpiryRedactedAtMeta] = now.Format(time.RFC3339)
	obj.Metadata[storage.ExpiryRedactedScopeMeta] = scope

	// The row lets go of the blob of the content as it was: redacted
	// content gets the key of its own bytes, and content the scope left
	// as it was gets the same one back.
	row := obj
	switch {
	case plan.RawContent || examines:
		for _, k := range []string{storage.ArtifactMetaBlobKey, "blob_original_size", "blob_content_type", pipesteps.MetaTextTruncated} {
			delete(obj.Metadata, k)
		}
		if hydrated {
			if textIsContent {
				obj.TextContent = obj.RawContent
			}
			if row, err = s.storable(ctx, obj); err != nil {
				return err
			}
		}
	case obj.Encrypted && obj.OwnsBlob(blobKey):
		// The ref is inside the sealed content, so metadata.blob_key
		// alone names the content's blob: it stays with the content.
		obj.Metadata[storage.ArtifactMetaBlobKey] = blobKey
		if hasBlobType {
			obj.Metadata["blob_content_type"] = blobType
		}
	}

	uctx, ev := s.announce(ctx, events.TopicObjectUpdated, "service.expiry", obj.ID, events.ObjectUpdatedPayload{
		ObjectID: obj.ID,
		Type:     obj.Type,
		Fields:   []string{"expiry_redacted"},
	})
	if err := drv.Objects().Update(uctx, row); err != nil {
		return err
	}
	s.publish(ctx, ev)
	// The row is written and its expiry cleared, so no later sweep comes
	// back to it: a failure here skips neither the release nor the audit.
	// A blob the release leaves behind is the orphan sweep's.
	ensureErr := blob.Ensure(ctx, drv.Blobs(), row)
	if drv.Blobs() != nil {
		kept := blob.Keys(row)
		for _, key := range held {
			if slices.Contains(kept, key) {
				continue
			}
			if err := blob.Release(ctx, drv, key); err != nil {
				slog.Warn("expiry: replaced blob left for the sweep", "object_id", obj.ID, "error", err)
			}
		}
	}

	if drv.AuditLog() != nil {
		_ = drv.AuditLog().Append(ctx, &storage.AuditEntry{
			ID:        uuid.New().String(),
			EventType: "object.expiry_redacted",
			ObjectID:  obj.ID,
			Actor:     "system:expiry",
			Payload: map[string]any{
				"scope":        scope,
				"replacements": replacements,
			},
			CreatedAt: now,
		})
	}
	return ensureErr
}

// errExpirySealed is why a selective expiry leaves an encrypted object.
var errExpirySealed = errors.New("encrypted content cannot be redacted selectively: the object keeps its expiry")

// hydrateForExpiry is resolveContent for a redaction that writes the row
// back: binary content has no text, and none is made of its bytes.
func (s *Service) hydrateForExpiry(ctx context.Context, obj *storage.KnowledgeObject) error {
	noText := obj.TextContent == ""
	if err := s.resolveContent(ctx, obj); err != nil {
		return err
	}
	if noText && blobref.NeedsBlob(obj.RawContent) {
		obj.TextContent = ""
	}
	return nil
}

func applyExpiryRedaction(ctx context.Context, obj *storage.KnowledgeObject, scope string, plan expiry.ScopePlan, loc expiry.SpanLocator) (int, error) {
	replacements := 0
	if plan.RawContent {
		obj.RawContent = ""
		obj.TextContent = ""
		replacements++
	} else {
		n, err := redactObjectTextFields(ctx, obj, scope, plan, loc)
		if err != nil {
			return 0, err
		}
		replacements += n
	}
	if plan.Metadata {
		obj.Metadata = nil
		replacements++
	}
	// The anchor quotes the content as captured: whatever the scope
	// redacted, it goes.
	if _, ok := obj.Metadata[storage.MetadataAnchor]; ok {
		delete(obj.Metadata, storage.MetadataAnchor)
		replacements++
	}
	// An element capture's selectors and headings come from the page as
	// captured: whatever the scope redacted, they go too.
	if _, ok := obj.Metadata[storage.MetadataElements]; ok {
		delete(obj.Metadata, storage.MetadataElements)
		replacements++
	}
	if plan.InboxNote {
		obj.InboxNote = ""
		replacements++
	} else if !plan.RawContent && obj.InboxNote != "" {
		out, n, err := expiry.RedactText(ctx, obj.InboxNote, scope, expiredRedactionPlaceholder, plan, loc)
		if err != nil {
			return 0, err
		}
		obj.InboxNote = out
		replacements += n
	}
	return replacements, nil
}

func redactObjectTextFields(ctx context.Context, obj *storage.KnowledgeObject, scope string, plan expiry.ScopePlan, loc expiry.SpanLocator) (int, error) {
	total := 0
	var n int
	var err error
	if obj.RawContent, n, err = expiry.RedactText(ctx, obj.RawContent, scope, expiredRedactionPlaceholder, plan, loc); err != nil {
		return 0, err
	}
	total += n
	if obj.TextContent, n, err = expiry.RedactText(ctx, obj.TextContent, scope, expiredRedactionPlaceholder, plan, loc); err != nil {
		return 0, err
	}
	total += n
	for i, sum := range obj.Summaries {
		if obj.Summaries[i], n, err = expiry.RedactText(ctx, sum, scope, expiredRedactionPlaceholder, plan, loc); err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

// ExpirySweeper runs SweepExpired on a fixed cadence until ctx is cancelled.
type ExpirySweeper struct {
	Sweep    func(ctx context.Context, now time.Time) error
	Interval time.Duration
}

// Run executes an initial sweep and then sweeps on every Interval tick.
func (e *ExpirySweeper) Run(ctx context.Context) error {
	if e == nil || e.Sweep == nil {
		<-ctx.Done()
		return nil
	}
	interval := e.Interval
	if interval <= 0 {
		interval = time.Minute
	}
	if err := e.Sweep(ctx, time.Now().UTC()); err != nil && ctx.Err() == nil {
		slog.Warn("expiry sweeper: initial sweep failed", "error", err)
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case now := <-ticker.C:
			if err := e.Sweep(ctx, now.UTC()); err != nil && ctx.Err() == nil {
				slog.Warn("expiry sweeper: sweep failed", "error", err)
			}
		}
	}
}
