package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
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
	// OriginalsDeleted counts the captured files removed from redacted
	// objects (dropOriginals); one another object holds stays stored.
	OriginalsDeleted int `json:"originals_deleted"`
	SkippedHeld      int `json:"skipped_held"`
	// KeyUnavailable counts the objects left because a sealed set note
	// cannot be erased while the key is down; each counts in Errors too.
	KeyUnavailable int `json:"key_unavailable"`
	// SealedLeft counts the encrypted objects left because their scope is
	// within content the sweep does not read; each counts in Errors too.
	SealedLeft int `json:"sealed_left"`
	// PartialLeft counts the objects left whole, past their expiry, because
	// it covers only part of them (expiry.ErrPartialOff).
	PartialLeft int `json:"partial_left"`
	// Changed counts the objects written between the listing and the
	// sweep's own write: left for the next sweep, which reads them again.
	Changed int `json:"changed"`
	Errors  int `json:"errors"`
}

// DefaultExpiryExamineMax is the most rows one sweep examines.
const DefaultExpiryExamineMax = 1000

// expiryPosition is where a sweep that did not reach the end of the list
// stopped, for the next to go on from.
type expiryPosition struct {
	mu    sync.Mutex
	after storage.ExpiryCursor
}

// SetExpirySpanLocator installs an optional LLM-backed SpanLocator used for
// free-form natural-language expiry_scope instructions.
func (s *Service) SetExpirySpanLocator(loc expiry.SpanLocator) {
	s.expiryLocator = loc
}

// AllowPartialExpiry turns on the expiry of part of an object, for tests of
// the redaction. No setting reaches it: the redaction does not clean what
// was derived from the object (expiry.ErrPartialOff).
func (s *Service) AllowPartialExpiry() { s.partialExpiry = true }

// refusePartialExpiry refuses an expiry scope while partial expiry is off.
func (s *Service) refusePartialExpiry(scope string) error {
	if s.partialExpiry {
		return nil
	}
	if err := expiry.RefusePartial(scope); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidSubmission, err)
	}
	return nil
}

// SetObjectExpiry sets expires_at (UTC) on an existing object, and an
// expiry_scope where partial expiry is on (refused otherwise). Refuses held
// objects with ErrObjectHeld.
func (s *Service) SetObjectExpiry(ctx context.Context, id string, at time.Time, scope string) error {
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("%w: object id is required", ErrInvalidSubmission)
	}
	if at.IsZero() {
		return fmt.Errorf("%w: expires_at is required", ErrInvalidSubmission)
	}
	if err := s.refusePartialExpiry(scope); err != nil {
		return err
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
	return s.eraseObject(ctx, id, reason, true, nil)
}

// rowAsListed is the guard of an erasure decided from a row read
// earlier: storage.ErrObjectChanged when the row has been written since,
// its expiry cancelled or moved included.
func (s *Service) rowAsListed(listed *storage.KnowledgeObject) func(context.Context) error {
	return func(ctx context.Context) error {
		now, err := s.Store(ctx).Objects().Get(ctx, listed.ID)
		if err != nil {
			return err
		}
		if now.ChangeSeq != listed.ChangeSeq {
			return fmt.Errorf("object %s: %w", listed.ID, storage.ErrObjectChanged)
		}
		return nil
	}
}

// eraseObject is EraseObject; without sweep it leaves the placeholder
// entities to the caller, which erases several objects and sweeps once
// (sweepPlaceholders). guard, when set, runs after the checks and before
// the first thing is changed, and stops the erasure with its error.
func (s *Service) eraseObject(ctx context.Context, id, reason string, sweep bool, guard func(context.Context) error) (*EraseResult, error) {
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
	// Held objects stay, so a sweep meets them again each time: refused
	// before the entity pages are listed.
	if err := checkClosureHolds(ctx, drv.Holds(), closureOrder, nil); err != nil {
		return nil, err
	}
	affectedPages, err := findAffectedEntityPages(ctx, drv.Objects(), closureSet)
	if err != nil {
		return nil, fmt.Errorf("erase object %s: find entity pages: %w", id, err)
	}
	if err := checkClosureHolds(ctx, drv.Holds(), nil, affectedPages); err != nil {
		return nil, err
	}
	notes, err := s.objectNoteStep(ctx, drv, closureOrder, closureSet)
	if err != nil {
		return nil, fmt.Errorf("erase object %s: %w", id, err)
	}
	if guard != nil {
		if err := guard(ctx); err != nil {
			return nil, fmt.Errorf("erase object %s: %w", id, err)
		}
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

// SweepExpired processes up to limit objects whose expires_at <= now, in
// expiry order. Objects with an empty ExpiryScope are fully erased via
// EraseObject. Objects with a non-empty natural-language ExpiryScope, set
// before partial expiry was switched off or synced from elsewhere, are left
// whole and counted; where it is on they are selectively redacted in place
// and their ExpiresAt/ExpiryScope cleared.
// The placeholder entities nothing mentions any more go once, at the end.
//
// An object the sweep leaves in place (held, sealed, failed) does not
// count toward limit: the sweep reads on past it. It examines at most
// DefaultExpiryExamineMax rows, and the next sweep goes on from where a
// sweep stopped, starting over once the list has ended. What is left is
// counted in the result and logged once per sweep; each object at debug.
func (s *Service) SweepExpired(ctx context.Context, now time.Time, limit int) (*ExpirySweepResult, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	drv := s.Store(ctx)
	examineMax := s.expiryExamineMax
	if examineMax <= 0 {
		examineMax = DefaultExpiryExamineMax
	}
	pageSize := limit
	if pageSize <= 0 || pageSize > examineMax {
		pageSize = examineMax
	}

	s.expiryAt.mu.Lock()
	defer s.expiryAt.mu.Unlock()
	after := s.expiryAt.after
	resumed := after.ID != ""

	out := &ExpirySweepResult{DeletedIDs: []string{}}
	processed, ended := 0, false
	firstLeft := ""
	for !ended && out.Checked < examineMax && (limit <= 0 || processed < limit) {
		page, err := drv.Objects().ListExpired(ctx, now.UTC(), after, min(pageSize, examineMax-out.Checked))
		if err != nil {
			return nil, fmt.Errorf("sweep expired: list: %w", err)
		}
		ended = len(page) < min(pageSize, examineMax-out.Checked)
		for _, obj := range page {
			if limit > 0 && processed >= limit {
				ended = false
				break
			}
			// Read before the redaction clears it.
			after = storage.ExpiryCursorOf(obj)
			out.Checked++
			left := out.left()
			if s.expireObject(ctx, obj, now.UTC(), out) {
				processed++
			}
			if firstLeft == "" && out.left() > left {
				firstLeft = obj.ID
			}
		}
	}
	s.expiryAt.stopped(after, ended, !resumed && limit > 0 && processed >= limit)

	logExpiryLeft(out, firstLeft)
	s.sweepExpiredPlaceholders(ctx, drv, out)
	return out, nil
}

// sweepExpiredPlaceholders removes the placeholder entities nothing
// mentions any more, after a sweep that met objects or one that owes it.
func (s *Service) sweepExpiredPlaceholders(ctx context.Context, drv storage.StorageDriver, out *ExpirySweepResult) {
	if out.Checked == 0 && !s.sweepOwed.Load() {
		return
	}
	_, err := sweepPlaceholders(ctx, drv)
	s.sweepOwed.Store(err != nil)
	if err != nil {
		out.Errors++
		slog.Warn("expiry sweep: placeholder entities left for the next run")
		slog.Debug("expiry sweep: placeholder sweep failed", "error", err)
	}
}

// stopped records where a sweep stopped. One that reached the end of the
// list, or started at the front and filled its limit, starts at the front
// next; one that stopped short, or went on from a stop, goes on.
func (p *expiryPosition) stopped(after storage.ExpiryCursor, ended, filledFromFront bool) {
	if ended || filledFromFront {
		after = storage.ExpiryCursor{}
	}
	p.after = after
}

// leftChanged counts an object written while the sweep had it.
func leftChanged(out *ExpirySweepResult, id string) {
	out.Changed++
	slog.Debug("expiry sweep: object written since it was listed, left for the next sweep", "object_id", id)
}

// left counts what the sweep left in place.
func (r *ExpirySweepResult) left() int {
	return r.Errors + r.SkippedHeld + r.Changed + r.PartialLeft
}

// logExpiryLeft logs one line for what a sweep left in place: a warning
// when something failed or has a partial expiry, debug when holds or writes alone kept objects. The sweep
// runs every interval, and the objects are named at debug.
func logExpiryLeft(out *ExpirySweepResult, first string) {
	if out.left() == 0 {
		return
	}
	failed := out.Errors - out.KeyUnavailable - out.SealedLeft
	attrs := []any{
		"count", out.left(), "partial", out.PartialLeft, "held", out.SkippedHeld, "changed", out.Changed,
		"key_unavailable", out.KeyUnavailable, "sealed", out.SealedLeft, "failed", failed,
		"first_object_id", first,
	}
	level := slog.LevelDebug
	if out.Errors > 0 || out.PartialLeft > 0 {
		level = slog.LevelWarn
	}
	slog.Log(context.Background(), level, "expiry sweep: expired objects left in place", attrs...)
}

// expireObject erases or redacts one expired object and reports whether it
// did; what it leaves in place is counted in out.
func (s *Service) expireObject(ctx context.Context, obj *storage.KnowledgeObject, now time.Time, out *ExpirySweepResult) bool {
	if strings.TrimSpace(obj.ExpiryScope) == "" {
		res, err := s.eraseObject(ctx, obj.ID, "ttl_expired", false, s.rowAsListed(obj))
		if err != nil {
			switch {
			case errors.Is(err, storage.ErrNotFound):
				return false // gone since it was listed
			case errors.Is(err, storage.ErrObjectChanged):
				leftChanged(out, obj.ID)
				return false
			case errors.Is(err, storage.ErrObjectHeld):
				out.SkippedHeld++
				slog.Debug("expiry sweep: skipping held object", "object_id", obj.ID)
				return false
			}
			out.Errors++
			if errors.Is(err, ErrSealedPageNoteUnerasable) {
				out.KeyUnavailable++
				slog.Debug("expiry sweep: object left until the key is available", "object_id", obj.ID)
				return false
			}
			slog.Debug("expiry sweep: erase failed", "object_id", obj.ID, "error", err)
			var left *ErasureIncompleteError
			if !errors.As(err, &left) {
				return false
			}
			slog.Warn("expiry sweep: object erased, but text about it may remain", "object_id", obj.ID, "pages", left.Pages)
		}
		out.DeletedIDs = append(out.DeletedIDs, res.DeletedIDs...)
		out.DerivedDeletedIDs = append(out.DerivedDeletedIDs, res.DerivedDeletedIDs...)
		return len(res.DeletedIDs) > 0 // none: gone since it was listed
	}

	if !s.partialExpiry {
		out.PartialLeft++
		slog.Debug("expiry sweep: object left whole, its expiry covers part of it", "object_id", obj.ID)
		return false
	}
	scope := obj.ExpiryScope
	originals, err := s.redactExpiredObject(ctx, obj, now)
	out.OriginalsDeleted += originals
	if err != nil {
		switch {
		case errors.Is(err, storage.ErrNotFound):
			return false
		case errors.Is(err, storage.ErrObjectChanged):
			leftChanged(out, obj.ID)
			return false
		case errors.Is(err, storage.ErrObjectHeld):
			out.SkippedHeld++
			slog.Debug("expiry sweep: skipping held object for selective redaction", "object_id", obj.ID)
			return false
		}
		out.Errors++
		if errors.Is(err, errExpirySealed) {
			out.SealedLeft++
		}
		slog.Debug("expiry sweep: selective redaction failed", "object_id", obj.ID, "scope", scope, "error", err)
		return false
	}
	out.RedactedIDs = append(out.RedactedIDs, obj.ID)
	return true
}

// redactExpiredObject redacts obj by its scope and reports how many
// originals that deleted.
func (s *Service) redactExpiredObject(ctx context.Context, obj *storage.KnowledgeObject, now time.Time) (int, error) {
	drv := s.Store(ctx)
	if drv.Holds() != nil {
		held, err := drv.Holds().IsHeld(ctx, obj.ID)
		if err != nil {
			return 0, err
		}
		if held {
			return 0, fmt.Errorf("object %s: %w", obj.ID, storage.ErrObjectHeld)
		}
	}

	scope := strings.TrimSpace(obj.ExpiryScope)
	plan := expiry.ClassifyScope(scope)

	// A scope that redacts within the content has to read it. Sealed
	// content is not read here, so such an object is left as it is, its
	// expiry set, and reported on every sweep.
	examines := !plan.RawContent && (len(plan.Patterns) > 0 || plan.NeedsLLM)
	if examines && obj.Encrypted {
		return 0, fmt.Errorf("object %s: %w", obj.ID, errExpirySealed)
	}
	before := heldBlobsOf(obj)
	originals := originalKeysOf(obj)

	// Hydrate blob-backed RawContent before pattern redaction if needed.
	hydrated := false
	if _, ok := obj.ContentRef(obj.RawContent); ok && examines {
		if err := s.hydrateForExpiry(ctx, obj); err != nil {
			return 0, fmt.Errorf("hydrate content for selective expiry: %w", err)
		}
		hydrated = true
	}
	// Text that is the content stays it after redaction.
	textIsContent := obj.TextContent == obj.RawContent

	replacements, fromOriginal, err := applyExpiryRedaction(ctx, obj, scope, plan, s.expiryLocator)
	if err != nil {
		return 0, err
	}

	obj.ExpiresAt = nil
	obj.ExpiryScope = ""
	obj.UpdatedAt = now
	if obj.Metadata == nil {
		obj.Metadata = map[string]any{}
	}
	obj.Metadata[storage.ExpiryRedactedAtMeta] = now.Format(time.RFC3339)
	obj.Metadata[storage.ExpiryRedactedScopeMeta] = scope

	row, err := s.rowWithoutOldBlob(ctx, obj, before, redactedContent{
		touched: plan.RawContent || examines, hydrated: hydrated, textIsContent: textIsContent,
	})
	if err != nil {
		return 0, err
	}

	deleted := 0
	if fromOriginal {
		deleted = dropOriginals(row, originals)
	}

	uctx, ev := s.announce(ctx, events.TopicObjectUpdated, "service.expiry", obj.ID, events.ObjectUpdatedPayload{
		ObjectID: obj.ID,
		Type:     obj.Type,
		Fields:   []string{"expiry_redacted"},
	})
	// Only over the row as listed: one written since (an edit, a cancelled
	// or moved expiry) is read again by a later sweep.
	if err := drv.Objects().UpdateUnchanged(uctx, row, obj.ChangeSeq); err != nil {
		return 0, err
	}
	s.publish(ctx, ev)
	// The row is written and its expiry cleared, so no later sweep comes
	// back to it: a failure here skips neither the release nor the audit.
	// A blob the release leaves behind is the orphan sweep's.
	ensureErr := blob.Ensure(ctx, drv.Blobs(), row)
	releaseReplaced(ctx, drv, before.keys, row)

	if drv.AuditLog() != nil {
		_ = drv.AuditLog().Append(ctx, &storage.AuditEntry{
			ID:        uuid.New().String(),
			EventType: "object.expiry_redacted",
			ObjectID:  obj.ID,
			Actor:     "system:expiry",
			Payload: map[string]any{
				"scope":             scope,
				"replacements":      replacements,
				"originals_deleted": deleted,
			},
			CreatedAt: now,
		})
	}
	return deleted, ensureErr
}

// errExpirySealed is why a selective expiry leaves an encrypted object.
var errExpirySealed = errors.New("encrypted content cannot be redacted selectively: the object keeps its expiry")

// heldBlobs is what a row holds before a redaction rewrites it.
type heldBlobs struct {
	// keys are the blobs the row holds, those only metadata names
	// included: what it no longer holds once written is released.
	keys []string
	// contentKey and contentType are metadata.blob_key and its type,
	// truncated the flag of a text_content that is a prefix of the content.
	contentKey  string
	contentType any
	truncated   any
}

func heldBlobsOf(obj *storage.KnowledgeObject) heldBlobs {
	key, _ := obj.Metadata[storage.ArtifactMetaBlobKey].(string)
	return heldBlobs{keys: blob.Keys(obj), contentKey: key, contentType: obj.Metadata["blob_content_type"],
		truncated: obj.Metadata[pipesteps.MetaTextTruncated]}
}

// redactedContent says what a redaction did with the content.
type redactedContent struct {
	touched       bool // cleared, or redacted within
	hydrated      bool // read from its blob to be redacted
	textIsContent bool
}

// rowWithoutOldBlob is the row to write for redacted obj. It lets go of
// the blob of the content as it was: redacted content gets the key of its
// own bytes, and content the scope left as it was gets the same one back.
func (s *Service) rowWithoutOldBlob(ctx context.Context, obj *storage.KnowledgeObject, before heldBlobs, c redactedContent) (*storage.KnowledgeObject, error) {
	if !c.touched {
		if before.truncated != nil {
			obj.Metadata[pipesteps.MetaTextTruncated] = before.truncated
		}
		// Sealed content holds its ref itself, so metadata.blob_key alone
		// names its blob: it stays with the content.
		if obj.Encrypted && obj.OwnsBlob(before.contentKey) {
			obj.Metadata[storage.ArtifactMetaBlobKey] = before.contentKey
			if before.contentType != nil {
				obj.Metadata["blob_content_type"] = before.contentType
			}
		}
		return obj, nil
	}
	for _, k := range []string{storage.ArtifactMetaBlobKey, "blob_original_size", "blob_content_type", pipesteps.MetaTextTruncated} {
		delete(obj.Metadata, k)
	}
	if !c.hydrated {
		return obj, nil
	}
	if c.textIsContent {
		obj.TextContent = obj.RawContent
	}
	return s.storable(ctx, obj)
}

// releaseReplaced deletes each blob of held that row no longer holds and
// no other row does. One left behind is the orphan sweep's.
func releaseReplaced(ctx context.Context, drv storage.StorageDriver, held []string, row *storage.KnowledgeObject) {
	if drv.Blobs() == nil {
		return
	}
	kept := blob.Keys(row)
	for _, key := range held {
		if slices.Contains(kept, key) {
			continue
		}
		if err := blob.Release(ctx, drv, key); err != nil {
			slog.Warn("expiry: replaced blob left for the sweep", "object_id", row.ID)
			slog.Debug("expiry: replaced blob not released", "object_id", row.ID, "error", err)
		}
	}
}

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

func applyExpiryRedaction(ctx context.Context, obj *storage.KnowledgeObject, scope string, plan expiry.ScopePlan, loc expiry.SpanLocator) (replacements int, fromOriginal bool, err error) {
	// fromOriginal: the redaction changed the content or a summary, text
	// the original holds.
	if plan.RawContent {
		fromOriginal = obj.RawContent != "" || obj.TextContent != ""
		obj.RawContent = ""
		obj.TextContent = ""
		replacements++
	} else {
		n, err := redactObjectTextFields(ctx, obj, scope, plan, loc)
		if err != nil {
			return 0, false, err
		}
		fromOriginal = n > 0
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
			return 0, false, err
		}
		obj.InboxNote = out
		replacements += n
	}
	return replacements, fromOriginal, nil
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
