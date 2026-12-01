package jobs

import (
	"slices"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/taglabel/taglabeltest"
)

// A job's user hints (the pipeline path of the REST hints array) resolve
// by the shared rule.
func TestParseUserHintsFollowsSharedRule(t *testing.T) {
	for _, tc := range taglabeltest.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			var got []string
			for _, tag := range parseUserHints([]string{tc.In}) {
				if tag.Source != "user" {
					t.Errorf("tag %q source %q, want user", tag.Label, tag.Source)
				}
				got = append(got, tag.Label)
			}
			if !slices.Equal(got, tc.Want) {
				t.Errorf("parseUserHints([%q]) = %q, want %q", tc.In, got, tc.Want)
			}
		})
	}
}
