package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ideacrafterslabs/ctxt/internal/content"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/tagfilter"
)

// ErrContentOwnerOnly is returned when a caller that is not the owner (or
// has no viewer at all) asks for content generation: it reads across the
// store and sends text to a model, so it is the owner's.
var ErrContentOwnerOnly = errors.New("content generation is available to the owner only")

// WithContentProvider gives the service the model `ctxt content`
// generates with and its egress rule (providers.content, ADR-090 §14).
func WithContentProvider(p providers.ContentProvider) Option {
	return func(s *Service) { s.contentProvider = p }
}

// contentCandidateCap bounds the objects one generation selects before
// ranking and packing.
const contentCandidateCap = 500

// GeneratedType is the object type of a saved generation.
const GeneratedType = "generated"

// contentSourcePrefix marks the source key of a saved generation.
const contentSourcePrefix = "content:"

// ContentAvailable reports whether a model can generate: prompt and
// template modes need it.
func (s *Service) ContentAvailable() bool { return s.contentProvider.Usable() }

// Content runs one generation (ADR-090): it selects the scope under the
// caller's viewer, keeps back what a hosted model must not see, asks the
// model, checks the citations and, when asked, stores the result as a
// private generated object.
func (s *Service) Content(ctx context.Context, req content.Request) (*content.Result, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	if v, ok := sharing.FromContext(ctx); !ok || !v.IsUnrestricted() {
		return nil, ErrContentOwnerOnly
	}
	cp := s.contentProvider
	listing := req.Mode == content.ModeType && (req.Options.NoLLM || !cp.Usable())
	if req.Options.Save && listing && !req.Options.NoLLM {
		return nil, fmt.Errorf("%w: --save stores a generation, and none can run", content.ErrProviderUnavailable)
	}
	cands, err := s.contentCandidates(ctx, req)
	if err != nil {
		return nil, err
	}
	if len(cands) == 0 {
		return nil, content.ErrNoObjects
	}
	dropped := 0
	if !listing {
		eg := content.Egress{Hosted: cp.Hosted, AllowClasses: cp.AllowClasses, AllowEncrypted: cp.AllowEncrypted}
		cands, dropped = eg.Filter(cands)
		if len(cands) == 0 {
			return nil, fmt.Errorf("%w: every selected object is kept back from a hosted model (providers.content.egress)", content.ErrInvalid)
		}
	}
	budget := cp.ContextChars
	if budget <= 0 {
		budget = 60000
	}
	engine := content.Engine{Gen: cp.LLM, Usable: cp.Usable(), Budget: budget}
	if cp.LLM == nil {
		engine.Gen = nil
	}
	res, err := engine.Run(ctx, content.Input{
		Request: req, Candidates: cands, Dropped: dropped,
		Load: s.GetObject,
	})
	if err != nil {
		return nil, err
	}
	if req.Options.Save && res.Degraded {
		return nil, fmt.Errorf("%w: --save stores a generation, and the model failed", content.ErrProviderUnavailable)
	}
	if req.Options.Save {
		if err := s.saveContent(ctx, req, res, cands); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// contentFilter turns the scope into the object filter that selects it.
func contentFilter(sc content.Scope) (storage.ObjectFilter, error) {
	f := storage.ObjectFilter{
		Mention: sc.Mention, SessionID: sc.Session, SourceMatch: sc.Source,
		Limit: contentCandidateCap,
	}
	if sc.Tagged != "" {
		tags, err := tagfilter.Parse([]string{sc.Tagged})
		if err != nil {
			return f, fmt.Errorf("%w: scope.tagged: %w", content.ErrInvalid, err)
		}
		f.Tags = tags
	}
	if len(sc.IDs) > contentCandidateCap {
		return f, fmt.Errorf("%w: scope.ids holds %d ids; the limit is %d", content.ErrInvalid, len(sc.IDs), contentCandidateCap)
	}
	f.IDs = sc.IDs
	for _, d := range []struct {
		name, value string
		dest        **time.Time
		upper       bool
	}{{"scope.since", sc.Since, &f.After, false}, {"scope.until", sc.Until, &f.Before, true}} {
		if d.value == "" {
			continue
		}
		t, err := ParseInstant(d.value, d.upper)
		if err != nil {
			return f, fmt.Errorf("%w: %s %q: want an RFC 3339 timestamp or YYYY-MM-DD", content.ErrInvalid, d.name, d.value)
		}
		*d.dest = &t
	}
	return f, nil
}

// contentCandidates selects the scope's objects under ctx's viewer and
// ranks them: tags matched first, then relevance to the query, then the
// newest. Objects the command itself saved are left out unless asked.
func (s *Service) contentCandidates(ctx context.Context, req content.Request) ([]*storage.KnowledgeObject, error) {
	sc := req.Scope
	filter, err := contentFilter(sc)
	if err != nil {
		return nil, err
	}
	objs, _, err := s.Store(ctx).Objects().List(ctx, filter)
	if err != nil {
		return nil, err
	}
	rank := map[string]int{}
	if sc.Query != "" {
		// Every word is required: the query selects what is generated
		// from, so it never relaxes as a search does.
		hits, err := tieredByTags(ctx, sc.Query, storage.ObjectFilter{
			Tags: filter.Tags, Mention: filter.Mention, After: filter.After, Before: filter.Before,
			Limit: contentCandidateCap,
		}, func(ctx context.Context, query string, f storage.ObjectFilter) (ftsHits, error) {
			objs, err := s.Store(ctx).Objects().FTSSearch(ctx, query, f)
			return ftsHits{objs: objs}, err
		})
		if err != nil {
			return nil, fmt.Errorf("scope.query: %w", err)
		}
		for i, h := range hits {
			rank[h.ID] = i
		}
	}
	kept := objs[:0:0]
	for _, o := range objs {
		if o.Type == GeneratedType && !req.Options.IncludeGenerated {
			continue
		}
		if _, hit := rank[o.ID]; sc.Query != "" && !hit {
			continue
		}
		kept = append(kept, o)
	}
	matched := func(o *storage.KnowledgeObject) int {
		labels := make([]string, len(o.Tags))
		for i, t := range o.Tags {
			labels[i] = t.Label
		}
		return filter.Tags.Matched(labels)
	}
	sort.SliceStable(kept, func(i, j int) bool {
		a, b := kept[i], kept[j]
		if ma, mb := matched(a), matched(b); ma != mb {
			return ma > mb
		}
		if sc.Query != "" && rank[a.ID] != rank[b.ID] {
			return rank[a.ID] < rank[b.ID]
		}
		return a.CreatedAt.After(b.CreatedAt)
	})
	return kept, nil
}

// inputHash identifies one generation's input: the mode, the type or the
// instruction, the format, and every source read with its content hash.
func inputHash(req content.Request, res *content.Result, byID map[string]*storage.KnowledgeObject) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%s\x00%t\n", req.Mode, req.Type, strings.TrimSpace(req.Instruction), req.Template, res.Format, req.Options.Titled)
	ids := make([]string, 0, len(res.Sources))
	for _, s := range res.Sources {
		ids = append(ids, s.ID)
	}
	slices.Sort(ids)
	for _, id := range ids {
		stamp := ""
		if o := byID[id]; o != nil {
			stamp = o.ContentHash
			if stamp == "" {
				stamp = o.UpdatedAt.UTC().Format(time.RFC3339Nano)
			}
		}
		fmt.Fprintf(h, "%s\x00%s\n", id, stamp)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// reinforceSaved reinforces the object a repeat of the same input saved
// before and returns its id; "" when there is none.
func (s *Service) reinforceSaved(ctx context.Context, key string) (string, error) {
	store := s.Store(ctx)
	existing, err := store.Objects().GetBySourceKey(ctx, key, "")
	if errors.Is(err, storage.ErrNotFound) || (err == nil && existing == nil) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("save content: %w", err)
	}
	now := time.Now().UTC()
	existing.ReinforcementCount++
	existing.LastReinforcedAt = &now
	if err := store.Objects().UpdateUnchanged(ctx, existing, existing.ChangeSeq); err != nil {
		return "", fmt.Errorf("save content: reinforce %s: %w", existing.ID, err)
	}
	return existing.ID, nil
}

// generatedMeta is the metadata of a saved generation (ADR-090 §9).
func generatedMeta(req content.Request, res *content.Result) map[string]any {
	input := req.Type
	switch req.Mode {
	case content.ModePrompt:
		input = req.Instruction
	case content.ModeTemplate:
		input = req.Template
	}
	meta := map[string]any{
		"mode":         req.Mode,
		"input_digest": digest(input),
		"scope":        req.Scope,
		"model":        res.Model,
		"generated_at": res.GeneratedAt.Format(time.RFC3339),
		"format":       res.Format,
	}
	if res.Title != "" {
		meta["title"] = res.Title
	}
	if len(res.Topics) > 0 {
		names := make([]string, len(res.Topics))
		for i, t := range res.Topics {
			names[i] = t.Name
		}
		meta["topics"] = names
		meta["topic_justifications"] = res.Topics
	}
	return meta
}

// saveContent stores res as a private generated object, linked to the
// sources it cites and classed as their union (ADR-090 §9). It sets
// res.ObjectID. The same input again reinforces the stored object.
func (s *Service) saveContent(ctx context.Context, req content.Request, res *content.Result, cands []*storage.KnowledgeObject) error {
	byID := make(map[string]*storage.KnowledgeObject, len(cands))
	for _, c := range cands {
		byID[c.ID] = c
	}
	key := contentSourcePrefix + inputHash(req, res, byID)
	if req.Options.New {
		key += ":" + uuid.NewString()
	} else if id, err := s.reinforceSaved(ctx, key); err != nil || id != "" {
		res.ObjectID = id
		return err
	}

	var classes, cited []string
	for _, src := range res.Sources {
		if !src.Cited {
			continue
		}
		cited = append(cited, src.ID)
		if o := byID[src.ID]; o != nil {
			classes = append(classes, content.ObjectClasses(o)...)
		}
	}
	subtype := req.Type
	if req.Mode != content.ModeType {
		subtype = req.Mode
	}
	now := time.Now().UTC().Truncate(time.Second)
	obj := &storage.KnowledgeObject{
		ID: uuid.NewString(), Type: GeneratedType, Subtype: subtype,
		RawContent: res.Body, TextContent: res.Body,
		Source: contentSourcePrefix + req.Mode, SourceKey: key, Status: storage.ObjectStatusActive,
		Classes:  storage.NormalizeClasses(classes),
		Metadata: generatedMeta(req, res), CreatedAt: now, UpdatedAt: now,
	}
	if res.Title != "" {
		obj.Summaries = []string{res.Title}
	}
	for _, t := range req.Options.Tags {
		if t = strings.TrimSpace(t); t != "" {
			obj.Tags = append(obj.Tags, storage.Tag{Label: t, Source: "user"})
		}
	}
	store := s.Store(ctx)
	if err := store.Objects().Create(ctx, obj); err != nil {
		return fmt.Errorf("save content: %w", err)
	}
	edges := make([]*storage.Edge, 0, len(cited))
	for _, id := range cited {
		edges = append(edges, &storage.Edge{
			ID: uuid.NewString(), FromType: storage.EdgeEndpointObject, FromID: obj.ID,
			ToType: storage.EdgeEndpointObject, ToID: id,
			EdgeType: storage.EdgeTypeDerivedFrom, Weight: 1.0, CreatedAt: now,
		})
	}
	if len(edges) > 0 {
		if err := store.Edges().CreateAll(ctx, edges); err != nil {
			return fmt.Errorf("save content: link sources: %w", err)
		}
	}
	res.ObjectID = obj.ID
	return nil
}
