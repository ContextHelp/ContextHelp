package storage

import (
	"reflect"
	"strings"
	"testing"
)

func TestDropInvalidTags(t *testing.T) {
	obj := &KnowledgeObject{
		Tags: []Tag{
			{Label: "ok", Source: "llm"},
			{Label: "nul\x00", Source: "llm"},
			{Label: strings.Repeat("x", 300), Source: "github"},
			{Label: "écriture 🚀", Source: "llm"},
		},
		Metadata: map[string]any{"keep": 1},
	}
	DropInvalidTags(obj)
	if got := []string{obj.Tags[0].Label, obj.Tags[1].Label}; len(obj.Tags) != 2 || got[0] != "ok" || got[1] != "écriture 🚀" {
		t.Fatalf("tags = %+v", obj.Tags)
	}
	dropped := obj.Metadata[MetaTagsDropped].([]any)
	if len(dropped) != 2 || obj.Metadata["keep"] != 1 {
		t.Fatalf("metadata = %v", obj.Metadata)
	}
	if want := map[string]any{"label": `"nul\x00"`, "source": "llm", "reason": "control character U+0000"}; !reflect.DeepEqual(dropped[0], want) {
		t.Errorf("dropped[0] = %v, want %v", dropped[0], want)
	}
	if r := dropped[1].(map[string]any)["reason"]; r != "300 bytes; at most 256" {
		t.Errorf("dropped[1] reason = %v", r)
	}

	clean := &KnowledgeObject{Tags: []Tag{{Label: "a"}}}
	DropInvalidTags(clean)
	if clean.Metadata != nil {
		t.Errorf("nothing dropped must leave metadata alone: %v", clean.Metadata)
	}
}
