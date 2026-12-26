package service

import (
	"context"
	"encoding/base64"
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
	edgeDiscoveredBy      = "discovered_by"
	edgeRefersToCanonical = "refers_to_canonical"
	lifecycleProbationary = "probationary"
	lifecyclePromoted     = "promoted"
)

// ErrInvalidLateralCandidate marks a lateral candidate request that is
// malformed; the HTTP layer answers it 400.
var ErrInvalidLateralCandidate = errors.New("invalid lateral candidate")

// LateralLifecycle is a candidate's lifecycle as the lateral daemon decides
// it: the instance validates and stores it, and owns no policy (no window,
// no default).
type LateralLifecycle struct {
	State        string  `json:"state"`
	DiscoveredAt string  `json:"discovered_at"`
	ExpiresAt    string  `json:"expires_at"`
	ColdSince    *string `json:"cold_since"`
}

// LateralCandidateRequest is the body of POST /api/v1/lateral/candidates.
// Either it names a new candidate (URL, CandidateType and Lifecycle), which
// becomes a probationary object with a discovered_by edge to ParentID, or
// it names an existing entity (RefersToEntity), which gets a
// refers_to_canonical edge from ParentID and no new object: the lateral
// resolver found the candidate's identity already in knowledge.
type LateralCandidateRequest struct {
	ParentID       string            `json:"parent_id"`
	URL            string            `json:"url,omitempty"`
	Title          string            `json:"title,omitempty"`
	CandidateType  string            `json:"candidate_type,omitempty"`
	Strategy       string            `json:"strategy,omitempty"`
	IdentityKey    string            `json:"identity_key,omitempty"`
	Preview        map[string]any    `json:"preview,omitempty"`
	Scoring        map[string]any    `json:"scoring,omitempty"`
	Lifecycle      *LateralLifecycle `json:"lifecycle,omitempty"`
	RefersToEntity string            `json:"refers_to_entity,omitempty"`
}

// LateralCandidateResult reports what AddLateralCandidate wrote. Existing
// is true when the identity key already had a candidate, or the parent
// already referred to the entity: nothing new was written. For a candidate
// the answer also carries the facts a caller's promotion policy reads: the
// lifecycle State and Discoveries, the number of distinct posts (parent
// objects by source URL) holding a discovered_by edge to it. The instance applies no policy to
// them.
type LateralCandidateResult struct {
	CandidateID string `json:"candidate_id,omitempty"`
	Edge        string `json:"edge"`
	Existing    bool   `json:"existing,omitempty"`
	State       string `json:"state,omitempty"`
	Discoveries int    `json:"discoveries,omitempty"`
}

func invalidCandidate(msg string) error {
	return fmt.Errorf("%w: %s", ErrInvalidLateralCandidate, msg)
}

// validate checks the lifecycle: a probationary state and an expiry after
// the discovery time, both RFC 3339.
func (l *LateralLifecycle) validate() error {
	if l == nil {
		return invalidCandidate("lifecycle is required for a new candidate")
	}
	if l.State != lifecycleProbationary {
		return invalidCandidate("a new candidate's lifecycle state must be " + lifecycleProbationary)
	}
	disc, err := time.Parse(time.RFC3339, l.DiscoveredAt)
	if err != nil {
		return invalidCandidate("lifecycle.discovered_at must be RFC 3339")
	}
	exp, err := time.Parse(time.RFC3339, l.ExpiresAt)
	if err != nil {
		return invalidCandidate("lifecycle.expires_at must be RFC 3339")
	}
	if !exp.After(disc) {
		return invalidCandidate("lifecycle.expires_at must be after discovered_at")
	}
	if disc.After(time.Now().Add(clockSkew)) {
		return invalidCandidate(fmt.Sprintf("lifecycle.discovered_at %s is in the future (instance time %s)", l.DiscoveredAt, time.Now().UTC().Format(time.RFC3339)))
	}
	if l.ColdSince != nil {
		if _, err := time.Parse(time.RFC3339, *l.ColdSince); err != nil {
			return invalidCandidate("lifecycle.cold_since must be RFC 3339 or null")
		}
	}
	return nil
}

// clockSkew is how far ahead of the instance's clock a discovery time may be.
const clockSkew = 5 * time.Minute

// asMap is the stored form: the caller's times, normalised to UTC.
func (l *LateralLifecycle) asMap() map[string]any {
	utc := func(v string) string {
		t, _ := time.Parse(time.RFC3339, v) // validated
		return t.UTC().Format(time.RFC3339)
	}
	m := map[string]any{"state": l.State, "discovered_at": utc(l.DiscoveredAt), "expires_at": utc(l.ExpiresAt), "cold_since": nil}
	if l.ColdSince != nil {
		m["cold_since"] = utc(*l.ColdSince)
	}
	return m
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
	if err := storage.RefuseAuthorityLabel(ctx, storage.LabelField{Name: "url", Value: req.URL}); err != nil {
		return nil, fmt.Errorf("lateral candidate: %w", err)
	}
	if _, err := s.Store(ctx).Objects().Get(ctx, req.ParentID); err != nil {
		return nil, fmt.Errorf("parent object %q: %w", req.ParentID, err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	if req.RefersToEntity != "" {
		return s.referToEntity(ctx, req, now)
	}
	res, err := s.newCandidate(ctx, req, now)
	if err != nil {
		return nil, err
	}
	if err := s.reportCandidate(ctx, res); err != nil {
		return nil, err
	}
	return res, nil
}

// reportCandidate fills the State and Discoveries of an add answer from
// the stored candidate.
func (s *Service) reportCandidate(ctx context.Context, res *LateralCandidateResult) error {
	obj, err := s.Store(ctx).Objects().Get(ctx, res.CandidateID)
	if err != nil {
		return fmt.Errorf("read candidate %q: %w", res.CandidateID, err)
	}
	res.State = candidateState(obj)
	res.Discoveries, err = s.countDiscoveries(ctx, res.CandidateID)
	return err
}

func candidateState(obj *storage.KnowledgeObject) string {
	life, _ := obj.Metadata["lifecycle"].(map[string]any)
	state, _ := life["state"].(string)
	return state
}

// countDiscoveries is the number of distinct posts that discovered a
// candidate: its discovered_by parents, counted by postKey, so one post
// captured under two object ids is one discovery. A parent that was
// deleted or is discarded does not count; an inbox or raw capture does. Storage keeps one
// edge per candidate and parent, so a parent captured again adds nothing.
func (s *Service) countDiscoveries(ctx context.Context, candidateID string) (int, error) {
	edges, err := s.Store(ctx).Edges().ListFrom(ctx, nodeObject, candidateID)
	if err != nil {
		return 0, fmt.Errorf("list candidate edges: %w", err)
	}
	posts := map[string]struct{}{}
	for _, e := range edges {
		if e.EdgeType != edgeDiscoveredBy || e.ToType != nodeObject {
			continue
		}
		parent, err := s.Store(ctx).Objects().Get(ctx, e.ToID)
		if errors.Is(err, storage.ErrNotFound) {
			continue
		}
		if err != nil {
			return 0, fmt.Errorf("read parent %q: %w", e.ToID, err)
		}
		if parent.Status == storage.ObjectStatusDiscarded {
			continue
		}
		posts[postKey(parent)] = struct{}{}
	}
	return len(posts), nil
}

// LateralStateProbationary, LateralStatePromoted and LateralStateExpired
// are the lifecycle states of a candidate (schemas/lateral_candidate.json).
const (
	LateralStateProbationary = lifecycleProbationary
	LateralStatePromoted     = lifecyclePromoted
	LateralStateExpired      = "expired"
)

// LateralCandidateQuery selects candidates for ListLateralCandidates:
// those in State (empty: any state) with at least MinDiscoveries distinct
// discoveries, at most Limit of them (default 100, at most 500), resuming
// after the cursor After a previous call returned.
type LateralCandidateQuery struct {
	State          string
	MinDiscoveries int
	Limit          int
	After          string
}

// LateralCandidateInfo is one candidate with the facts a caller's
// promotion policy reads.
type LateralCandidateInfo struct {
	CandidateID string `json:"candidate_id"`
	IdentityKey string `json:"identity_key,omitempty"`
	State       string `json:"state"`
	Discoveries int    `json:"discoveries"`
}

const (
	lateralListDefault = 100
	lateralListMax     = 500
	// lateralScanPage is how many candidates one list call reads, oldest
	// first; the cursor it returns resumes after the last one read.
	lateralScanPage = 200
)

// ListLateralCandidates lists the candidates q selects, oldest first, and
// the cursor to continue with ("" once the end was reached). A call reads
// at most lateralScanPage candidates, so a backlog costs a bounded amount
// per call and is walked with the cursor. The lifecycle state is mirrored
// on the object's subtype, so storage filters on it: promoted and expired
// candidates are never read when probationary ones are asked for. A
// probationary candidate past its expires_at is not listed.
func (s *Service) ListLateralCandidates(ctx context.Context, q LateralCandidateQuery) ([]LateralCandidateInfo, string, error) {
	switch q.State {
	case "", LateralStateProbationary, LateralStatePromoted, LateralStateExpired:
	default:
		return nil, "", invalidCandidate("state must be probationary, promoted or expired")
	}
	if q.MinDiscoveries < 0 || q.Limit < 0 {
		return nil, "", invalidCandidate("min_discoveries and limit must not be negative")
	}
	limit := q.Limit
	if limit == 0 {
		limit = lateralListDefault
	}
	if limit > lateralListMax {
		limit = lateralListMax
	}
	filter := storage.ObjectFilter{
		Type: ObjectTypeLateralCandidate, Subtype: q.State, Limit: lateralScanPage,
		Sort: storage.SortCreatedID, Dir: "asc",
	}
	if q.After != "" {
		pos, err := decodeCandidateCursor(q.After)
		if err != nil {
			return nil, "", invalidCandidate("after is not a cursor this list returned")
		}
		filter.AfterKey = pos
	}
	page, _, err := s.Store(ctx).Objects().List(ctx, filter)
	if err != nil {
		return nil, "", fmt.Errorf("list lateral candidates: %w", err)
	}
	now := time.Now()
	out := []LateralCandidateInfo{}
	var last *storage.KnowledgeObject
	for _, obj := range page {
		if len(out) == limit {
			break
		}
		last = obj
		state := candidateState(obj)
		if q.State != "" && state != q.State {
			continue
		}
		if state == LateralStateProbationary && candidateExpired(obj, now) {
			continue
		}
		n, err := s.countDiscoveries(ctx, obj.ID)
		if err != nil {
			return nil, "", err
		}
		if n < q.MinDiscoveries {
			continue
		}
		out = append(out, LateralCandidateInfo{CandidateID: obj.ID, IdentityKey: stringMeta(obj, "identity_key"), State: state, Discoveries: n})
	}
	// The end of the list: the page was short and every row was read.
	if len(page) < lateralScanPage && (last == nil || last == page[len(page)-1]) {
		return out, "", nil
	}
	return out, encodeCandidateCursor(last), nil
}

func candidateExpired(obj *storage.KnowledgeObject, now time.Time) bool {
	life, _ := obj.Metadata["lifecycle"].(map[string]any)
	s, _ := life["expires_at"].(string)
	t, err := time.Parse(time.RFC3339, s)
	return err == nil && !t.After(now)
}

func encodeCandidateCursor(o *storage.KnowledgeObject) string {
	return base64.RawURLEncoding.EncodeToString([]byte(o.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + o.ID))
}

func decodeCandidateCursor(s string) (*storage.ObjectPosition, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, err
	}
	at, id, ok := strings.Cut(string(raw), "|")
	if !ok || id == "" {
		return nil, errors.New("malformed cursor")
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return nil, err
	}
	return &storage.ObjectPosition{CreatedAt: t, ID: id}, nil
}

func (s *Service) referToEntity(ctx context.Context, req LateralCandidateRequest, now time.Time) (*LateralCandidateResult, error) {
	ent, err := s.Store(ctx).Entities().Get(ctx, req.RefersToEntity)
	if err != nil {
		return nil, fmt.Errorf("entity %q: %w", req.RefersToEntity, err)
	}
	target := "ctxt://entity/" + ent.Slug
	have, err := s.Store(ctx).Edges().ListFrom(ctx, nodeObject, req.ParentID)
	if err != nil {
		return nil, fmt.Errorf("list edges: %w", err)
	}
	for _, e := range have {
		if e.EdgeType == edgeRefersToCanonical && e.ToType == "entity" && e.ToID == target {
			return &LateralCandidateResult{Edge: edgeRefersToCanonical, Existing: true}, nil
		}
	}
	if err := s.Store(ctx).Edges().Create(ctx, &storage.Edge{
		ID: uuid.NewString(), FromType: nodeObject, FromID: req.ParentID,
		ToType: "entity", ToID: target,
		EdgeType: edgeRefersToCanonical, Weight: 1, CreatedAt: now,
	}); err != nil {
		// Storage keeps one such edge per (parent, entity): a writer that
		// raced past the check above lost, and the edge exists.
		if errors.Is(err, storage.ErrAlreadyExists) {
			return &LateralCandidateResult{Edge: edgeRefersToCanonical, Existing: true}, nil
		}
		return nil, fmt.Errorf("refers_to_canonical edge: %w", err)
	}
	// An erasure's sweep may have deleted ent before the edge named it.
	if err := storage.RestoreEntities(ctx, s.Store(ctx).Entities(), []storage.Entity{*ent}); err != nil {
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
	if err := req.Lifecycle.validate(); err != nil {
		return nil, err
	}
	if req.IdentityKey != "" {
		if id, ok := s.candidateByKey(ctx, req.IdentityKey); ok {
			return s.existingCandidate(ctx, id, req.ParentID, now)
		}
	}
	obj := &storage.KnowledgeObject{
		ID:          uuid.NewString(),
		Type:        ObjectTypeLateralCandidate,
		Subtype:     req.Lifecycle.State, // mirrors the lifecycle state so storage can filter on it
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
			"lifecycle":      req.Lifecycle.asMap(),
			"scoring":        req.Scoring,
			"preview":        req.Preview,
		},
		CreatedAt: now,
		UpdatedAt: now,
	}
	if req.Title != "" {
		obj.Summaries = []string{req.Title}
	}
	if err := s.Store(ctx).Objects().Create(ctx, obj); err != nil {
		// A concurrent add of the same identity key won the race.
		if errors.Is(err, storage.ErrAlreadyExists) && req.IdentityKey != "" {
			if id, ok := s.candidateByKey(ctx, req.IdentityKey); ok {
				return s.existingCandidate(ctx, id, req.ParentID, now)
			}
		}
		return nil, fmt.Errorf("create lateral candidate: %w", err)
	}
	if err := s.Store(ctx).Edges().Create(ctx, &storage.Edge{
		ID: uuid.NewString(), FromType: nodeObject, FromID: obj.ID, ToType: nodeObject, ToID: req.ParentID,
		EdgeType: edgeDiscoveredBy, Weight: 1, CreatedAt: now,
	}); err != nil && !errors.Is(err, storage.ErrAlreadyExists) {
		// Storage keeps one discovered_by edge per pair: a clash means a
		// concurrent add linked it already.
		return nil, fmt.Errorf("discovered_by edge: %w", err)
	}
	return &LateralCandidateResult{CandidateID: obj.ID, Edge: edgeDiscoveredBy}, nil
}

// existingCandidate answers an add whose identity key already has a
// candidate: nothing new is stored, but the candidate must be linked
// discovered_by to this parent, so an interrupted first add is completed
// and a second parent discovering the same key gets its own edge.
func (s *Service) existingCandidate(ctx context.Context, id, parentID string, now time.Time) (*LateralCandidateResult, error) {
	have, err := s.Store(ctx).Edges().ListFrom(ctx, nodeObject, id)
	if err != nil {
		return nil, fmt.Errorf("list candidate edges: %w", err)
	}
	for _, e := range have {
		if e.EdgeType == edgeDiscoveredBy && e.ToType == nodeObject && e.ToID == parentID {
			return &LateralCandidateResult{CandidateID: id, Edge: edgeDiscoveredBy, Existing: true}, nil
		}
	}
	if err := s.Store(ctx).Edges().Create(ctx, &storage.Edge{
		ID: uuid.NewString(), FromType: nodeObject, FromID: id, ToType: nodeObject, ToID: parentID,
		EdgeType: edgeDiscoveredBy, Weight: 1, CreatedAt: now,
	}); err != nil && !errors.Is(err, storage.ErrAlreadyExists) {
		return nil, fmt.Errorf("discovered_by edge: %w", err)
	}
	return &LateralCandidateResult{CandidateID: id, Edge: edgeDiscoveredBy, Existing: true}, nil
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
// when the entity was already there for this candidate's key.
type LateralPromotionResult struct {
	EntitySlug string `json:"entity_slug"`
	Existing   bool   `json:"existing,omitempty"`
}

// PromoteLateralCandidate promotes a probationary candidate to an entity:
// the entity (slug derived from the identity key, namespace the candidate
// type, title from the preview name or the candidate's title) is created
// with the candidate's identity key in one statement, so the lateral
// resolver finds it from then on, and the candidate is marked promoted. It
// is the only writer of an entity's identity key. A candidate without an
// identity key cannot be promoted. Promotion checks before it writes: a
// slug held by another entity, or a key held by an entity of another slug,
// is storage.ErrAlreadyExists and nothing changes; promoting again, or
// after an interrupted promotion, completes without a second entity.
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
	slug := entitySlugFromKey(key)
	now := time.Now().UTC().Truncate(time.Second)
	life, _ := obj.Metadata["lifecycle"].(map[string]any)
	state, _ := life["state"].(string)
	if state == "" {
		return nil, invalidCandidate("the candidate has no lifecycle state")
	}
	if state != lifecycleProbationary && state != lifecyclePromoted {
		return nil, invalidCandidate("only a probationary candidate can be promoted, this one is " + state)
	}

	existing, err := s.keyedEntity(ctx, key, slug)
	if err != nil {
		return nil, err
	}
	if !existing {
		if _, gerr := s.Store(ctx).Entities().Get(ctx, slug); gerr == nil {
			return nil, fmt.Errorf("slug %q is taken by an entity that is not this candidate's (it may not be visible to you): %w", slug, storage.ErrAlreadyExists)
		} else if !errors.Is(gerr, storage.ErrNotFound) {
			return nil, fmt.Errorf("look up entity: %w", gerr)
		}
		cerr := s.Store(ctx).Entities().CreateWithIdentityKey(ctx, &storage.Entity{
			Slug: slug, Title: candidateTitle(obj), Namespace: stringMeta(obj, "candidate_type"),
			Metadata:  map[string]any{"source": obj.Source, "promoted_from": obj.ID},
			CreatedAt: now, UpdatedAt: now,
		}, key)
		if errors.Is(cerr, storage.ErrAlreadyExists) {
			// Lost a race: fine only when the winner is this candidate's own entity.
			if existing, err = s.keyedEntity(ctx, key, slug); err != nil {
				return nil, err
			}
			if !existing {
				return nil, fmt.Errorf("slug %q or identity key %q was taken meanwhile: %w", slug, key, cerr)
			}
		} else if cerr != nil {
			return nil, fmt.Errorf("create entity: %w", cerr)
		}
	}
	if err := s.markPromoted(ctx, obj, now); err != nil {
		return nil, err
	}
	return &LateralPromotionResult{EntitySlug: slug, Existing: existing}, nil
}

// keyedEntity reports whether the entity holding key is the one named slug;
// a key held by another slug is storage.ErrAlreadyExists.
func (s *Service) keyedEntity(ctx context.Context, key, slug string) (bool, error) {
	holder, err := s.Store(ctx).Entities().GetByIdentityKey(ctx, key)
	switch {
	case errors.Is(err, storage.ErrNotFound):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("look up identity key: %w", err)
	case holder.Slug != slug:
		return false, fmt.Errorf("identity key %q is taken by entity %q: %w", key, holder.Slug, storage.ErrAlreadyExists)
	}
	return true, nil
}

func (s *Service) markPromoted(ctx context.Context, obj *storage.KnowledgeObject, now time.Time) error {
	life, _ := obj.Metadata["lifecycle"].(map[string]any)
	if life == nil {
		life = map[string]any{}
	}
	if life["state"] == lifecyclePromoted {
		return nil
	}
	life["state"] = lifecyclePromoted
	life["promoted_at"] = now.Format(time.RFC3339)
	obj.Metadata["lifecycle"] = life
	obj.Subtype = lifecyclePromoted // the state is also the subtype: see ListLateralCandidates
	obj.UpdatedAt = now
	if err := s.Store(ctx).Objects().Update(ctx, obj); err != nil {
		return fmt.Errorf("mark candidate promoted: %w", err)
	}
	return nil
}

func stringMeta(obj *storage.KnowledgeObject, k string) string {
	v, _ := obj.Metadata[k].(string)
	return v
}

func candidateTitle(obj *storage.KnowledgeObject) string {
	if p, ok := obj.Metadata["preview"].(map[string]any); ok {
		if n, _ := p["name"].(string); n != "" {
			return n
		}
	}
	if len(obj.Summaries) > 0 {
		return obj.Summaries[0]
	}
	return obj.Source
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
