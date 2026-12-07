package storage

import "time"

// Keys of Edge.Metadata on mentions and mentioned_in edges: where in the
// source object the mention was found. A restricted viewer sees the edge
// only while that field, and that node when there is one, is projected
// and unmasked, so every writer of these edges sets both keys.
const (
	// ProvenanceSourceField is the KnowledgeObject JSON field name the
	// mention was read from. Always set; see MentionSource*.
	ProvenanceSourceField = "source_field"
	// ProvenanceSourceNode is the ID of the entity_mention node that
	// holds the mention, or "" when the object's graph has none for it.
	ProvenanceSourceNode = "source_node"
)

// Values of ProvenanceSourceField on an edge, and of the same key on an
// entity_mention node's Metadata, where the step that creates the node
// records which field the mention came from.
const (
	// MentionSourceRawContent: extracted from RawContent, by the literal
	// @mention scan or the LLM pass over it.
	MentionSourceRawContent = "raw_content"
	// MentionSourceMentions: read from the object's mentions field as the
	// caller asserted it; no text of the object is known to hold it.
	MentionSourceMentions = "mentions"
)

// MentionNode returns the entity_mention node of g labelled with the
// mention's URI string, or nil when g has none.
func (g *ObjectGraph) MentionNode(mention string) *GraphNode {
	if g == nil {
		return nil
	}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if n.NodeType == NodeTypeEntityMention && n.Label == mention {
			return n
		}
	}
	return nil
}

// MentionProvenance returns the metadata a mentions or mentioned_in edge
// carries for the mention (its URI string) of the object whose graph is
// g: ProvenanceSourceNode names the entity_mention node that holds it and
// ProvenanceSourceField the field that node recorded. Without such a
// node the mention is known only from the object's mentions field, so
// the node is "" and the field is MentionSourceMentions. It never adds a
// node to g.
func MentionProvenance(g *ObjectGraph, mention string) map[string]any {
	node := g.MentionNode(mention)
	if node == nil {
		return map[string]any{
			ProvenanceSourceNode:  "",
			ProvenanceSourceField: MentionSourceMentions,
		}
	}
	field, _ := node.Metadata[ProvenanceSourceField].(string)
	if field == "" {
		field = MentionSourceMentions
	}
	return map[string]any{
		ProvenanceSourceNode:  node.ID,
		ProvenanceSourceField: field,
	}
}

// Keys of an entity_mention node's Metadata that hold the surface form of
// the mention as the document wrote it, the language of its passage and
// the type the model gave it. entity_extractor writes them and
// MentionLabels reads them (ADR-087 section 2).
const (
	MentionMetaLabel     = "entity_label"
	MentionMetaLabelLang = "entity_label_lang"
	MentionMetaType      = "entity_type"
	// MentionMetaAltLabels holds additional distinct (label, lang) surface
	// forms observed for the same entity mention across multiple windows.
	// Stored as []map[string]any with "label" and "lang" string keys so it
	// round-trips cleanly through JSON serialization of GraphNode.Metadata.
	MentionMetaAltLabels = "entity_alt_labels"
)

// MentionAltLabel is an additional surface form and language recorded on an
// entity_mention node beyond its primary MentionMetaLabel.
type MentionAltLabel struct {
	Label string
	Lang  string
}

// MentionNodeAltLabels extracts any additional (label, lang) pairs stored under
// MentionMetaAltLabels in an entity_mention node's metadata. It accepts both
// typed slices written in memory and []any decoded from JSON.
func MentionNodeAltLabels(md map[string]any) []MentionAltLabel {
	if md == nil {
		return nil
	}
	raw, ok := md[MentionMetaAltLabels]
	if !ok || raw == nil {
		return nil
	}
	var out []MentionAltLabel
	switch items := raw.(type) {
	case []map[string]any:
		for _, m := range items {
			out = appendAltLabelFromMap(out, m)
		}
	case []map[string]string:
		for _, m := range items {
			if lbl := m["label"]; lbl != "" {
				out = append(out, MentionAltLabel{Label: lbl, Lang: m["lang"]})
			}
		}
	case []any:
		for _, item := range items {
			if m, ok := item.(map[string]any); ok {
				out = appendAltLabelFromMap(out, m)
			}
		}
	}
	return out
}

func appendAltLabelFromMap(out []MentionAltLabel, m map[string]any) []MentionAltLabel {
	lbl, _ := m["label"].(string)
	if lbl == "" {
		return out
	}
	lang, _ := m["lang"].(string)
	return append(out, MentionAltLabel{Label: lbl, Lang: lang})
}

// MentionLabels returns the labels the entity_mention nodes of obj
// carry: one per distinct (entity, language, normalised surface form)
// recorded on its nodes, in the language of its passage (und when the
// node names none), with obj as the source object. A node without a
// surface form (a literal @mention, a caller-asserted one, a model token)
// yields none.
func MentionLabels(obj *KnowledgeObject, now time.Time) []EntityLabel {
	if obj == nil || obj.Graph == nil {
		return nil
	}
	var out []EntityLabel
	seen := map[string]bool{}
	appendLabel := func(slug, lang, name string) {
		if name == "" {
			return
		}
		if l, ok := NewEntityLabel(slug, lang, name, LabelKindAlt, obj.ID, now); ok && !seen[l.ID] {
			seen[l.ID] = true
			out = append(out, l)
		}
	}
	for _, n := range obj.Graph.Nodes {
		if n.NodeType != NodeTypeEntityMention {
			continue
		}
		slug := MentionTargetSlug(n.Label)
		if slug == "" {
			continue
		}
		name, _ := n.Metadata[MentionMetaLabel].(string)
		lang, _ := n.Metadata[MentionMetaLabelLang].(string)
		appendLabel(slug, lang, name)
		for _, alt := range MentionNodeAltLabels(n.Metadata) {
			appendLabel(slug, alt.Lang, alt.Label)
		}
	}
	return out
}
