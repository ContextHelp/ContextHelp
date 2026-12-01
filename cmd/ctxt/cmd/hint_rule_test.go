package cmd

import (
	"slices"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel/taglabeltest"
)

// --hint on analyze, the bare root and capture sends the tags the shared
// rule resolves, and the server re-applying the rule to them changes
// nothing (the rule is idempotent).
func TestHintFlagFollowsSharedRule(t *testing.T) {
	for _, tc := range taglabeltest.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			for _, cmdArgs := range [][]string{{"analyze", "some note"}, {"some note"}} {
				rec := newAnalyzeRecorder(t)
				args := append(append([]string{}, cmdArgs...), "--hint", tc.In, "--server", rec.srv.URL)
				if _, err := executeCommand(args...); err != nil {
					t.Fatalf("%v: %v", cmdArgs, err)
				}
				if got := strs(rec.bodies[0]["hints"]); !slices.Equal(got, tc.Want) || !slices.Equal(taglabel.Parse(got), tc.Want) {
					t.Errorf("%v --hint %q sent %q, want %q", cmdArgs, tc.In, got, tc.Want)
				}
			}
			var recs []captureRecord
			srv := startMockCaptureDPKMS(t, &recs)
			_, err := executeCommand("capture", "some note", "--hint", tc.In, "--server", srv.URL)
			srv.Close()
			if err != nil {
				t.Fatalf("capture: %v", err)
			}
			if got := strs(recs[0].Body["hints"]); !slices.Equal(got, tc.Want) || !slices.Equal(taglabel.Parse(got), tc.Want) {
				t.Errorf("capture --hint %q sent %q, want %q", tc.In, got, tc.Want)
			}
		})
	}
}

// edit --tags stores the tags the shared rule resolves; a label that
// matches a stored tag except for case keeps the stored one.
func TestEditTagsFollowSharedRule(t *testing.T) {
	for _, tc := range taglabeltest.Cases {
		if tc.Want == nil {
			continue
		}
		t.Run(tc.Name, func(t *testing.T) {
			db := setupTestDB(t)
			seedEditObject(t, db)
			if _, err := db.exec("edit", "obj_123", "--tags", tc.In); err != nil {
				t.Fatalf("edit: %v", err)
			}
			var got []string
			for _, tg := range storedObj(t, db, "obj_123").Tags {
				got = append(got, tg.Label)
			}
			if !slices.Equal(got, tc.Want) {
				t.Errorf("edit --tags %q stored %q, want %q", tc.In, got, tc.Want)
			}
		})
	}
	db := setupTestDB(t)
	seedEditObject(t, db)
	if _, err := db.exec("edit", "obj_123", "--tags", "OLD new"); err != nil {
		t.Fatalf("edit: %v", err)
	}
	tags := storedObj(t, db, "obj_123").Tags
	if len(tags) != 2 || tags[0].Label != "old" || tags[0].Source != "auto" || tags[1].Label != "new" {
		t.Errorf("tags = %+v, want stored old (auto) kept, then new", tags)
	}
}
