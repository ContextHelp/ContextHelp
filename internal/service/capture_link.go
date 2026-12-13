package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/graph"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// ErrAttachTargetNotFound is a capture whose attach_to names an object the
// caller cannot see, or none at all: the two are not told apart. It wraps
// storage.ErrNotFound. Nothing is enqueued.
var ErrAttachTargetNotFound = fmt.Errorf("attach target: %w", storage.ErrNotFound)

// stubPageType is the type of a stub page object: what a url.* pipeline
// stores a fetched page as.
const stubPageType = "url"

// capturePartOf is the object a capture's result is to be linked part-of
// (storage.Job.UserPartOf), looked up as the caller of ctx sees the store:
//
//   - AttachTo: that object, which the caller must see, as an edge
//     between two objects requires (CreateLink); ErrAttachTargetNotFound
//     otherwise.
//   - PageSource: the page object stored under the URL as source key in
//     the request's profile. When the caller sees none, a stub page object
//     is created (storage.MetadataPageStub) for a later page capture keyed
//     on the URL to fill. When the key is taken by an object the caller
//     cannot see, nothing is linked: neither the object nor its existence
//     reaches the caller. A URL longer than a source key may be
//     (MaxAnalyzeKeyBytes) names no page object: no stub, no link.
//   - neither: "".
func (s *Service) capturePartOf(ctx context.Context, req AnalyzeRequest) (string, error) {
	switch {
	case req.AttachTo != "":
		if _, err := s.Store(ctx).Objects().Get(ctx, req.AttachTo); err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				return "", fmt.Errorf("%w: %q", ErrAttachTargetNotFound, req.AttachTo)
			}
			return "", fmt.Errorf("attach target %q: %w", req.AttachTo, err)
		}
		return req.AttachTo, nil
	case req.PageSource != "" && len(req.PageSource) <= MaxAnalyzeKeyBytes:
		return s.pageObject(ctx, req)
	}
	return "", nil
}

// pageObject is the ID of the page object of req.PageSource the caller
// sees, a new stub when the key is free, or "" when an object the caller
// cannot see holds it (see capturePartOf).
func (s *Service) pageObject(ctx context.Context, req AnalyzeRequest) (string, error) {
	if id, err := s.visibleBySourceKey(ctx, req.PageSource, req.Profile); err != nil || id != "" {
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
		return s.visibleBySourceKey(ctx, req.PageSource, req.Profile)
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
	obj, err := s.Store(ctx).Objects().GetBySourceKey(ctx, key, profile)
	if errors.Is(err, storage.ErrNotFound) || (err == nil && obj == nil) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("page object %q: %w", key, err)
	}
	return obj.ID, nil
}

// linkDropped applies a dropped duplicate's link and sitting to existing,
// the stored object it resolved to, as the worker would have on the
// job's result: the part-of edge and has-part back to the object the
// capture names (capturePartOf: an attach target the caller cannot see
// is still ErrAttachTargetNotFound), and the sitting as
// metadata.sitting_id. Edges already there are kept; an unchanged
// sitting writes nothing.
func (s *Service) linkDropped(ctx context.Context, req AnalyzeRequest, existing *storage.KnowledgeObject) error {
	partOf, err := s.capturePartOf(ctx, req)
	if err != nil {
		return err
	}
	if partOf != "" && partOf != existing.ID {
		now := time.Now().UTC()
		edge := func(from string, typ graph.LinkType, to string) *storage.Edge {
			return &storage.Edge{
				ID: uuid.NewString(), FromType: storage.EdgeEndpointObject, FromID: from,
				ToType: storage.EdgeEndpointObject, ToID: to, EdgeType: string(typ), Weight: 1, CreatedAt: now,
			}
		}
		if _, err := s.Store(ctx).Edges().CreateMissing(ctx, []*storage.Edge{
			edge(existing.ID, graph.LinkPartOf, partOf),
			edge(partOf, graph.LinkHasPart, existing.ID),
		}); err != nil {
			return fmt.Errorf("part-of link: %w", err)
		}
	}
	fields := storageutil.Submission{SittingID: req.SittingID}.Apply(existing)
	if len(fields) == 0 {
		return nil
	}
	existing.UpdatedAt = time.Now().UTC()
	uctx, ev := s.announce(ctx, events.TopicObjectUpdated, "service.analyze", existing.ID, events.ObjectUpdatedPayload{
		ObjectID: existing.ID, Type: existing.Type, Fields: fields,
	})
	if err := s.Store(ctx).Objects().Update(uctx, existing); err != nil {
		return fmt.Errorf("sitting: %w", err)
	}
	s.publish(ctx, ev)
	return nil
}
