package service

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// ObjectTypeLateralCandidate is the object type of a probationary lateral
// candidate (schemas/lateral_candidate.json).
const ObjectTypeLateralCandidate = "lateral_candidate"

const (
	edgeDiscoveredBy       = "discovered_by"
	edgeRefersToCanonical  = "refers_to_canonical"
	lateralCandidateWindow = 180 * 24 * time.Hour
)

// ErrInvalidLateralCandidate marks a lateral candidate request that is
// malformed; the HTTP layer answers it 400.
var ErrInvalidLateralCandidate = errors.New("invalid lateral candidate")

// LateralCandidateRequest is the body of POST /api/v1/lateral/candidates.
// Either it names a new candidate (URL and CandidateType), which becomes a
// probationary object with a discovered_by edge to ParentID, or it names
// an existing entity (RefersToEntity), which gets a refers_to_canonical
// edge from ParentID and no new object: the lateral resolver found the
// candidate's identity already in knowledge.
type LateralCandidateRequest struct {
	ParentID       string         `json:"parent_id"`
	URL            string         `json:"url,omitempty"`
	Title          string         `json:"title,omitempty"`
	CandidateType  string         `json:"candidate_type,omitempty"`
	Strategy       string         `json:"strategy,omitempty"`
	IdentityKey    string         `json:"identity_key,omitempty"`
	Preview        map[string]any `json:"preview,omitempty"`
	Scoring        map[string]any `json:"scoring,omitempty"`
	RefersToEntity string         `json:"refers_to_entity,omitempty"`
}

// LateralCandidateResult reports what AddLateralCandidate wrote. Existing
// is true when the identity key already had a candidate: nothing new was
// written and CandidateID names it.
type LateralCandidateResult struct {
	CandidateID string `json:"candidate_id,omitempty"`
	Edge        string `json:"edge"`
	Existing    bool   `json:"existing,omitempty"`
}

func invalidCandidate(msg string) error {
	return fmt.Errorf("%w: %s", ErrInvalidLateralCandidate, msg)
}

// AddLateralCandidate records a lateral discovery outcome (see
// LateralCandidateRequest). A missing parent or entity is
// storage.ErrNotFound.
func (s *Service) AddLateralCandidate(ctx context.Context, req LateralCandidateRequest) (*LateralCandidateResult, error) {
	if req.ParentID == "" {
		return nil, invalidCandidate("parent_id is required")
	}
	if (req.RefersToEntity != "") == (req.URL != "") {
		return nil, invalidCandidate("give either url (a new candidate) or refers_to_entity (a known one)")
	}
	if _, err := s.Store(ctx).Objects().Get(ctx, req.ParentID); err != nil {
		return nil, fmt.Errorf("parent object %q: %w", req.ParentID, err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	if req.RefersToEntity != "" {
		return s.referToEntity(ctx, req, now)
	}
	return s.newCandidate(ctx, req, now)
}

func (s *Service) referToEntity(ctx context.Context, req LateralCandidateRequest, now time.Time) (*LateralCandidateResult, error) {
	ent, err := s.Store(ctx).Entities().Get(ctx, req.RefersToEntity)
	if err != nil {
		return nil, fmt.Errorf("entity %q: %w", req.RefersToEntity, err)
	}
	if err := s.Store(ctx).Edges().Create(ctx, &storage.Edge{
		ID: uuid.NewString(), FromType: nodeObject, FromID: req.ParentID,
		ToType: "entity", ToID: "ctxt://entity/" + ent.Slug,
		EdgeType: edgeRefersToCanonical, Weight: 1, CreatedAt: now,
	}); err != nil {
		return nil, fmt.Errorf("refers_to_canonical edge: %w", err)
	}
	return &LateralCandidateResult{Edge: edgeRefersToCanonical}, nil
}

func (s *Service) newCandidate(ctx context.Context, req LateralCandidateRequest, now time.Time) (*LateralCandidateResult, error) {
	u, err := url.Parse(req.URL)
	if err != nil || (!strings.HasPrefix(req.URL, "http://") && !strings.HasPrefix(req.URL, "https://")) || u.Host == "" {
		return nil, invalidCandidate("url must be an http(s) URL")
	}
	if req.CandidateType == "" {
		return nil, invalidCandidate("candidate_type is required")
	}
	if req.IdentityKey != "" {
		if id, ok := s.candidateByKey(ctx, req.IdentityKey); ok {
			return &LateralCandidateResult{CandidateID: id, Edge: edgeDiscoveredBy, Existing: true}, nil
		}
	}
	obj := &storage.KnowledgeObject{
		ID:          uuid.NewString(),
		Type:        ObjectTypeLateralCandidate,
		Source:      req.URL,
		SourceKey:   candidateSourceKey(req.IdentityKey),
		Status:      storage.ObjectStatusActive,
		ContentHash: storageutil.ContentHash("", req.URL),
		Metadata: map[string]any{
			"kind":           ObjectTypeLateralCandidate,
			"candidate_type": req.CandidateType,
			"discovered_by":  req.ParentID,
			"strategy":       req.Strategy,
			"identity_key":   req.IdentityKey,
			"lifecycle": map[string]any{
				"state":         "probationary",
				"discovered_at": now.Format(time.RFC3339),
				"expires_at":    now.Add(lateralCandidateWindow).Format(time.RFC3339),
				"cold_since":    nil,
			},
			"scoring": req.Scoring,
			"preview": req.Preview,
		},
		CreatedAt: now,
		UpdatedAt: now,
	}
	if req.Title != "" {
		obj.Summaries = []string{req.Title}
	}
	if err := s.Store(ctx).Objects().Create(ctx, obj); err != nil {
		return nil, fmt.Errorf("create lateral candidate: %w", err)
	}
	if err := s.Store(ctx).Edges().Create(ctx, &storage.Edge{
		ID: uuid.NewString(), FromType: nodeObject, FromID: obj.ID, ToType: nodeObject, ToID: req.ParentID,
		EdgeType: edgeDiscoveredBy, Weight: 1, CreatedAt: now,
	}); err != nil {
		return nil, fmt.Errorf("discovered_by edge: %w", err)
	}
	return &LateralCandidateResult{CandidateID: obj.ID, Edge: edgeDiscoveredBy}, nil
}

// candidateSourceKey is the external dedup key of a candidate: one
// candidate per identity key.
func candidateSourceKey(identityKey string) string {
	if identityKey == "" {
		return ""
	}
	return "lateral:" + identityKey
}

// candidateByKey finds the candidate object holding identityKey.
func (s *Service) candidateByKey(ctx context.Context, identityKey string) (string, bool) {
	obj, err := s.Store(ctx).Objects().GetBySourceKey(ctx, candidateSourceKey(identityKey), "")
	if err != nil || obj == nil {
		return "", false
	}
	return obj.ID, true
}

// LateralPromotionResult reports PromoteLateralCandidate. Existing is true
// when the candidate was already promoted.
type LateralPromotionResult struct {
	EntitySlug string `json:"entity_slug"`
	Existing   bool   `json:"existing,omitempty"`
}

// PromoteLateralCandidate promotes a probationary candidate to an entity:
// the entity (slug derived from the identity key, namespace the candidate
// type, title from the preview name or the candidate's title) is created
// and given the candidate's identity key, so the lateral resolver finds it
// from then on, and the candidate is marked promoted. It is the only
// writer of an entity's identity key. A candidate without an identity key
// cannot be promoted; promoting twice changes nothing.
func (s *Service) PromoteLateralCandidate(ctx context.Context, id string) (*LateralPromotionResult, error) {
	obj, err := s.Store(ctx).Objects().Get(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("candidate %q: %w", id, err)
	}
	if obj.Type != ObjectTypeLateralCandidate {
		return nil, invalidCandidate("object " + id + " is not a lateral candidate")
	}
	key, _ := obj.Metadata["identity_key"].(string)
	if key == "" {
		return nil, invalidCandidate("the candidate has no identity key to promote")
	}
	life, _ := obj.Metadata["lifecycle"].(map[string]any)
	if life == nil {
		life = map[string]any{}
	}
	slug := entitySlugFromKey(key)
	if life["state"] == "promoted" {
		return &LateralPromotionResult{EntitySlug: slug, Existing: true}, nil
	}
	now := time.Now().UTC().Truncate(time.Second)
	candType, _ := obj.Metadata["candidate_type"].(string)
	title := ""
	if p, ok := obj.Metadata["preview"].(map[string]any); ok {
		title, _ = p["name"].(string)
	}
	if title == "" && len(obj.Summaries) > 0 {
		title = obj.Summaries[0]
	}
	if title == "" {
		title = obj.Source
	}
	if err := s.Store(ctx).Entities().Upsert(ctx, &storage.Entity{
		Slug: slug, Title: title, Namespace: candType,
		Metadata:  map[string]any{"source": obj.Source, "promoted_from": obj.ID},
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		return nil, fmt.Errorf("create entity: %w", err)
	}
	if err := s.Store(ctx).Entities().SetIdentityKey(ctx, slug, key); err != nil {
		return nil, fmt.Errorf("set identity key: %w", err)
	}
	life["state"] = "promoted"
	life["promoted_at"] = now.Format(time.RFC3339)
	obj.Metadata["lifecycle"] = life
	obj.UpdatedAt = now
	if err := s.Store(ctx).Objects().Update(ctx, obj); err != nil {
		return nil, fmt.Errorf("mark candidate promoted: %w", err)
	}
	return &LateralPromotionResult{EntitySlug: slug}, nil
}

// entitySlugFromKey turns an identity key (x/profile/jack) into an entity
// slug (x.profile.jack): path separators become dots, anything outside
// [a-z0-9._-] a dash.
func entitySlugFromKey(key string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(key) {
		switch {
		case r == '/':
			b.WriteByte('.')
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}
