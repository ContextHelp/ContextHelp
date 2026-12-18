package cmd

import (
	"fmt"
	"strings"
	"testing"

	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel/taglabeltest"
)

// profileTagsOf is the tags of profile name in the config file at path.
func profileTagsOf(t *testing.T, path, name string) string {
	t.Helper()
	return strings.Join(loadProfiles(t, path).Profiles[name].Tags, ",")
}

// A profile tag given to create --tag, edit --tag or edit --tags is
// read by the object tag rule: leading "#" dropped, each joiner of a
// plain tag stored as a space, a prefixed tag kept, case kept, and a
// repeat under MatchKey dropped with the first spelling kept.
func TestDpkmsProfileTagRule(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"leading hash", []string{"--tag", "#papers"}, "papers"},
		{"every leading hash", []string{"--tag", "##papers"}, "papers"},
		{"joiner stored as a space", []string{"--tag", "Machine-Learning"}, "Machine Learning"},
		{"prefixed tag kept", []string{"--tag", "lang:go"}, "lang:go"},
		{"surrounding space trimmed", []string{"--tag", " client "}, "client"},
		{"repeat under MatchKey, first kept", []string{"--tag", "ML-ops", "--tag", "ml_ops", "--tag", "#ml-OPS"}, "ML ops"},
	} {
		t.Run("create "+c.name, func(t *testing.T) {
			path := profileConfig(t, "profile:\n  profiles:\n    ops: {}\n")
			if out, err := runProfile(t, path, append([]string{"profile", "create", "growth"}, c.args...)...); err != nil {
				t.Fatalf("create: %v\n%s", err, out)
			}
			if got := profileTagsOf(t, path, "growth"); got != c.want {
				t.Errorf("tags = %q; want %q", got, c.want)
			}
		})
		t.Run("edit "+c.name, func(t *testing.T) {
			path := profileConfig(t, "profile:\n  profiles:\n    ada: {}\n")
			if out, err := runProfile(t, path, append([]string{"profile", "edit", "ada"}, c.args...)...); err != nil {
				t.Fatalf("edit: %v\n%s", err, out)
			}
			if got := profileTagsOf(t, path, "ada"); got != c.want {
				t.Errorf("tags = %q; want %q", got, c.want)
			}
		})
	}
}

// edit --tag keeps a tag already there under MatchKey, spelled as the
// file has it.
func TestDpkmsProfileTagKeepsExistingSpelling(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ada:\n      tags: [Machine Learning]\n")
	if _, err := runProfile(t, path, "profile", "edit", "ada", "--tag", "machine_learning", "--tag", "x"); err != nil {
		t.Fatal(err)
	}
	if got := profileTagsOf(t, path, "ada"); got != "Machine Learning,x" {
		t.Errorf("tags = %q; want Machine Learning,x", got)
	}
}

// edit --tags reads its value as object tags read one typed value:
// commas and spaces separate, and the result is the shared table's.
func TestDpkmsProfileTagsSharedCases(t *testing.T) {
	for _, c := range taglabeltest.Cases {
		if c.Want == nil {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			path := profileConfig(t, "profile:\n  profiles:\n    ada:\n      tags: [old]\n")
			if out, err := runProfile(t, path, "profile", "edit", "ada", "--tags", c.In); err != nil {
				t.Fatalf("edit --tags %q: %v\n%s", c.In, err, out)
			}
			if got, want := profileTagsOf(t, path, "ada"), strings.Join(c.Want, ","); got != want {
				t.Errorf("--tags %q: tags = %q; want %q", c.In, got, want)
			}
		})
	}
}

// Every input the object tag rule refuses is refused (exit 2) by create
// --tag, edit --tag, edit --untag and edit --tags, with the rule's
// message, and the file is left as it was.
func TestDpkmsProfileTagRefusals(t *testing.T) {
	const body = "profile:\n  profiles:\n    ada:\n      tags: [one]\n"
	for _, c := range taglabeltest.InvalidCases {
		for _, run := range []struct {
			verb string
			args []string
		}{
			{"create --tag", []string{"profile", "create", "growth", "--tag", c.In}},
			{"edit --tag", []string{"profile", "edit", "ada", "--tag", c.In}},
			{"edit --untag", []string{"profile", "edit", "ada", "--untag", c.In}},
			{"edit --tags", []string{"profile", "edit", "ada", "--tags", c.In}},
		} {
			t.Run(run.verb+" "+c.Name, func(t *testing.T) {
				path := profileConfig(t, body)
				before := readConfig(t, path)
				_, err := runProfile(t, path, run.args...)
				oe := profileExit(t, run.verb, err, output.ExitUsage)
				for _, w := range c.Want {
					if !strings.Contains(oe.Message, w) {
						t.Errorf("%q does not say %q", oe.Message, w)
					}
				}
				if readConfig(t, path) != before {
					t.Error("a refused tag changed the file")
				}
			})
		}
	}
}

// A --tag or --untag value names exactly one tag; --tags names at least
// one unless it is "". More values than the rule allows in one request
// are refused, and so is an edit that would leave the profile holding
// more tags than that. All exit 2, file unchanged.
func TestDpkmsProfileTagCounts(t *testing.T) {
	many := func(n int, flag string) []string {
		var args []string
		for i := range n {
			args = append(args, flag, fmt.Sprintf("t%d", i))
		}
		return args
	}
	var existing []string
	for i := range taglabel.MaxTags {
		existing = append(existing, fmt.Sprintf("e%d", i))
	}
	full := "profile:\n  profiles:\n    ada:\n      tags: [" + strings.Join(existing, ", ") + "]\n"

	for _, c := range []struct {
		name string
		body string
		args []string
		says string
	}{
		{"create --tag blank", "", []string{"profile", "create", "growth", "--tag", "  "}, "names no tag"},
		{"create --tag empty", "", []string{"profile", "create", "growth", "--tag", ""}, "names no tag"},
		{"create --tag two words", "", []string{"profile", "create", "growth", "--tag", "a b"}, "names 2 tags"},
		{"create --tag comma", "", []string{"profile", "create", "growth", "--tag", "a,b"}, "names 2 tags"},
		{"edit --tag lone hash", "", []string{"profile", "edit", "ada", "--tag", "#"}, "names no tag"},
		{"edit --untag two words", "", []string{"profile", "edit", "ada", "--untag", "one two"}, "names 2 tags"},
		{"edit --tags lone hash", "", []string{"profile", "edit", "ada", "--tags", "#"}, "names no tag"},
		{"edit --tags only separators", "", []string{"profile", "edit", "ada", "--tags", " , "}, "names no tag"},
		{"create too many --tag", "", append([]string{"profile", "create", "growth"}, many(taglabel.MaxTags+1, "--tag")...), "at most 100"},
		{"edit too many --tag", "", append([]string{"profile", "edit", "ada"}, many(taglabel.MaxTags+1, "--tag")...), "at most 100"},
		{"edit too many --untag", "", append([]string{"profile", "edit", "ada"}, many(taglabel.MaxTags+1, "--untag")...), "at most 100"},
		{"edit past the cap", full, []string{"profile", "edit", "ada", "--tag", "one-more"}, "at most 100"},
	} {
		t.Run(c.name, func(t *testing.T) {
			body := c.body
			if body == "" {
				body = "profile:\n  profiles:\n    ada:\n      tags: [one]\n"
			}
			path := profileConfig(t, body)
			before := readConfig(t, path)
			_, err := runProfile(t, path, c.args...)
			oe := profileExit(t, c.name, err, output.ExitUsage)
			if !strings.Contains(oe.Message, c.says) {
				t.Errorf("%q does not say %q", oe.Message, c.says)
			}
			if readConfig(t, path) != before {
				t.Error("a refused edit changed the file")
			}
		})
	}
}

// --untag removes every tag equal to it under MatchKey, whatever the
// spelling either side, leading "#" dropped.
func TestDpkmsProfileUntagMatchKey(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ada:\n      tags: [Machine Learning, machine-learning, Two, three]\n")
	if out, err := runProfile(t, path, "profile", "edit", "ada", "--untag", "machine_LEARNING", "--untag", "#two"); err != nil {
		t.Fatalf("edit: %v\n%s", err, out)
	}
	if got := profileTagsOf(t, path, "ada"); got != "three" {
		t.Errorf("tags = %q; want three", got)
	}
}

// One tag both added and removed is refused under MatchKey too.
func TestDpkmsProfileTagAndUntagSameKey(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ada:\n      tags: [one]\n")
	before := readConfig(t, path)
	_, err := runProfile(t, path, "profile", "edit", "ada", "--tag", "Data-Set", "--untag", "data_set")
	oe := profileExit(t, "tag and untag", err, output.ExitUsage)
	if !strings.Contains(oe.Message, "both added") {
		t.Errorf("message %q", oe.Message)
	}
	if readConfig(t, path) != before {
		t.Error("a refused edit changed the file")
	}
}

// A description holding a control character (an ANSI escape, NUL, a
// tab, a C1 control) or invalid UTF-8 is refused (exit 2) by create
// and edit, naming it; the file is left as it was.
func TestDpkmsProfileDescriptionRefusals(t *testing.T) {
	for _, c := range []struct {
		name, in, says string
	}{
		{"line feed", "two\nlines", "line break"},
		{"carriage return", "two\rlines", "line break"},
		{"ANSI escape", "\x1b[31mred", "control character U+001B"},
		{"NUL", "a\x00b", "control character U+0000"},
		{"bell", "ding\x07", "control character U+0007"},
		{"tab", "a\tb", "control character U+0009"},
		{"C1 control", "x\u009by", "control character U+009B"},
		{"DEL", "x\x7fy", "control character U+007F"},
		{"invalid UTF-8", "caf\xe9", "invalid UTF-8"},
	} {
		for _, verb := range [][]string{{"profile", "create", "growth"}, {"profile", "edit", "ada"}} {
			t.Run(verb[1]+" "+c.name, func(t *testing.T) {
				path := profileConfig(t, "profile:\n  profiles:\n    ada:\n      description: Ada\n")
				before := readConfig(t, path)
				_, err := runProfile(t, path, append(verb, "--description", c.in)...)
				oe := profileExit(t, verb[1]+" --description", err, output.ExitUsage)
				if !strings.Contains(oe.Message, c.says) {
					t.Errorf("%q does not say %q", oe.Message, c.says)
				}
				if readConfig(t, path) != before {
					t.Error("a refused description changed the file")
				}
			})
		}
	}
}
