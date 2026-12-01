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
)

// MentionLabels returns the labels the entity_mention nodes of obj
// carry: one per mention whose node recorded a surface form, in the
// language of its passage (und when the node names none), with obj as
// the source object. A node without a surface form (a literal @mention,
// a caller-asserted one, a model token) yields none.
func MentionLabels(obj *KnowledgeObject, now time.Time) []EntityLabel {
	if obj == nil || obj.Graph == nil {
		return nil
	}
	var out []EntityLabel
	for _, n := range obj.Graph.Nodes {
		if n.NodeType != NodeTypeEntityMention {
			continue
		}
		name, _ := n.Metadata[MentionMetaLabel].(string)
		slug := MentionTargetSlug(n.Label)
		if name == "" || slug == "" {
			continue
		}
		lang, _ := n.Metadata[MentionMetaLabelLang].(string)
		if l, ok := NewEntityLabel(slug, lang, name, LabelKindAlt, obj.ID, now); ok {
			out = append(out, l)
		}
	}
	return out
}
