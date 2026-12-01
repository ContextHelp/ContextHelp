package entitymerge

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/entitylabel"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// MetaDocLanguage is the key of an object's metadata that holds its
// document language (the doc_language step).
const MetaDocLanguage = "doc_language"

// metaThreadID is the metadata key of an object captured from a mail
// or chat thread.
const metaThreadID = "thread_id"

// defaultMaxObjects bounds the objects read for one entity.
const defaultMaxObjects = 12

// ObjectReader reads one object by ID.
type ObjectReader interface {
	Get(ctx context.Context, id string) (*storage.KnowledgeObject, error)
}

// StoreEvidence builds Profiles from the stored objects and edges: the
// objects that carry an entity's labels or mention it, the passages that
// hold its names, the entities named beside it.
type StoreEvidence struct {
	Entities storage.EntityStore
	Edges    storage.EdgeStore
	Objects  ObjectReader
	// MaxObjects bounds the objects read per entity; 12 when zero.
	MaxObjects int
}

var _ Evidence = StoreEvidence{}

var figureRe = regexp.MustCompile(`\d[\d.,]*\d|\d`)

// figuresOf returns the dates and numbers of text that carry at least
// three digits (a year, a figure), separators removed.
func figuresOf(text string) []string {
	var out []string
	for _, m := range figureRe.FindAllString(text, -1) {
		d := strings.NewReplacer(".", "", ",", "").Replace(m)
		if len(d) >= 3 {
			out = append(out, d)
		}
	}
	return out
}

// Profile implements Evidence.
func (s StoreEvidence) Profile(ctx context.Context, e *storage.Entity, labels []storage.EntityLabel) (Profile, error) {
	var p Profile
	members := map[string]bool{e.Slug: true}
	objs := map[string]bool{}
	for _, l := range labels {
		members[l.EntitySlug] = true
		if l.SourceObjectID != "" {
			objs[l.SourceObjectID] = true
		}
		if l.Lang != storage.LabelLangUndetermined && l.Lang != storage.LabelLangMultilingual && !slices.Contains(p.Langs, l.Lang) {
			p.Langs = append(p.Langs, l.Lang)
		}
	}
	ids, err := s.objectIDs(ctx, members, objs)
	if err != nil {
		return p, err
	}
	var names []storage.EntityLabel
	seen := map[string]bool{}
	for _, l := range labels {
		if !seen[l.Norm] {
			seen[l.Norm] = true
			names = append(names, l)
		}
	}
	co := map[string]bool{}
	for _, id := range ids {
		obj, err := s.Objects.Get(ctx, id)
		if errors.Is(err, storage.ErrNotFound) || obj == nil {
			continue
		}
		if err != nil {
			return p, err
		}
		s.read(obj, names, &p)
		if err := s.coMentioned(ctx, obj.ID, members, co); err != nil {
			return p, err
		}
	}
	for slug := range co {
		p.CoMentioned = append(p.CoMentioned, slug)
	}
	slices.Sort(p.CoMentioned)
	slices.Sort(p.Figures)
	p.Figures = slices.Compact(p.Figures)
	slices.Sort(p.Threads)
	p.Threads = slices.Compact(p.Threads)
	slices.Sort(p.Langs)
	return p, nil
}

// objectIDs returns, in a stable order and bounded by MaxObjects, the
// objects that carry a label of the entity (objs) or mention one of its
// members.
func (s StoreEvidence) objectIDs(ctx context.Context, members, objs map[string]bool) ([]string, error) {
	for m := range members {
		edges, err := s.Edges.ListTo(ctx, storage.EdgeEndpointEntity, "ctxt://entity/"+m)
		if err != nil {
			return nil, err
		}
		for _, ed := range edges {
			if ed.FromType == storage.EdgeEndpointObject && ed.EdgeType == storage.EdgeTypeMentions {
				objs[ed.FromID] = true
			}
		}
	}
	ids := make([]string, 0, len(objs))
	for id := range objs {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	limit := s.MaxObjects
	if limit <= 0 {
		limit = defaultMaxObjects
	}
	return ids[:min(limit, len(ids))], nil
}

// read takes from obj the passages that carry the names, the language
// and the thread. An encrypted object gives no passage.
func (s StoreEvidence) read(obj *storage.KnowledgeObject, names []storage.EntityLabel, p *Profile) {
	lang, _ := obj.Metadata[MetaDocLanguage].(string)
	if lang != "" && !slices.Contains(p.Langs, lang) {
		p.Langs = append(p.Langs, lang)
	}
	if obj.SessionID != "" {
		p.Threads = append(p.Threads, "session:"+obj.SessionID)
	}
	if t, _ := obj.Metadata[metaThreadID].(string); t != "" {
		p.Threads = append(p.Threads, "thread:"+t)
	}
	if obj.Encrypted {
		return
	}
	text := obj.TextContent
	if text == "" {
		text = obj.RawContent
	}
	for _, l := range names {
		if sentence := entitylabel.Passage(text, l.Label); sentence != "" {
			p.Contexts = append(p.Contexts, Context{Norm: l.Norm, Sentence: strings.TrimSpace(sentence), Lang: lang})
			p.Figures = append(p.Figures, figuresOf(sentence)...)
		}
	}
}

// coMentioned adds to co the canonical entities the object mentions,
// except the members of the entity itself.
func (s StoreEvidence) coMentioned(ctx context.Context, objectID string, members, co map[string]bool) error {
	edges, err := s.Edges.ListFrom(ctx, storage.EdgeEndpointObject, objectID)
	if err != nil {
		return err
	}
	for _, ed := range edges {
		if ed.EdgeType != storage.EdgeTypeMentions || ed.ToType != storage.EdgeEndpointEntity {
			continue
		}
		slug := storage.MentionTargetSlug(ed.ToID)
		if slug == "" || members[slug] {
			continue
		}
		if ent, err := s.Entities.Get(ctx, slug); err == nil {
			if ent.MergedInto != "" {
				slug = ent.MergedInto
			}
			if !members[slug] {
				co[slug] = true
			}
		}
	}
	return nil
}
