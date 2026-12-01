package sharing

import (
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
)

func withTagJoiners(t *testing.T, v string) {
	t.Helper()
	j, err := taglabel.ParseJoiners(v)
	if err != nil {
		t.Fatal(err)
	}
	prev := taglabel.SetJoiners(j)
	t.Cleanup(func() { taglabel.SetJoiners(prev) })
}

func tagged(labels ...string) *storage.KnowledgeObject {
	obj := &storage.KnowledgeObject{}
	for _, l := range labels {
		obj.Tags = append(obj.Tags, storage.Tag{Label: l})
	}
	return obj
}

// A rule's tag matches an object's tag by the shared tag rule: case
// aside, an enabled joiner equal to a space, the rule's own tag read as a
// typed tag (leading # dropped).
func TestClassRuleTagMatchesSharedRule(t *testing.T) {
	cases := []struct {
		joiner, rule, stored string
		want                 bool
	}{
		{"both", "confidential", "Confidential", true},
		{"both", "CONFIDENTIAL", "confidential", true},
		{"both", "#Confidential", "confidential", true},
		{"both", "##confidential", "Confidential", true},
		{"both", "Écriture", "écriture", true},
		{"both", "client-data", "client data", true},
		{"both", "Client_Data", "Client-Data", true},
		{"both", "client_data", "client-data", true},
		{"hyphen", "client-data", "client data", true},
		{"hyphen", "client_data", "client data", false},
		{"-", "CLIENT-DATA", "client data", true},
		{"underscore", "client_data", "Client Data", true},
		{"underscore", "client-data", "client data", false},
		{"_", "Client_Data", "client data", true},
		{"-_", "client_data", "client-data", true},
		{"both", "confidential", "confidentiality", false},
		{"both", "confidential", "", false},
	}
	for _, c := range cases {
		t.Run(c.joiner+"/"+c.rule+"/"+c.stored, func(t *testing.T) {
			withTagJoiners(t, c.joiner)
			r := ClassRule{Class: "confidential", Tag: c.rule}
			if got := r.Matches(tagged("other", c.stored)); got != c.want {
				t.Errorf("rule tag %q on stored %q under %s: %v, want %v", c.rule, c.stored, c.joiner, got, c.want)
			}
		})
	}
}

// A rule tag that names no tag, or more than one, is a configuration
// error naming the problem.
func TestClassRuleTagValidate(t *testing.T) {
	for in, want := range map[string]string{
		"#":            "names no tag",
		"+":            "names no tag",
		"a b":          "names 2 tags",
		"a,b":          "names 2 tags",
		"bad\x00tag":   "control character",
		"ok-tag":       "",
		"#Client-Data": "",
	} {
		err := ClassRule{Class: "confidential", Tag: in}.Validate()
		if want == "" {
			if err != nil {
				t.Errorf("Validate(tag %q) = %v, want nil", in, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Validate(tag %q) = %v, want one naming %q", in, err, want)
		}
	}
}
