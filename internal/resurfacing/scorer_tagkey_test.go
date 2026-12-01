package resurfacing

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
)

// Tag overlap compares by the tag key: under each joiner setting a
// profile tag written with an enabled joiner matches a stored tag with a
// space; a disabled joiner does not.
func TestTagOverlapByKey(t *testing.T) {
	obj := []storage.Tag{{Label: "machine learning"}}
	for _, c := range []struct {
		joiner string
		want   map[string]float64
	}{
		{"hyphen", map[string]float64{"machine-learning": 1, "Machine_Learning": 0, "Machine Learning": 1}},
		{"-", map[string]float64{"machine-learning": 1, "Machine_Learning": 0}},
		{"underscore", map[string]float64{"machine-learning": 0, "Machine_Learning": 1}},
		{"_", map[string]float64{"machine-learning": 0, "Machine_Learning": 1}},
		{"both", map[string]float64{"machine-learning": 1, "Machine_Learning": 1, "Machine Learning": 1}},
		{"-_", map[string]float64{"machine-learning": 1, "Machine_Learning": 1}},
	} {
		j, _ := taglabel.ParseJoiners(c.joiner)
		prev := taglabel.SetJoiners(j)
		for profile, want := range c.want {
			if got := tagOverlapFromIndex(obj, []string{profile}); got != want {
				t.Errorf("joiner %s: overlap(%q) = %v, want %v", c.joiner, profile, got, want)
			}
		}
		taglabel.SetJoiners(prev)
	}
}
