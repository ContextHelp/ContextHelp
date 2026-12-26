package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
)

// derivedEdgeTypes are incoming edge types (from derived -> to source)
// that denote an object derived from or discovered by the erased object.
var derivedEdgeTypes = map[string]bool{
	"derives_from":  true,
	"discovered_by": true,
}

// EraseBySourceOptions configures an erasure by source_key.
type EraseBySourceOptions struct {
	SourceKey    string `json:"source_key"`
	Tombstone    bool   `json:"tombstone"`
	Source       string `json:"source,omitempty"`
	ObligationID string `json:"obligation_id,omitempty"`
	ErasedBy     string `json:"erased_by,omitempty"`
}

// EraseResult summarizes what EraseBySourceKey removed and scrubbed.
type EraseResult struct {
	SourceKey          string   `json:"source_key"`
	MatchedIDs         []string `json:"matched_ids"`
	DeletedIDs         []string `json:"deleted_ids"`
	DerivedDeletedIDs  []string `json:"derived_deleted_ids,omitempty"`
	ScrubbedPages      int      `json:"scrubbed_pages"`
	DeletedPages       int      `json:"deleted_pages"`
	ScrubbedTopicIndex bool     `json:"scrubbed_topic_index"`
	TombstoneWritten   bool     `json:"tombstone_written"`
	// PageNotesDeleted counts the set note rows deleted with the pages
	// the erased objects were highlights of (plain and sealed).
	PageNotesDeleted int `json:"page_notes_deleted"`
	// DeletedEntities counts the placeholder entities deleted because
	// nothing mentions them any more; 0 for a restricted caller.
	DeletedEntities int `json:"deleted_entities"`
	// Resumed reports that an earlier erasure of the key deleted its
	// objects without finishing (ErrErasureIncomplete), and this one went
	// on from there.
	Resumed bool `json:"resumed,omitempty"`
}

// EraseBySourceKey erases every object matching opts.SourceKey across all
// statuses, plus all transitively derived objects (derives_from,
// discovered_by), scrubs or deletes affected entity pages and topic_index
// entries, deletes the set notes of the pages the erased objects were
// highlights of (erasePageNotes), deletes unreferenced blobs immediately
// (grace=0), optionally
// records an erasure tombstone, and writes a content-free audit log entry.
//
// Hold enforcement is all-or-nothing: if any matched object, derived object,
// or affected entity page carries an active hold, nothing is deleted and an
// error wrapping storage.ErrObjectHeld is returned. So is the set note
// rule (eraseNotesFirst): while a sealed note the key cannot name is
// stored, nothing is deleted and ErrSealedPageNoteUnerasable is
// returned. One failure comes after the deletion: ErrErasureIncomplete,
// with the result, when a page written meanwhile cannot be scrubbed.
//
// The set notes are the owner's: only the owner's erasure (the system's
// and an obligation's included, which run as the owner) has the set
// note step. Any other caller's erasure deletes only what its scoped
// store shows it, never a note, meets no hold on a note, and counts no
// note in PageNotesDeleted.
//
// Only a context acting for the access authority erases under the
// authority's source, or erases its records: an authority address as the
// key, a key a matched object that is an authority record is stored
// under, or a key whose derived objects hold one. Any other caller
// erases as the operator, and is refused with ErrNotAuthority before
// anything is erased or tombstoned.
func (s *Service) EraseBySourceKey(ctx context.Context, opts EraseBySourceOptions) (*EraseResult, error) {
	sourceKey := strings.TrimSpace(opts.SourceKey)
	if sourceKey == "" {
		return nil, fmt.Errorf("%w: source_key is required", ErrInvalidSubmission)
	}
	src, erasedBy, err := actingAs(ctx, opts.Source, opts.ErasedBy)
	if err != nil {
		return nil, err
	}
	opts.Source, opts.ErasedBy = src, erasedBy
	drv := s.Store(ctx)
	res := &EraseResult{
		SourceKey:  sourceKey,
		MatchedIDs: []string{},
		DeletedIDs: []string{},
	}

	plan, err := s.planEraseBySource(ctx, drv, sourceKey)
	if err != nil {
		return nil, err
	}
	res.Resumed = plan.resumed
	closureOrder, closureSet, affectedPages := plan.closureOrder, plan.closureSet, plan.affectedPages
	rootSet := make(map[string]bool, len(plan.roots))
	for _, id := range plan.roots {
		res.MatchedIDs = append(res.MatchedIDs, id)
		rootSet[id] = true
	}
	notes, err := s.sourceNoteStep(ctx, drv, plan, sourceKey)
	if err != nil {
		return nil, fmt.Errorf("erase by source %q: %w", sourceKey, err)
	}
	if res.PageNotesDeleted, err = s.eraseNotesFirst(ctx, notes); err != nil {
		return nil, fmt.Errorf("erase by source %q: %w", sourceKey, err)
	}

	if err := s.redactEvents(ctx, closureOrder); err != nil {
		return nil, fmt.Errorf("erase by source %q: %w", sourceKey, err)
	}
	if err := s.scrubReferences(ctx, drv, affectedPages, closureSet, res); err != nil {
		return nil, fmt.Errorf("erase by source %q: %w", sourceKey, err)
	}

	if err := s.deleteErased(ctx, drv, "service.erase", closureOrder, rootSet, res); err != nil {
		return nil, fmt.Errorf("erase by source %q: %w", sourceKey, err)
	}

	again, err := s.eraseNotesAfter(ctx, notes)
	res.PageNotesDeleted += again
	if err != nil {
		return nil, fmt.Errorf("erase by source %q: %w", sourceKey, err)
	}

	// The objects are gone: what fails from here on does not stop the
	// rest, and is reported once the erasure is on record.
	left := s.scrubLate(ctx, drv, closureOrder, closureSet, res)
	if res.DeletedEntities, err = sweepPlaceholders(ctx, drv); err != nil {
		left.add(err)
	}
	if opts.Tombstone && drv.Tombstones() != nil {
		if err := writeTombstone(ctx, drv.Tombstones(), sourceKey, opts); err != nil {
			left.add(fmt.Errorf("write tombstone: %w", err))
		} else {
			res.TombstoneWritten = true
		}
	}

	if err := left.err(); err != nil {
		if aerr := s.logErasureAudit(ctx, opts, res, closureOrder); aerr != nil {
			left.add(fmt.Errorf("record what is left, which a second run needs: %w", aerr))
		}
		return res, fmt.Errorf("erase by source %q: %w", sourceKey, err)
	}
	if err := s.logErasureAudit(ctx, opts, res, nil); err != nil {
		slog.Warn("erase: audit append (non-fatal)", "source_key", sourceKey, "err", err)
	}
	return res, nil
}

// deleteErased deletes the objects of order in reverse: derived ones
// first, the roots last, so an erasure cut short still finds the rest
// through the roots. One already gone is skipped. It announces each
// deletion as source and records it in res.
func (s *Service) deleteErased(ctx context.Context, drv storage.StorageDriver, source string, order []string, roots map[string]bool, res *EraseResult) error {
	for i := len(order) - 1; i >= 0; i-- {
		id := order[i]
		dctx, ev := s.announce(ctx, events.TopicObjectDeleted, source, id, events.ObjectDeletedPayload{ObjectID: id})
		orphans, err := blob.DeleteObjectWithOptions(dctx, drv, id, blob.DeleteOptions{Immediate: true})
		if errors.Is(err, storage.ErrNotFound) {
			continue
		}
		if err != nil {
			return fmt.Errorf("delete %s: %w", id, err)
		}
		logOrphans("erase object", id, orphans)
		s.publish(ctx, ev)
		res.DeletedIDs = append(res.DeletedIDs, id)
		if !roots[id] {
			res.DerivedDeletedIDs = append(res.DerivedDeletedIDs, id)
		}
	}
	return nil
}

// scrubReferences takes the objects about to be erased out of the entity
// pages and the topic index, and counts it in res. Like redactEvents it
// runs before the deletion: an erasure cut short and run again finds
// what it left through the objects, which must then still be there.
// scrubLate runs it again after the deletion.
func (s *Service) scrubReferences(ctx context.Context, drv storage.StorageDriver, pages []*storage.KnowledgeObject, erased map[string]bool, res *EraseResult) error {
	if len(erased) == 0 {
		return nil
	}
	scrubbed, deleted, err := s.scrubEntityPagesForErasure(ctx, drv, pages, erased)
	res.ScrubbedPages += scrubbed
	res.DeletedPages += deleted
	if err != nil {
		return fmt.Errorf("scrub entity pages: %w", err)
	}
	indexed, err := s.scrubTopicIndexForErasure(ctx, drv, erased)
	res.ScrubbedTopicIndex = res.ScrubbedTopicIndex || indexed
	if err != nil {
		return fmt.Errorf("scrub topic index: %w", err)
	}
	return nil
}

// ErrErasureIncomplete is returned when the objects of an erasure are
// deleted but a step after that failed, or something written about them
// meanwhile could not be scrubbed; the error is an
// *ErasureIncompleteError. Erasing the same source key again finishes
// it: the erased ids are in the audit entry (unfinishedErasure).
var ErrErasureIncomplete = errors.New("objects erased, but text about them may remain")

// ErasureIncompleteError is ErrErasureIncomplete with what was left.
type ErasureIncompleteError struct {
	// Pages are the ids of the entity pages left because they are held or
	// not the caller's to rewrite.
	Pages []string
	// Reasons say what failed, one entry each.
	Reasons []string
}

func (e *ErasureIncompleteError) Error() string {
	return ErrErasureIncomplete.Error() + ": " + strings.Join(e.Reasons, "; ")
}

func (e *ErasureIncompleteError) add(err error) { e.Reasons = append(e.Reasons, err.Error()) }

// err is e, or nil when nothing was left.
func (e *ErasureIncompleteError) err() error {
	if len(e.Reasons) == 0 {
		return nil
	}
	return e
}

// Unwrap makes the error match ErrErasureIncomplete.
func (e *ErasureIncompleteError) Unwrap() error { return ErrErasureIncomplete }

// scrubLate repeats redactEvents and scrubReferences once the objects
// are gone, for what was written about them between the first pass and
// the deletion: an event, a page or a topic index built from one. A page
// that is held or that the caller may not rewrite is left and named in
// the answer, an ErrErasureIncomplete and never the hold's own error:
// that one says nothing was deleted.
func (s *Service) scrubLate(ctx context.Context, drv storage.StorageDriver, order []string, erased map[string]bool, res *EraseResult) *ErasureIncompleteError {
	left := &ErasureIncompleteError{}
	if err := s.redactEvents(ctx, order); err != nil {
		left.add(fmt.Errorf("events: %w", err))
	}
	pages, err := findAffectedEntityPages(ctx, drv.Objects(), erased)
	if err != nil {
		left.add(fmt.Errorf("find entity pages: %w", err))
	}
	free := make([]*storage.KnowledgeObject, 0, len(pages))
	for _, p := range pages {
		one := []*storage.KnowledgeObject{p}
		err := s.refuseAuthorityPages(ctx, one)
		if err == nil {
			err = checkClosureHolds(ctx, drv.Holds(), nil, one)
		}
		if err != nil {
			left.Pages = append(left.Pages, p.ID)
			left.add(fmt.Errorf("entity page %s: %w", p.ID, err))
			continue
		}
		free = append(free, p)
	}
	if err := s.scrubReferences(ctx, drv, free, erased, res); err != nil {
		left.add(err)
	}
	return left
}

// unfinishedErasure returns the ids of the objects earlier erasures of
// sourceKey deleted without finishing (ErrErasureIncomplete): with them
// in the closure, a second run finds what still refers to them. A
// restricted viewer reads no audit log and gets none.
func unfinishedErasure(ctx context.Context, drv storage.StorageDriver, sourceKey string) ([]string, error) {
	audit := drv.AuditLog()
	if audit == nil {
		return nil, nil
	}
	entries, _, err := audit.List(ctx, storage.AuditFilter{ObjectID: sourceKey, EventType: auditObjectErased})
	if errors.Is(err, storage.ErrRestrictedViewer) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read earlier erasures: %w", err)
	}
	var ids []string
	for _, e := range entries {
		list, _ := e.Payload[auditUnfinishedIDs].([]any)
		for _, v := range list {
			if id, ok := v.(string); ok {
				ids = append(ids, id)
			}
		}
	}
	return ids, nil
}

// redactEvents reduces the outbox events of the erased objects to their
// id: before the deletion, while an erasure cut short and run again can
// still find the objects, and again after it (scrubLate).
func (s *Service) redactEvents(ctx context.Context, ids []string) error {
	if outbox := s.Outbox(); outbox != nil {
		return outbox.Redact(ctx, ids)
	}
	return nil
}

// sweepPlaceholders deletes every placeholder entity nothing mentions
// any more: the names only the erased objects held, those an earlier
// version of them held, and those an erasure cut short left.
func sweepPlaceholders(ctx context.Context, drv storage.StorageDriver) (int, error) {
	if entities := drv.Entities(); entities != nil {
		return entities.SweepOrphanPlaceholders(ctx)
	}
	return 0, nil
}

// erasePlan is what an erasure by source key would delete: the matched
// objects, their derived closure (delete order and set) and the entity
// pages that reference it.
type erasePlan struct {
	roots         []string
	closureOrder  []string
	closureSet    map[string]bool
	affectedPages []*storage.KnowledgeObject
	// resumed: the closure holds objects an earlier erasure deleted
	// without finishing.
	resumed bool
}

// planEraseBySource reads what erasing sourceKey would delete and
// refuses, nothing deleted, when the caller may not erase it, or while
// any of it is held. A caller that is not the access authority is
// refused when the key is an authority address, or when a matched or
// derived object, or an entity page the erasure deletes or rewrites, is
// an authority record (refuseAuthorityErasure,
// refuseDerivedAuthorityRecords, refuseAuthorityPages): ErrNotAuthority,
// or storage.ErrRestrictedViewer for a restricted caller whose view
// leaves out the source fields of a record only its stored row labels.
// A hold refuses with an error wrapping storage.ErrObjectHeld
// (checkClosureHolds).
func (s *Service) planEraseBySource(ctx context.Context, drv storage.StorageDriver, sourceKey string) (erasePlan, error) {
	roots, _, err := drv.Objects().List(ctx, storage.ObjectFilter{
		SourceKey: sourceKey,
		Status:    storage.ObjectStatusAll,
	})
	if err != nil {
		return erasePlan{}, fmt.Errorf("erase by source %q: list matches: %w", sourceKey, err)
	}
	if err := s.refuseAuthorityErasure(ctx, sourceKey, roots); err != nil {
		return erasePlan{}, err
	}
	p := erasePlan{roots: make([]string, 0, len(roots))}
	for _, r := range roots {
		p.roots = append(p.roots, r.ID)
	}
	unfinished, err := unfinishedErasure(ctx, drv, sourceKey)
	if err != nil {
		return erasePlan{}, fmt.Errorf("erase by source %q: %w", sourceKey, err)
	}
	p.resumed = len(unfinished) > 0
	// Cycle-safe BFS over incoming derives_from / discovered_by edges.
	if p.closureOrder, p.closureSet, err = collectDerivedClosure(ctx, drv.Edges(), append(slices.Clone(p.roots), unfinished...)); err != nil {
		return erasePlan{}, fmt.Errorf("erase by source %q: collect derived: %w", sourceKey, err)
	}
	rootSet := make(map[string]bool, len(p.roots))
	for _, id := range p.roots {
		rootSet[id] = true
	}
	if err := s.refuseDerivedAuthorityRecords(ctx, p.closureOrder, rootSet); err != nil {
		return erasePlan{}, err
	}
	// Find affected entity pages referencing any object in closureSet.
	if p.affectedPages, err = findAffectedEntityPages(ctx, drv.Objects(), p.closureSet); err != nil {
		return erasePlan{}, fmt.Errorf("erase by source %q: find entity pages: %w", sourceKey, err)
	}
	if err := s.refuseAuthorityPages(ctx, p.affectedPages); err != nil {
		return erasePlan{}, err
	}
	// All-or-nothing hold pre-check across roots, derived objects, and affected pages.
	if err := checkClosureHolds(ctx, drv.Holds(), p.closureOrder, p.affectedPages); err != nil {
		return erasePlan{}, err
	}
	return p, nil
}

// sourceNoteStep is the set note step of the owner's erasure by source
// key: the pages of every object about to be erased and of the source
// key itself (erasedPages). Any other caller's erasure has none.
func (s *Service) sourceNoteStep(ctx context.Context, drv storage.StorageDriver, plan erasePlan, sourceKey string) (*eraseNoteStep, error) {
	own, ok := s.asOwner(ctx)
	if !ok {
		return nil, nil
	}
	pages, err := erasedPages(ctx, drv.Objects(), plan.closureOrder, sourceKey)
	if err != nil {
		return nil, err
	}
	return &eraseNoteStep{own: own, pages: pages}, nil
}

// CheckEraseBySourceKey reports, deleting nothing, whether
// EraseBySourceKey of sourceKey would be refused, with the erasure's own
// refusal, checked in the erasure's order. A hold: on a matched or
// derived object or an affected entity page (checkClosureHolds), or,
// for the owner, on the set note of a page it would erase
// (checkPageNoteHolds: the page key or any capture of the page); the
// error wraps storage.ErrObjectHeld. An erasure of an access authority
// record the caller may not make (matched, derived, or an entity page
// the erasure deletes or rewrites): ErrNotAuthority, or
// storage.ErrRestrictedViewer for a restricted caller whose view leaves
// out the source fields of a record only its stored row labels. For
// the owner's erasure that names a page, a sealed set note stored while
// the key cannot name it: ErrSealedPageNoteUnerasable, as
// eraseNotesFirst refuses. A caller erasing several source keys as one
// checks every key first, so a hold on a later key's page leaves the
// earlier keys whole.
func (s *Service) CheckEraseBySourceKey(ctx context.Context, sourceKey string) error {
	sourceKey = strings.TrimSpace(sourceKey)
	if sourceKey == "" {
		return fmt.Errorf("%w: source_key is required", ErrInvalidSubmission)
	}
	drv := s.Store(ctx)
	plan, err := s.planEraseBySource(ctx, drv, sourceKey)
	if err != nil {
		return err
	}
	notes, err := s.sourceNoteStep(ctx, drv, plan, sourceKey)
	if err != nil {
		return fmt.Errorf("erase by source %q: %w", sourceKey, err)
	}
	if notes == nil || len(notes.pages) == 0 {
		return nil
	}
	if err := s.checkNoteHoldsOfErased(ctx, notes); err != nil {
		return fmt.Errorf("erase by source %q: %w", sourceKey, err)
	}
	if err := s.sealedNotesErasable(ctx, notes.own); err != nil {
		return fmt.Errorf("erase by source %q: %w", sourceKey, err)
	}
	return nil
}

// writeTombstone records that sourceKey was erased, by opts.Source
// (the operator when empty) and opts.ErasedBy (the source when empty).
func writeTombstone(ctx context.Context, tombs storage.TombstoneStore, sourceKey string, opts EraseBySourceOptions) error {
	src := opts.Source
	if src == "" {
		src = defaultOperatorSource
	}
	erasedBy := opts.ErasedBy
	if erasedBy == "" {
		erasedBy = src
	}
	return tombs.Put(ctx, &storage.ErasureTombstone{
		SourceKey:    sourceKey,
		Source:       src,
		ObligationID: opts.ObligationID,
		ErasedAt:     time.Now().UTC(),
		ErasedBy:     erasedBy,
	})
}

// erasedPages names the pages whose set notes an erasure deletes: the
// pages (pagesOf) of every object about to be erased, read before the
// deletion, and the page extra names (an erased source key), if any.
// An object already gone names none; any other failed read fails the
// erasure before anything is deleted, rather than leave the notes of
// pages it could not name.
func erasedPages(ctx context.Context, objects storage.ObjectStore, ids []string, extra string) ([]string, error) {
	seen := map[string]bool{}
	var pages []string
	add := func(o *storage.KnowledgeObject) {
		for _, p := range pagesOf(o) {
			if !seen[p] {
				seen[p] = true
				pages = append(pages, p)
			}
		}
	}
	add(&storage.KnowledgeObject{SourceKey: extra})
	for _, id := range ids {
		o, err := objects.Get(ctx, id)
		if errors.Is(err, storage.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read %s for its pages: %w", id, err)
		}
		if o != nil {
			add(o)
		}
	}
	return pages, nil
}

func collectDerivedClosure(ctx context.Context, edges storage.EdgeStore, seeds []string) ([]string, map[string]bool, error) {
	seen := make(map[string]bool, len(seeds))
	order := make([]string, 0, len(seeds))
	queue := make([]string, 0, len(seeds))
	for _, id := range seeds {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		order = append(order, id)
		queue = append(queue, id)
	}
	if edges == nil {
		return order, seen, nil
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		incoming, err := edges.ListTo(ctx, "object", cur)
		if err != nil {
			return nil, nil, err
		}
		for _, e := range incoming {
			if e.FromType != "object" || !derivedEdgeTypes[e.EdgeType] {
				continue
			}
			if seen[e.FromID] {
				continue
			}
			seen[e.FromID] = true
			order = append(order, e.FromID)
			queue = append(queue, e.FromID)
		}
	}
	return order, seen, nil
}

func findAffectedEntityPages(ctx context.Context, objects storage.ObjectStore, erased map[string]bool) ([]*storage.KnowledgeObject, error) {
	if len(erased) == 0 {
		return nil, nil
	}
	pages, _, err := objects.List(ctx, storage.ObjectFilter{
		Type:   EntityPageType,
		Status: storage.ObjectStatusAll,
	})
	if err != nil {
		return nil, err
	}
	var affected []*storage.KnowledgeObject
	for _, p := range pages {
		if erased[p.ID] {
			continue
		}
		meta, ok := ExtractPageMeta(p)
		if !ok {
			continue
		}
		if pageReferencesAny(meta, erased) {
			affected = append(affected, p)
		}
	}
	return affected, nil
}

func pageReferencesAny(meta EntityPageMeta, ids map[string]bool) bool {
	for _, sid := range meta.SourceIDs {
		if ids[sid] {
			return true
		}
	}
	for _, rev := range meta.RevisionLog {
		if ids[rev.SourceID] {
			return true
		}
	}
	return false
}

func checkClosureHolds(ctx context.Context, holds storage.HoldStore, closure []string, pages []*storage.KnowledgeObject) error {
	if holds == nil {
		return nil
	}
	checkID := func(id string) error {
		active, err := holds.ListActive(ctx, id)
		if err != nil {
			return fmt.Errorf("check holds on %s: %w", id, err)
		}
		if len(active) > 0 {
			return &storage.HoldError{ObjectID: id, Holds: active}
		}
		return nil
	}
	for _, id := range closure {
		if err := checkID(id); err != nil {
			return err
		}
	}
	for _, p := range pages {
		if err := checkID(p.ID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) scrubEntityPagesForErasure(
	ctx context.Context,
	drv storage.StorageDriver,
	pages []*storage.KnowledgeObject,
	erased map[string]bool,
) (scrubbed, deleted int, err error) {
	for _, page := range pages {
		meta, ok := ExtractPageMeta(page)
		if !ok {
			continue
		}
		keptSources := make([]string, 0, len(meta.SourceIDs))
		for _, sid := range meta.SourceIDs {
			if !erased[sid] {
				keptSources = append(keptSources, sid)
			}
		}
		keptRevs := make([]RevisionEntry, 0, len(meta.RevisionLog))
		for _, rev := range meta.RevisionLog {
			if !erased[rev.SourceID] {
				keptRevs = append(keptRevs, rev)
			}
		}
		if len(keptSources) == 0 {
			if _, derr := blob.DeleteObjectWithOptions(ctx, drv, page.ID, blob.DeleteOptions{Immediate: true}); derr != nil && !errors.Is(derr, storage.ErrNotFound) {
				return scrubbed, deleted, derr
			}
			deleted++
			continue
		}
		meta.SourceIDs = keptSources
		meta.RevisionLog = keptRevs
		meta.RevisionCount++
		snippets := s.collectSourceSnippets(ctx, keptSources)
		page.RawContent = compilePageContent(meta.EntitySlug, snippets)
		page.TextContent = page.RawContent
		if page.Metadata == nil {
			page.Metadata = map[string]any{}
		}
		page.Metadata["entity_page"] = toMap(meta)
		page.UpdatedAt = time.Now().UTC().Truncate(time.Second)
		if uerr := drv.Objects().Update(ctx, page); uerr != nil {
			return scrubbed, deleted, uerr
		}
		scrubbed++
	}
	return scrubbed, deleted, nil
}

func (s *Service) scrubTopicIndexForErasure(ctx context.Context, drv storage.StorageDriver, erased map[string]bool) (bool, error) {
	obj, err := s.getIndexObject(ctx)
	if err != nil || obj == nil {
		return false, err
	}
	var idx TopicIndex
	if err := json.Unmarshal([]byte(obj.RawContent), &idx); err != nil {
		return false, fmt.Errorf("decode topic index: %w", err)
	}
	changed := false
	keptIDs := make([]string, 0, len(idx.ObjectIDs))
	for _, id := range idx.ObjectIDs {
		if erased[id] {
			changed = true
			continue
		}
		keptIDs = append(keptIDs, id)
	}
	keptCats := make([]TopicCategory, 0, len(idx.Categories))
	for _, cat := range idx.Categories {
		entries := make([]TopicEntry, 0, len(cat.Entries))
		for _, e := range cat.Entries {
			if erased[e.ObjectID] {
				changed = true
				continue
			}
			entries = append(entries, e)
		}
		if len(entries) > 0 {
			keptCats = append(keptCats, TopicCategory{Topic: cat.Topic, Entries: entries})
		}
	}
	if !changed {
		return false, nil
	}
	idx.ObjectIDs = keptIDs
	idx.Categories = keptCats
	idx.GeneratedAt = time.Now().UTC().Truncate(time.Second)
	data, err := json.Marshal(&idx)
	if err != nil {
		return false, err
	}
	obj.RawContent = string(data)
	obj.TextContent = obj.RawContent
	obj.UpdatedAt = idx.GeneratedAt
	if err := drv.Objects().Update(ctx, obj); err != nil {
		return false, err
	}
	return true, nil
}

// auditObjectErased is the audit entry of an erasure by source key;
// auditUnfinishedIDs is the key of the ids one that did not finish left
// for the next (unfinishedErasure).
const (
	auditObjectErased  = "object.erased"
	auditUnfinishedIDs = "unfinished_ids"
)

// logErasureAudit records the erasure; unfinished are the ids of its
// objects when it did not finish, nil when it did.
func (s *Service) logErasureAudit(ctx context.Context, opts EraseBySourceOptions, res *EraseResult, unfinished []string) error {
	auditStore := s.Store(ctx).AuditLog()
	if auditStore == nil {
		return nil
	}
	actor := opts.ErasedBy
	if actor == "" {
		actor = opts.Source
	}
	if actor == "" {
		actor = defaultOperatorSource
	}
	entry := &storage.AuditEntry{
		ID:        uuid.New().String(),
		EventType: auditObjectErased,
		ObjectID:  res.SourceKey,
		Actor:     actor,
		Payload: map[string]any{
			"source_key":           res.SourceKey,
			"matched_count":        len(res.MatchedIDs),
			"deleted_count":        len(res.DeletedIDs),
			"derived_deleted":      len(res.DerivedDeletedIDs),
			"scrubbed_pages":       res.ScrubbedPages,
			"deleted_pages":        res.DeletedPages,
			"scrubbed_topic_index": res.ScrubbedTopicIndex,
			"tombstone":            res.TombstoneWritten,
			"page_notes_deleted":   res.PageNotesDeleted,
			"deleted_entities":     res.DeletedEntities,
			"obligation_id":        opts.ObligationID,
			"incomplete":           unfinished != nil,
		},
		CreatedAt: time.Now().UTC(),
	}
	if unfinished != nil {
		entry.Payload[auditUnfinishedIDs] = unfinished
	}
	return auditStore.Append(ctx, entry)
}
