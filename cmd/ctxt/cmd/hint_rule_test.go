package cmd

import (
	"slices"
	"strings"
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
				if got := strs(rec.bodies[0]["hints"]); !slices.Equal(got, tc.Want) || !slices.Equal(reparsed(got), tc.Want) {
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
			if got := strs(recs[0].Body["hints"]); !slices.Equal(got, tc.Want) || !slices.Equal(reparsed(got), tc.Want) {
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

func reparsed(sent []string) []string {
	tags, _ := taglabel.Parse(sent)
	return tags
}

// A refused tag fails --hint and edit --tags before anything is sent or
// stored, with the rule's message.
func TestTagFlagsRefuseInvalid(t *testing.T) {
	for _, tc := range taglabeltest.InvalidCases {
		t.Run(tc.Name, func(t *testing.T) {
			rec := newAnalyzeRecorder(t)
			_, err := executeCommand("analyze", "some note", "--hint", tc.In, "--server", rec.srv.URL)
			if err == nil || !strings.Contains(err.Error(), tc.Want[0]) {
				t.Errorf("analyze --hint: err %v, want one naming %q", err, tc.Want[0])
			}
			if len(rec.bodies) != 0 {
				t.Errorf("analyze --hint sent %d requests, want none", len(rec.bodies))
			}
			var recs []captureRecord
			srv := startMockCaptureDPKMS(t, &recs)
			_, err = executeCommand("capture", "some note", "--hint", tc.In, "--server", srv.URL)
			srv.Close()
			if err == nil || len(recs) != 0 {
				t.Errorf("capture --hint: err %v, %d requests; want an error and none", err, len(recs))
			}
			db := setupTestDB(t)
			seedEditObject(t, db)
			if _, err := db.exec("edit", "obj_123", "--tags", tc.In); err == nil || !strings.Contains(err.Error(), tc.Want[0]) {
				t.Errorf("edit --tags: err %v, want one naming %q", err, tc.Want[0])
			}
			if got := storedObj(t, db, "obj_123").Tags; len(got) != 1 || got[0].Label != "old" {
				t.Errorf("edit --tags changed stored tags to %+v", got)
			}
		})
	}
}

// Input that names no tag ("#", "+") is refused, never read as "clear
// every tag".
func TestEditTagsNamingNoTagIsRefused(t *testing.T) {
	for _, in := range []string{"#", "+", " , ", "# + &"} {
		db := setupTestDB(t)
		seedEditObject(t, db)
		_, err := db.exec("edit", "obj_123", "--tags", in)
		if err == nil || !strings.Contains(err.Error(), "names no tag") {
			t.Errorf("edit --tags %q: err %v, want \"names no tag\"", in, err)
		}
		if got := storedObj(t, db, "obj_123").Tags; len(got) != 1 || got[0].Label != "old" {
			t.Errorf("edit --tags %q cleared tags: %+v", in, got)
		}
	}
}

// The CLI sends each tag in typed form, so the server's rule over what it
// sends stores the same tags: a plain multi-word tag goes out with the
// first joiner (the hyphen under the default, both), a prefixed tag as
// written.
func TestHintFlagSendsTypedForm(t *testing.T) {
	rec := newAnalyzeRecorder(t)
	if _, err := executeCommand("analyze", "some note", "--hint", "Machine_Learning star-list:dev_tools #lang:go", "--server", rec.srv.URL); err != nil {
		t.Fatal(err)
	}
	sent := strs(rec.bodies[0]["hints"])
	if want := []string{"Machine-Learning", "star-list:dev_tools", "lang:go"}; !slices.Equal(sent, want) {
		t.Errorf("sent %q, want %q", sent, want)
	}
	if got := reparsed(sent); !slices.Equal(got, []string{"Machine Learning", "star-list:dev_tools", "lang:go"}) {
		t.Errorf("server rule over sent = %q", got)
	}
}
