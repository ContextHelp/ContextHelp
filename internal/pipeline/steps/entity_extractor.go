package steps

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/ideacrafterslabs/ctxt/internal/doclang"
	"github.com/ideacrafterslabs/ctxt/internal/entitylabel"
	"github.com/ideacrafterslabs/ctxt/internal/mentions"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// mentionRe matches @namespace.slug references in text.
// The leading (?:^|[\s(]) ensures we don't match email addresses (user@host).
var mentionRe = regexp.MustCompile(`(?:^|[\s(,;])@([a-z][a-z0-9_-]*(?:\.[a-z][a-z0-9_-]*)+)`)

// mentionTokenRe is one whole @namespace.slug item of a model's list
// (the @ may be missing).
var mentionTokenRe = regexp.MustCompile(`^@?([a-z][a-z0-9_-]*(?:\.[a-z][a-z0-9_-]*)+)$`)

// EntityExtractor extracts @namespace.slug mentions from content.
// It first scans for literal @mentions in the text (heuristic), then
// optionally uses an LLM to surface implicit entity references.
type EntityExtractor struct {
	pipeline.BaseContract
	llm providers.LLMProvider
}

func NewEntityExtractor() *EntityExtractor {
	return &EntityExtractor{
		BaseContract: pipeline.NewBaseContract(pipeline.StepContract{
			Requires:  []string{"RawContent"},
			Produces:  []string{"Mentions", "Graph"},
			Resources: []string{pipeline.ResourceLLM},
			// 2: model mentions drop reasoning text, and an item that is
			// not one whole @namespace.slug token is no mention.
			// 3: the model names each entity as {ns, name as written, type};
			// the code derives the slug, and the entity_mention node
			// records the surface form and the language of its passage
			// (ADR-087 section 2).
			// 4: eight namespaces (place, event and work join); the
			// namespace follows the type the model gave for the known
			// confusions, dates and amounts are no entity, and one
			// malformed item no longer drops the whole list (ADR-087
			// section 2, namespace stability).
			Version: 4,
		}),
	}
}

// NewEntityExtractorWithLLM creates an EntityExtractor that uses an LLM to
// surface implicit entity references beyond literal @mention syntax.
func NewEntityExtractorWithLLM(llm providers.LLMProvider) *EntityExtractor {
	e := NewEntityExtractor()
	e.llm = llm
	return e
}

func (e *EntityExtractor) Name() string { return "entity_extractor" }

func (e *EntityExtractor) ProviderUses(context.Context) []pipeline.ProviderUse { return llmUses(e.llm) }

func (e *EntityExtractor) Run(ctx context.Context, draft *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	seen := make(map[string]bool)
	var slugs []string

	// 0. Caller-asserted mentions (e.g. `ctxt analyze --mentions
	//    "@client.acme"`) are pre-populated on draft.Mentions by the worker
	//    before the pipeline runs. Seed `seen` with their slugs so steps 1+2
	//    don't double-insert when the same slug is also detected from text.
	//    Caller-supplied wins on conflict. They stay first on draft.Mentions;
	//    the boundary tells each node below which field its mention came from.
	userMentions := len(draft.Mentions)
	for _, u := range draft.Mentions {
		s := u.String()
		const prefix = "ctxt://entity/"
		if !strings.HasPrefix(s, prefix) {
			continue
		}
		// Convert path form (namespace/slug) back to dot form (namespace.slug)
		// so it dedupes with regex matches that produce dotted slugs.
		slug := strings.TrimPrefix(s, prefix)
		dotted := strings.ReplaceAll(slug, "/", ".")
		seen[dotted] = true
	}

	var labels map[string]entityLabel
	if !hasNoTranscript(draft) {
		// 1. Heuristic: scan for literal @namespace.slug tokens.
		for _, m := range mentionRe.FindAllStringSubmatch(draft.RawContent, -1) {
			slug := m[1] // capture group 1: namespace.slug without leading @
			if !seen[slug] {
				seen[slug] = true
				slugs = append(slugs, slug)
			}
		}

		// 2. LLM augmentation: the model names the entities in the content as
		//    written; the code derives the slugs and records the surface forms.
		var modelSlugs []string
		modelSlugs, labels = e.modelEntities(ctx, draft, seen)
		slugs = append(slugs, modelSlugs...)
	}

	// Merge: keep caller-asserted mentions (already on draft.Mentions) and
	// append the text-extracted ones. Order: user-asserted first.
	draft.Mentions = append(draft.Mentions, mentions.ParseSlice(slugs)...)

	// Intra-object graph: one NodeTypeEntityMention node per mention with an
	// EdgeTypeReferences edge pointing to the entity URI. The node records
	// the field the mention came from: the mention edges written later
	// (entity_resolver, the worker, fan-out) carry it as their provenance.
	// Inter-object edges (object → entity in the edges table) are written by
	// entity_resolver, NOT here — that is the layer boundary (ADR-063).
	if draft.ID != "" && len(draft.Mentions) > 0 {
		if draft.Graph == nil {
			draft.Graph = &storage.ObjectGraph{}
		}
		pre := slices.Clone(draft.Graph.Nodes)
		for i, u := range draft.Mentions {
			if ownNode(pre, storage.NodeTypeEntityMention, u.String(), "entity_extractor") {
				// A node an earlier run made takes this run's surface form.
				if n := draft.Graph.MentionNode(u.String()); n != nil {
					if n.Metadata == nil {
						n.Metadata = map[string]any{}
					}
					labels[u.String()].mark(n.Metadata)
				}
				continue
			}
			nodeID := freeNodeID(draft.Graph, draft.ID, storage.NodeTypeEntityMention, i)
			field := storage.MentionSourceRawContent
			if i < userMentions {
				field = storage.MentionSourceMentions
			}
			md := map[string]any{storage.ProvenanceSourceField: field}
			labels[u.String()].mark(md)
			draft.Graph.Nodes = append(draft.Graph.Nodes, storage.GraphNode{
				ID:       nodeID,
				NodeType: storage.NodeTypeEntityMention,
				Label:    u.String(),
				Order:    i,
				Metadata: md,
			})
			draft.Graph.Edges = append(draft.Graph.Edges, storage.GraphEdge{
				ID:       fmt.Sprintf("%s->%s", nodeID, u.String()),
				FromID:   nodeID,
				ToID:     u.String(),
				EdgeType: storage.EdgeTypeReferences,
			})
		}
	}

	return draft, nil
}

// modelEntities asks the LLM to name the entities in the content as
// written and returns the slugs it adds (dotted, not yet in seen, which it
// updates) and the surface form of each mention it named. An old-style
// @namespace.slug reply still reads and records no surface form. On LLM
// failure it returns nothing: the heuristic slugs stand.
func (e *EntityExtractor) modelEntities(ctx context.Context, draft *storage.KnowledgeObject, seen map[string]bool) ([]string, map[string]entityLabel) {
	labels := map[string]entityLabel{}
	if !canGenerate(e.llm) || len(draft.RawContent) < 50 {
		return nil, labels
	}
	content := draft.RawContent
	if len(content) > 2000 {
		content = content[:2000]
	}
	prompt := "Identify named entities in this content. Return only a JSON array, no explanation. " +
		`Each item is an object {"ns": one of the namespaces below, "name": the entity's name exactly as written ` +
		`in the content, "type": one short common noun in English for what it is, such as city, river, company, war}.` + "\n" +
		"Namespaces:\n" + namespaceGuide + "\n" +
		"Give a thing the one namespace it belongs to, whatever the text does with it. " +
		"Skip dates, years, centuries, amounts and generic nouns. Return [] when there is none.\n\n" +
		"Content:\n" + content
	resp, err := e.llm.Generate(ctx, prompt)
	if err != nil {
		return nil, labels
	}
	// A blank reply is a valid empty list: a strict model answers that way
	// when it finds no entity. A reply cut off before it said anything is
	// the provider's to detect. Only the answer after any reasoning block
	// counts, and only an item that is well formed is a mention.
	docLang := documentLanguage(draft, content)
	var slugs []string
	for _, it := range readEntityReply(resp) {
		dotted := strings.ReplaceAll(it.slug, "/", ".")
		if key := "ctxt://entity/" + it.slug; it.name != "" {
			if _, ok := labels[key]; !ok {
				labels[key] = entityLabel{name: it.name, typ: it.typ, lang: surfaceLanguage(content, it.name, it.ns, docLang)}
			}
		}
		if !seen[dotted] {
			seen[dotted] = true
			slugs = append(slugs, dotted)
		}
	}
	return slugs, labels
}

// Keys of an entity_mention node's Metadata that hold the surface form of
// the mention as the document wrote it, the language of its passage and
// the type the model gave it. They feed entity_labels (ADR-087 section 2).
const (
	MetaEntityLabel     = storage.MentionMetaLabel
	MetaEntityLabelLang = storage.MentionMetaLabelLang
	MetaEntityType      = storage.MentionMetaType
)

// maxEntityNameLen bounds a name as written: a longer string is a
// sentence, not a name.
const maxEntityNameLen = 120

// entityLabel is what the extractor learned about the surface form of
// one mention.
type entityLabel struct {
	name, typ, lang string
}

// mark writes the label onto an entity_mention node's metadata; a zero
// label writes nothing.
func (l entityLabel) mark(md map[string]any) {
	if l.name == "" {
		return
	}
	md[MetaEntityLabel] = l.name
	md[MetaEntityLabelLang] = l.lang
	if l.typ != "" {
		md[MetaEntityType] = l.typ
	}
}

// entityItem is one well-formed entity the model named: its namespace,
// the derived slug and, for a structured item, the name as written.
type entityItem struct {
	ns, slug, name, typ string
}

// readEntityReply reads the model's reply after any reasoning block: a
// JSON array of {ns, name, type} items, or the older comma- or
// line-separated list of whole @namespace.slug tokens. Anything else is
// no entity.
func readEntityReply(reply string) []entityItem {
	body := stripThinkBefore(reply, "[")
	if items, ok := readStructuredItems(body); ok {
		return items
	}
	var out []entityItem
	tokens := strings.FieldsFunc(stripThink(reply), func(r rune) bool { return r == ',' || r == '\n' || r == '\r' })
	for _, raw := range tokens {
		if m := mentionTokenRe.FindStringSubmatch(strings.TrimSpace(raw)); m != nil {
			slug := strings.ReplaceAll(m[1], ".", "/")
			out = append(out, entityItem{ns: strings.SplitN(slug, "/", 2)[0], slug: slug})
		}
	}
	return out
}

// readStructuredItems reads the JSON items of body; ok is false when body
// holds none. A list that does not parse whole is read item by item, so
// one malformed item costs only itself.
func readStructuredItems(body string) ([]entityItem, bool) {
	start, end := strings.Index(body, "["), strings.LastIndex(body, "]")
	if start < 0 || end < start {
		return nil, false
	}
	var raw []rawEntityItem
	if err := json.Unmarshal([]byte(body[start:end+1]), &raw); err != nil {
		raw = raw[:0]
		for _, obj := range flatObjectRe.FindAllString(body[start:end+1], -1) {
			var r rawEntityItem
			if json.Unmarshal([]byte(obj), &r) == nil {
				raw = append(raw, r)
			}
		}
		if len(raw) == 0 {
			return nil, false
		}
	}
	var out []entityItem
	for _, r := range raw {
		name, typ := strings.TrimSpace(r.Name), strings.TrimSpace(r.Type)
		ns, ok := canonicalNamespace(strings.ToLower(strings.TrimSpace(r.NS)), typ)
		if !ok || name == "" || len([]rune(name)) > maxEntityNameLen || strings.ContainsFunc(name, unicode.IsControl) || isNoise(name, typ) {
			continue
		}
		slug := entitylabel.Slug(ns, name)
		if slug == "" {
			continue
		}
		out = append(out, entityItem{ns: ns, slug: slug, name: name, typ: typ})
	}
	return out, true
}

// rawEntityItem is one item as the model wrote it.
type rawEntityItem struct {
	NS   string `json:"ns"`
	Name string `json:"name"`
	Type string `json:"type"`
}

// flatObjectRe is one JSON object with no nested object, an item of the list.
var flatObjectRe = regexp.MustCompile(`\{[^{}]*\}`)

// documentLanguage is the language of the document: the stored
// metadata.doc_language, else the one detected over its text, else "".
func documentLanguage(draft *storage.KnowledgeObject, content string) string {
	if l, _ := draft.Metadata[MetaDocLanguage].(string); l != "" {
		return l
	}
	if d := doclang.Detect(content); d.Known() {
		return d.Code
	}
	return ""
}

// surfaceLanguage is the language of a name as the document wrote it: mul
// for a person (a name that is language-neutral), else the language of
// the sentence that holds it, else the document's, else und.
func surfaceLanguage(content, name, ns, docLang string) string {
	if ns == "person" {
		return storage.LabelLangMultilingual
	}
	if d := doclang.Detect(entitylabel.Passage(content, name)); d.Known() {
		return d.Code
	}
	if docLang != "" {
		return docLang
	}
	return storage.LabelLangUndetermined
}
