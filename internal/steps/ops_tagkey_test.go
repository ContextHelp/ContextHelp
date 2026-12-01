package steps

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
)

// Step tag ops resolve against the stored tags by the tag key: under each
// joiner setting, adding a spelling of a stored tag keeps the stored one,
// and removing any spelling removes it.
func TestStepOpsMatchTagsByKey(t *testing.T) {
	stored := []storage.Tag{{Label: "machine learning", Source: "llm"}}
	for _, c := range []struct {
		joiner string
		same   map[string]bool // spelling -> equals "machine learning"
	}{
		{"hyphen", map[string]bool{"machine-learning": true, "Machine_Learning": false, "MACHINE LEARNING": true}},
		{"-", map[string]bool{"machine-learning": true, "Machine_Learning": false}},
		{"underscore", map[string]bool{"machine-learning": false, "Machine_Learning": true}},
		{"_", map[string]bool{"machine-learning": false, "Machine_Learning": true}},
		{"both", map[string]bool{"machine-learning": true, "Machine_Learning": true, "MACHINE LEARNING": true}},
		{"-_", map[string]bool{"machine-learning": true, "Machine_Learning": true}},
	} {
		t.Run(c.joiner, func(t *testing.T) {
			j, _ := taglabel.ParseJoiners(c.joiner)
			prev := taglabel.SetJoiners(j)
			t.Cleanup(func() { taglabel.SetJoiners(prev) })
			for spelling, same := range c.same {
				in := &storage.KnowledgeObject{Tags: slices.Clone(stored)}
				add, _ := json.Marshal([]map[string]any{{"op": "add_tags", "value": []string{spelling}}})
				out, err := ApplyStepOps(in, add)
				if err != nil {
					t.Fatal(err)
				}
				wantAdd := 1
				if !same {
					wantAdd = 2
				}
				if len(out.Tags) != wantAdd || out.Tags[0].Label != "machine learning" {
					t.Errorf("add %q: tags %+v, want %d with the stored spelling kept", spelling, out.Tags, wantAdd)
				}
				rm, _ := json.Marshal([]map[string]any{{"op": "remove_tags", "value": []string{spelling}}})
				out, err = ApplyStepOps(in, rm)
				if err != nil {
					t.Fatal(err)
				}
				if removed := len(out.Tags) == 0; removed != same {
					t.Errorf("remove %q: tags %+v, removed %v want %v", spelling, out.Tags, removed, same)
				}
			}
		})
	}
}
