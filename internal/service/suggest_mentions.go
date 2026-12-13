package service

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/mentions"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// queryMentions is the visible entities whose slug, title or an alias
// contains the query; one starting with it fits best. A query in
// mention form (@namespace.name) is matched as a slug.
func (s *Service) queryMentions(ctx context.Context, req SuggestRequest, prof config.FocusProfile) ([]*candidate, error) {
	q := req.Query
	if strings.HasPrefix(q, "@") {
		q = strings.ReplaceAll(strings.TrimPrefix(q, "@"), ".", "/")
	}
	ents, err := s.ListVisibleEntities(ctx, storage.EntityFilter{
		Query: q, Namespaces: prof.MentionNamespaces, Limit: suggestQueryCap,
	}, req.Visible)
	if err != nil {
		return nil, err
	}
	lq := strings.ToLower(q)
	out := make([]*candidate, 0, len(ents))
	for _, e := range ents {
		c := entityCandidate(e)
		c.evidence = 0.5
		for _, name := range entityNames(e) {
			if strings.HasPrefix(strings.ToLower(name), lq) {
				c.evidence = 1
				break
			}
		}
		out = append(out, c)
	}
	return out, s.countMentions(ctx, out)
}

// draftMentions is the visible entities the draft names (title, an
// alias or the slug's name as words, or a literal @namespace.name),
// plus, with a model, the mentions it proposes.
func (s *Service) draftMentions(ctx context.Context, req SuggestRequest, prof config.FocusProfile, model *suggestCall) ([]*candidate, error) {
	ents, err := s.ListVisibleEntities(ctx, storage.EntityFilter{
		Namespaces: prof.MentionNamespaces, Limit: suggestVocabCap,
	}, req.Visible)
	if err != nil {
		return nil, err
	}
	ev := newEvidence(req.Title, req.Content, req.URL, suggestContentBytes)
	vocab := make(map[string]*candidate, len(ents))
	picked := map[string]*candidate{}
	for _, e := range ents {
		c := entityCandidate(e)
		vocab[e.Slug] = c
		for _, name := range entityNames(e) {
			c.evidence = math.Max(c.evidence, ev.weight(name))
		}
		if c.evidence > 0 {
			picked[c.key] = c
		}
	}
	extracted, usedModel := s.extractMentions(ctx, req, model)
	for i, slug := range extracted {
		c, ok := vocab[slug]
		if !ok {
			c = s.resolveVisible(ctx, slug, req.Visible, prof.MentionNamespaces)
		}
		if c != nil {
			c.evidence += literalMention
			picked[c.key] = c
			continue
		}
		v := mentionValue(slug)
		if usedModel && mentions.IsToken(v) && picked[v] == nil {
			picked[v] = &candidate{value: v, key: v, base: newValueScore(i)}
		}
	}
	out := mapValues(picked)
	return out, s.countMentions(ctx, out)
}

// extractMentions runs the entity extractor over the draft: literal
// @namespace.name mentions, and the model's when one may be asked. It
// returns the entity slugs in order and whether the model was asked.
func (s *Service) extractMentions(ctx context.Context, req SuggestRequest, model *suggestCall) ([]string, bool) {
	ext := steps.NewEntityExtractor()
	if model != nil {
		ext = steps.NewEntityExtractorWithLLM(model)
	}
	mctx, cancel := context.WithTimeout(ctx, s.suggestTimeout())
	defer cancel()
	draft := &storage.KnowledgeObject{RawContent: draftText(req)}
	if _, err := ext.Run(mctx, draft); err != nil {
		// The error class only: a provider error may quote the prompt.
		slog.Debug("suggest: mention extraction failed", "err_type", fmt.Sprintf("%T", err))
		return nil, false
	}
	usedModel := model.used() != SuggestModelNone
	slugs := make([]string, 0, len(draft.Mentions))
	for _, u := range draft.Mentions {
		if slug := storage.MentionSlug(u); slug != "" {
			slugs = append(slugs, slug)
		}
	}
	return slugs, usedModel
}

// resolveVisible is the candidate of the entity slug names (by slug or
// alias), or nil when there is none or the caller may not list it.
func (s *Service) resolveVisible(ctx context.Context, slug string, visible func(string) bool, namespaces []string) *candidate {
	e, err := s.ResolveEntity(ctx, slug)
	if err != nil {
		return nil
	}
	if (visible != nil && !visible(e.Namespace)) || (len(namespaces) > 0 && !slices.Contains(namespaces, e.Namespace)) {
		return nil
	}
	return entityCandidate(e)
}

func entityCandidate(e *storage.Entity) *candidate {
	v := mentionValue(e.Slug)
	return &candidate{value: v, key: strings.ToLower(v), existing: true}
}

// entityNames is what text may call e: its title, aliases and the last
// segment of its slug.
func entityNames(e *storage.Entity) []string {
	name := e.Slug
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	return append([]string{e.Title, name}, e.Aliases...)
}

// mentionValue is an entity slug (namespace/name) as a mention.
func mentionValue(slug string) string {
	return "@" + strings.ReplaceAll(slug, "/", ".")
}

// countMentions fills each existing candidate's count: the objects
// mentioning it the caller may see.
func (s *Service) countMentions(ctx context.Context, cands []*candidate) error {
	edges := s.Store(ctx).Edges()
	for _, c := range cands {
		if !c.existing {
			continue
		}
		u, ok := mentions.Parse(c.value)
		if !ok {
			continue
		}
		n, err := edges.CountMentionsTo(ctx, storage.EdgeEndpointEntity, storage.MentionTarget(u))
		if err != nil {
			return err
		}
		c.count = n
	}
	return nil
}
