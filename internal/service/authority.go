package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// AuthoritySource is the source the access authority acts under: the
// holds it places and releases, and the erasures it orders, carry it.
const AuthoritySource = storage.AuthoritySource

// ErrNotAuthority is returned when a caller that is not the access
// authority asks to act under the authority's source, names the
// authority as the actor, or stores or changes an object labelled as an
// authority record. Nothing is changed.
var ErrNotAuthority = storage.ErrNotAuthority

// WithAuthority marks ctx as acting for the access authority. Only the
// obligation receiver sets it, behind the check that guards the access
// routes (the configured authority peer), and the feed's eraser. No
// other route, command or RPC acts for the authority, and a source named
// in a request never sets it.
func WithAuthority(ctx context.Context) context.Context {
	return storage.WithAuthority(ctx)
}

// IsAuthority reports whether ctx acts for the access authority.
func IsAuthority(ctx context.Context) bool {
	return storage.ActsForAuthority(ctx)
}

// actingAs resolves the source and actor of a hold or erasure request.
// An empty source is the operator's. Any other source is the access
// authority's, and only a context acting for the authority may use it;
// a caller that is not the authority may not name it as the actor
// either. The actor defaults to the source.
func actingAs(ctx context.Context, source, actor string) (src, by string, err error) {
	src = strings.TrimSpace(source)
	if src == "" {
		src = defaultOperatorSource
	}
	by = strings.TrimSpace(actor)
	authority := IsAuthority(ctx)
	if src != defaultOperatorSource && (src != AuthoritySource || !authority) {
		return "", "", fmt.Errorf("%w: source %q is reserved; callers other than the access authority act as %q", ErrNotAuthority, src, defaultOperatorSource)
	}
	if !authority && strings.EqualFold(by, AuthoritySource) {
		return "", "", fmt.Errorf("%w: %q names the access authority", ErrNotAuthority, by)
	}
	if by == "" {
		by = src
	}
	return src, by, nil
}

// refuseSubmissionLabel refuses (ErrNotAuthority) a submission from a
// caller that is not the access authority when it would store an object
// labelled as an authority record: its source, its source key, the URL a
// page object is keyed on, or the source it is ingested under (a URL
// submitted as content becomes the object's source).
func refuseSubmissionLabel(ctx context.Context, req AnalyzeRequest) error {
	_, ingestedAs := analyzeTarget(req)
	return storage.RefuseAuthorityLabel(ctx,
		storage.LabelField{Name: "source", Value: req.Source},
		storage.LabelField{Name: "source_key", Value: req.SourceKey},
		storage.LabelField{Name: "url", Value: req.PageSource},
		storage.LabelField{Name: "content", Value: ingestedAs},
	)
}

// refuseAuthorityErasure refuses erasure by source key from a caller
// that is not the access authority when the key is an authority address
// (ErrNotAuthority) or one of roots, the objects stored under it as the
// caller sees them, is an authority record: only the authority erases
// its records by key. Each root is checked on its stored row too
// (refuseAuthorityRow), so a restricted caller whose view leaves out the
// source fields is refused as for any other change it may not make.
func (s *Service) refuseAuthorityErasure(ctx context.Context, sourceKey string, roots []*storage.KnowledgeObject) error {
	if err := storage.RefuseAuthorityLabel(ctx, storage.LabelField{Name: "source_key", Value: sourceKey}); err != nil {
		return err
	}
	for _, r := range roots {
		if err := s.refuseAuthorityRow(ctx, r); err != nil {
			return err
		}
	}
	return nil
}

// refuseDerivedAuthorityRecords refuses a caller that is not the access
// authority erasing closure, the objects derived from roots, when one of
// them is an authority record (refuseAuthorityRow: ErrNotAuthority, or
// storage.ErrRestrictedViewer): deleting a record is a change only the
// authority makes. The roots themselves are checked by
// refuseAuthorityErasure.
func (s *Service) refuseDerivedAuthorityRecords(ctx context.Context, closure []string, roots map[string]bool) error {
	for _, id := range closure {
		if roots[id] {
			continue
		}
		if err := s.refuseAuthorityRecordByID(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// refuseAuthorityPages refuses a caller that is not the access
// authority erasing when one of pages, the entity pages the erasure
// deletes or rewrites, is an authority record (refuseAuthorityRow):
// deleting or rewriting a record is a change only the authority makes.
func (s *Service) refuseAuthorityPages(ctx context.Context, pages []*storage.KnowledgeObject) error {
	for _, p := range pages {
		if err := s.refuseAuthorityRow(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

// refuseAuthorityRecordByID refuses (ErrNotAuthority) a caller that is
// not the access authority changing object id when it is an authority
// record. The object is looked up as the caller sees it; one it does
// not see is left for the change itself to report.
func (s *Service) refuseAuthorityRecordByID(ctx context.Context, id string) error {
	if IsAuthority(ctx) {
		return nil
	}
	obj, err := s.Store(ctx).Objects().Get(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load %s: %w", id, err)
	}
	return s.refuseAuthorityRow(ctx, obj)
}

// refuseAuthorityRow refuses a caller that is not the access authority
// changing seen, an object it read, when it is an authority record: with
// ErrNotAuthority when the caller's own copy carries the label. A
// restricted caller's copy may leave out the source fields (its field
// projection), so for one the stored row is checked too, read on the
// instance-level driver by the id the caller already sees; when only the
// stored row carries the label, the caller is refused as for any other
// change it may not make (storage.ErrRestrictedViewer), and the answer
// names neither the source nor the key its view leaves out.
func (s *Service) refuseAuthorityRow(ctx context.Context, seen *storage.KnowledgeObject) error {
	if seen == nil || IsAuthority(ctx) {
		return nil
	}
	if err := storage.RefuseAuthorityRecord(ctx, seen); err != nil {
		return err
	}
	if !restrictedCaller(ctx) {
		return nil
	}
	row, err := s.store.Objects().Get(ctx, seen.ID)
	if err != nil {
		return fmt.Errorf("load stored row of %s: %w", seen.ID, err)
	}
	if storage.RefuseAuthorityRecord(ctx, row) != nil {
		return fmt.Errorf("change object %s: %w", seen.ID, storage.ErrRestrictedViewer)
	}
	return nil
}
