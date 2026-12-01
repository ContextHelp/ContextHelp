package storage

import (
	"reflect"
	"testing"
	"time"
)

func TestMentionProvenance(t *testing.T) {
	const obj = "obj-1"
	const alice = "ctxt://entity/person/alice"
	const acme = "ctxt://entity/org/acme"
	g := &ObjectGraph{Nodes: []GraphNode{
		// A non-mention node with the same label must not be picked.
		{ID: NewNodeID(obj, NodeTypeSection, 0), NodeType: NodeTypeSection, Label: alice},
		{
			ID: NewNodeID(obj, NodeTypeEntityMention, 0), NodeType: NodeTypeEntityMention, Label: alice,
			Metadata: map[string]any{ProvenanceSourceField: MentionSourceRawContent},
		},
		{ID: NewNodeID(obj, NodeTypeEntityMention, 1), NodeType: NodeTypeEntityMention, Label: acme},
	}}

	tests := []struct {
		name    string
		g       *ObjectGraph
		mention string
		want    map[string]any
	}{
		{
			name: "nil graph", g: nil, mention: alice,
			want: map[string]any{ProvenanceSourceNode: "", ProvenanceSourceField: MentionSourceMentions},
		},
		{
			name: "node records its field", g: g, mention: alice,
			want: map[string]any{ProvenanceSourceNode: "obj-1/entity_mention/0", ProvenanceSourceField: MentionSourceRawContent},
		},
		{
			name: "node without a field", g: g, mention: acme,
			want: map[string]any{ProvenanceSourceNode: "obj-1/entity_mention/1", ProvenanceSourceField: MentionSourceMentions},
		},
		{
			name: "no node for the mention", g: g, mention: "ctxt://entity/project/x",
			want: map[string]any{ProvenanceSourceNode: "", ProvenanceSourceField: MentionSourceMentions},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MentionProvenance(tt.g, tt.mention); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("MentionProvenance(%q) = %v, want %v", tt.mention, got, tt.want)
			}
		})
	}
	if n := len(g.Nodes); n != 3 {
		t.Errorf("MentionProvenance added nodes: %d, want 3", n)
	}
}

func TestMentionLabels(t *testing.T) {
	now := time.Date(2026, 8, 4, 12, 0, 0, 0, time.UTC)
	node := func(id, label string, md map[string]any) GraphNode {
		return GraphNode{ID: id, NodeType: NodeTypeEntityMention, Label: label, Metadata: md}
	}
	obj := &KnowledgeObject{ID: "obj-1", Graph: &ObjectGraph{Nodes: []GraphNode{
		node("obj-1/entity_mention/0", "ctxt://entity/concept/allemagne", map[string]any{MentionMetaLabel: "Allemagne", MentionMetaLabelLang: "fr"}),
		node("obj-1/entity_mention/1", "ctxt://entity/person/bo", map[string]any{ProvenanceSourceField: MentionSourceRawContent}),
		node("obj-1/entity_mention/2", "ctxt://entity/org/acme", map[string]any{MentionMetaLabel: "Acme"}),
		node("obj-1/entity_mention/3", "not a uri", map[string]any{MentionMetaLabel: "Nope", MentionMetaLabelLang: "en"}),
		{ID: "obj-1/tag/0", NodeType: NodeTypeTag, Label: "ctxt://entity/org/other", Metadata: map[string]any{MentionMetaLabel: "Other"}},
	}}}
	got := MentionLabels(obj, now)
	if len(got) != 2 {
		t.Fatalf("labels = %+v, want the two mentions that carry a surface form and a URI", got)
	}
	fr, und := got[0], got[1]
	if fr.EntitySlug != "concept/allemagne" || fr.Label != "Allemagne" || fr.Lang != "fr" || fr.Norm != "allemagne" ||
		fr.SourceObjectID != "obj-1" || fr.Kind != LabelKindAlt {
		t.Errorf("French label = %+v", fr)
	}
	if und.EntitySlug != "org/acme" || und.Lang != LabelLangUndetermined {
		t.Errorf("a node naming no language gives und: %+v", und)
	}
	if MentionLabels(nil, now) != nil || MentionLabels(&KnowledgeObject{}, now) != nil {
		t.Error("an object with no graph has no labels")
	}
}
