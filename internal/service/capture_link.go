package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/graph"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/pkg/taxonomy"
)

// ErrAttachTargetNotFound is a capture whose attach_to names an object the
// caller cannot see, or none at all: the two are not told apart. It wraps
// storage.ErrNotFound. Nothing is enqueued.
var ErrAttachTargetNotFound = fmt.Errorf("attach target: %w", storage.ErrNotFound)

// ErrAttachTargetIsList is a capture whose attach_to names a list object
// the caller sees: a list gains members only through an item capture
// (POST /capture/item). It wraps ErrInvalidSubmission. Nothing is stored
// or enqueued.
var ErrAttachTargetIsList = fmt.Errorf("%w: attach_to names a list: a list gains members only through an item capture", ErrInvalidSubmission)

// stubPageType is the type of a stub page object: what a url.* pipeline
// stores a fetched page as.
const stubPageType = "url"

// capturePartOf is the object a capture's result is to be linked part-of
// (storage.Job.UserPartOf), looked up as the caller of ctx sees the store:
//
//   - an item capture (CaptureItem resolved its list): "". An item is not
//     attached: it joins its list (storage.Job.UserListOf).
//   - AttachTo: that object, which the caller must see, as an edge
//     between two objects requires (CreateLink); ErrAttachTargetNotFound
//     otherwise. A list object is refused with ErrAttachTargetIsList,
//     for every caller: a list gains members only through an item
//     capture.
//   - PageSource: the page object stored under the URL as source key in
//     the request's profile. When the caller sees none, a stub page object
//     is created (storage.MetadataPageStub) for a later page capture keyed
//     on the URL to fill. When the key is taken by an object the caller
//     cannot see, nothing is linked: neither the object nor its existence
//     reaches the caller. A URL of the list-key form is refused before
//     this (ErrReservedListKey); should a list hold the key all the same,
//     nothing is linked: a list is not a page object. A URL longer than a source key may be
//     (MaxAnalyzeKeyBytes) names no page object: no stub, no link.
//   - neither: "".
func (s *Service) capturePartOf(ctx context.Context, req AnalyzeRequest) (string, error) {
	switch {
	case req.listOf != "":
		return "", nil
	case req.AttachTo != "":
		obj, err := s.Store(ctx).Objects().Get(ctx, req.AttachTo)
		if err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				return "", fmt.Errorf("%w: %q", ErrAttachTargetNotFound, req.AttachTo)
			}
			return "", fmt.Errorf("attach target %q: %w", req.AttachTo, err)
		}
		if obj.Type == taxonomy.TypeList {
			return "", fmt.Errorf("%w: %q", ErrAttachTargetIsList, req.AttachTo)
		}
		return req.AttachTo, nil
	case req.PageSource != "" && len(req.PageSource) <= MaxAnalyzeKeyBytes:
		return s.pageObject(ctx, req)
	}
	return "", nil
}

// pageObject is the ID of the page object of req.PageSource the caller
// sees, a new stub when the key is free, or "" when an object the caller
// cannot see, or a list, holds it (see capturePartOf).
func (s *Service) pageObject(ctx context.Context, req AnalyzeRequest) (string, error) {
	if id, err := s.visiblePageBySourceKey(ctx, req.PageSource, req.Profile); err != nil || id != "" {
		return id, err
	}
	now := time.Now().UTC().Truncate(time.Second)
	stub := &storage.KnowledgeObject{
		ID:          uuid.NewString(),
		Type:        stubPageType,
		Source:      req.PageSource,
		SourceKey:   req.PageSource,
		ProfileID:   req.Profile,
		Status:      storage.ObjectStatusActive,
		ContentHash: storageutil.ContentHash("", req.PageSource),
		Metadata:    map[string]any{storage.MetadataPageStub: true},
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if req.SourceTitle != "" {
		stub.Summaries = []string{req.SourceTitle}
	}
	cctx, ev := s.announce(ctx, events.TopicObjectIngested, "service.capture", stub.ID, events.ObjectIngestedPayload{
		ObjectID: stub.ID, Type: stub.Type, Source: stub.Source, SourceKey: stub.SourceKey, ProfileID: stub.ProfileID,
	})
	err := s.Store(cctx).Objects().Create(cctx, stub)
	if errors.Is(err, storage.ErrAlreadyExists) {
		// Another capture stored the page object first, or the key is
		// taken by an object the caller cannot see: look again.
		return s.visiblePageBySourceKey(ctx, req.PageSource, req.Profile)
	}
	if err != nil {
		return "", fmt.Errorf("stub page object: %w", err)
	}
	s.publish(ctx, ev)
	return stub.ID, nil
}

// visibleBySourceKey is the ID of the object stored under key in profile
// as the caller of ctx sees the store, "" when it sees none.
func (s *Service) visibleBySourceKey(ctx context.Context, key, profile string) (string, error) {
	obj, err := s.visibleObjectBySourceKey(ctx, key, profile)
	if err != nil || obj == nil {
		return "", err
	}
	return obj.ID, nil
}

// visiblePageBySourceKey is visibleBySourceKey for a page object: "" when
// the object under key is a list, which nothing is linked part-of.
func (s *Service) visiblePageBySourceKey(ctx context.Context, key, profile string) (string, error) {
	obj, err := s.visibleObjectBySourceKey(ctx, key, profile)
	if err != nil || obj == nil || obj.Type == taxonomy.TypeList {
		return "", err
	}
	return obj.ID, nil
}

func (s *Service) visibleObjectBySourceKey(ctx context.Context, key, profile string) (*storage.KnowledgeObject, error) {
	obj, err := s.Store(ctx).Objects().GetBySourceKey(ctx, key, profile)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("object %q: %w", key, err)
	}
	return obj, nil
}

// linkPartOf links part to whole: part-of, and has-part back. A whole
// that is a list links nothing: only an item capture puts an object into
// a list (linkIntoList). Edges already there are kept.
func (s *Service) linkPartOf(ctx context.Context, whole, part string) error {
	obj, err := s.Store(ctx).Objects().Get(ctx, whole)
	if err != nil {
		return fmt.Errorf("part-of link: %w", err)
	}
	if obj.Type == taxonomy.TypeList {
		return nil
	}
	now := time.Now().UTC()
	edge := func(from string, typ graph.LinkType, to string) *storage.Edge {
		return &storage.Edge{
			ID: uuid.NewString(), FromType: storage.EdgeEndpointObject, FromID: from,
			ToType: storage.EdgeEndpointObject, ToID: to, EdgeType: string(typ), Weight: 1, CreatedAt: now,
		}
	}
	if _, err := s.Store(ctx).Edges().CreateMissing(ctx, []*storage.Edge{
		edge(part, graph.LinkPartOf, whole),
		edge(whole, graph.LinkHasPart, part),
	}); err != nil {
		return fmt.Errorf("part-of link: %w", err)
	}
	return nil
}

// keyedRepeat is the object a capture repeats: one the caller sees
// under the capture's source key, in its profile, holding the content
// hash of the content the capture sends. nil when the capture is not a
// repeat: it sends no content or no source key, asks for force or
// encryption, carries a note, data, hint or mention that is not text
// (the job refuses it), or no visible object under the key holds that
// hash.
func (s *Service) keyedRepeat(ctx context.Context, req AnalyzeRequest, jobSource string) (*storage.KnowledgeObject, error) {
	if !req.SuppliedContent || req.SourceKey == "" || req.Force || req.Encrypt || req.EncryptScope != "" {
		return nil, nil
	}
	if sub := req.submission(ctx); pipeline.SubmissionNonTextField(sub.Note, sub.Data, sub.Hints, sub.Mentions) != "" {
		return nil, nil
	}
	obj, err := s.Store(ctx).Objects().GetBySourceKey(ctx, req.SourceKey, req.Profile)
	if errors.Is(err, storage.ErrNotFound) || (err == nil && obj == nil) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("repeat check: %w", err)
	}
	if obj.ContentHash == "" || obj.ContentHash != storageutil.ContentHash(req.Content, jobSource) {
		return nil, nil
	}
	return obj, nil
}

// applyRepeat writes what a capture settled without a job (a dropped
// duplicate, a keyed repeat) carries onto existing, the stored object it
// resolved to, as the worker would have on the job's result: its link and
// the inverse (an item capture's list: contains, contained-in back; else
// the object capturePartOf names: part-of, has-part back, where an attach
// target the caller cannot see is still ErrAttachTargetNotFound and a
// list ErrAttachTargetIsList), then sub (mention edges and stance
// included). The write lands on the stored row (writeTarget), never on
// a restricted caller's rendered copy. The note is sealed on an encrypted
// object and left out for a restricted caller (ownerNote). With reinforce, existing is reinforced as
// a keyed update is. Edges already there are kept; an unchanged object is
// not written.
func (s *Service) applyRepeat(ctx context.Context, req AnalyzeRequest, existing *storage.KnowledgeObject, sub storageutil.Submission, reinforce bool) error {
	partOf, err := s.capturePartOf(ctx, req)
	if err != nil {
		return err
	}
	switch {
	case req.listOf != "" && req.listOf != existing.ID:
		if err := s.linkIntoList(ctx, req.listOf, existing.ID); err != nil {
			return err
		}
	case partOf != "" && partOf != existing.ID:
		if err := s.linkPartOf(ctx, partOf, existing.ID); err != nil {
			return err
		}
	}
	row, drv, err := s.writeTarget(ctx, existing)
	if err != nil {
		return fmt.Errorf("update stored object: %w", err)
	}
	fields, err := ownerNote(ctx, sub).ApplySealed(ctx, row, s.noteKeys())
	if err != nil {
		return fmt.Errorf("update stored object: %w", err)
	}
	if sub.Stance != nil && !storage.SameStance(existing.Stance, sub.Stance) {
		fields = append(fields, "stance")
	}
	if len(fields) == 0 && !reinforce {
		return nil
	}
	now := time.Now().UTC()
	if reinforce {
		row.ReinforcementCount++
		row.LastReinforcedAt = &now
	}
	row.UpdatedAt = now
	uctx, ev := s.announce(ctx, events.TopicObjectUpdated, "service.analyze", row.ID, events.ObjectUpdatedPayload{
		ObjectID: row.ID, Type: row.Type, Fields: fields,
	})
	if err := drv.Objects().Update(uctx, row); err != nil {
		return fmt.Errorf("update stored object: %w", err)
	}
	// The stance is written apart, through SetStance, which keeps its
	// history; Update leaves it alone.
	if err := sub.ApplyStance(ctx, s.Store(ctx).Objects(), row.ID, now.Truncate(time.Second)); err != nil {
		return err
	}
	if len(sub.Mentions) > 0 {
		edges := storage.MentionEdges(row, sub.Mentions, false, now)
		if _, err := storage.WriteMentionEdges(ctx, s.Store(ctx).Entities(), s.Store(ctx).Edges(), sub.Mentions, edges, now); err != nil {
			return fmt.Errorf("mention edges: %w", err)
		}
	}
	s.publish(ctx, ev)
	return nil
}

// captureForTarget applies an encrypted object's rules to a capture that
// does not ask for encryption but writes into one (its source_key names
// it) or attaches to one (attach_to), as the caller sees them: a heading
// is refused (ErrInvalidSubmission naming the element), the selectors
// and a selection's anchor are left off, so neither the job nor the
// object keeps page text in clear beside sealed content. A capture with
// no parts or anchor, or one asking for encryption (which keeps none),
// is returned as it is, with nothing looked up.
func (s *Service) captureForTarget(ctx context.Context, req AnalyzeRequest) (AnalyzeRequest, error) {
	if len(req.Elements) == 0 && req.Anchor.IsZero() {
		return req, nil
	}
	if req.Encrypt || strings.TrimSpace(req.EncryptScope) != "" {
		return req, nil
	}
	encrypted, err := s.captureTargetEncrypted(ctx, req)
	if err != nil || !encrypted {
		return req, err
	}
	for i, e := range req.Elements {
		if e.Heading != "" {
			return req, invalidElements(i, "heading", "elements[%d].heading is refused: the capture goes to an encrypted object: it would quote the page in clear", i)
		}
	}
	req.Elements = nil
	req.Anchor = storage.QuoteAnchor{}
	return req, nil
}

// captureTargetEncrypted reports whether the object req's source_key
// names, or its attach_to target, is encrypted. An object the caller
// cannot see is none: the keyed update and the attach refuse it later.
func (s *Service) captureTargetEncrypted(ctx context.Context, req AnalyzeRequest) (bool, error) {
	objs := s.Store(ctx).Objects()
	if req.SourceKey != "" {
		obj, err := objs.GetBySourceKey(ctx, req.SourceKey, req.Profile)
		switch {
		case errors.Is(err, storage.ErrNotFound):
		case err != nil:
			return false, fmt.Errorf("analyze: source key lookup: %w", err)
		case obj != nil && obj.Encrypted:
			return true, nil
		}
	}
	if req.AttachTo != "" {
		obj, err := objs.Get(ctx, req.AttachTo)
		switch {
		case errors.Is(err, storage.ErrNotFound):
		case err != nil:
			return false, fmt.Errorf("analyze: attach target %q: %w", req.AttachTo, err)
		case obj != nil && obj.Encrypted:
			return true, nil
		}
	}
	return false, nil
}
