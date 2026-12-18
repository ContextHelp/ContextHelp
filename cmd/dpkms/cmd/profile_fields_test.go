package cmd

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// loadProfiles reads the profile section of the config file at path.
func loadProfiles(t *testing.T, path string) config.ProfileConfig {
	t.Helper()
	c, err := config.LoadWithOverrides("dpkms", path, nil, nil)
	if err != nil {
		t.Fatalf("load %s: %v", path, err)
	}
	return c.Profile
}

// profileExit checks err is a kit error with exit code code.
func profileExit(t *testing.T, what string, err error, code int) *output.Error {
	t.Helper()
	var oe *output.Error
	if !errors.As(err, &oe) || oe.ExitCode != code {
		t.Fatalf("%s: err = %v; want exit %d", what, err, code)
	}
	return oe
}

// create writes the description, tags and default it is given, in one
// edit; without them it keeps the placeholder description.
func TestDpkmsProfileCreateFlags(t *testing.T) {
	path := profileConfig(t, "profile:\n  default: ops\n  profiles:\n    ops:\n      description: Ops\n")

	out, err := runProfile(t, path, "profile", "create", "growth",
		"--description", "Growth team", "--tag", "growth", "--tag", " client ", "--tag", "growth", "--default")
	if err != nil {
		t.Fatalf("create: %v\n%s", err, out)
	}
	pc := loadProfiles(t, path)
	g := pc.Profiles["growth"]
	if g.Description != "Growth team" || strings.Join(g.Tags, ",") != "growth,client" {
		t.Errorf("growth = %+v; want the description and the tags, trimmed, without repeats", g)
	}
	if pc.EffectiveDefault() != "growth" {
		t.Errorf("default = %q; want growth", pc.EffectiveDefault())
	}
	if pc.Profiles["ops"].Description != "Ops" {
		t.Errorf("ops changed: %+v", pc.Profiles["ops"])
	}

	if _, err := runProfile(t, path, "profile", "create", "plain"); err != nil {
		t.Fatal(err)
	}
	pc = loadProfiles(t, path)
	if p := pc.Profiles["plain"]; p.Description != "Profile for plain" || len(p.Tags) != 0 {
		t.Errorf("plain = %+v; want the placeholder description and no tags", p)
	}
	if pc.EffectiveDefault() != "growth" {
		t.Errorf("a create without --default moved the default to %q", pc.EffectiveDefault())
	}
}

// A blank tag is refused (exit 2) and nothing is written.
func TestDpkmsProfileCreateBlankTag(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ops: {}\n")
	before := readConfig(t, path)
	_, err := runProfile(t, path, "profile", "create", "growth", "--tag", "  ")
	oe := profileExit(t, "create --tag blank", err, output.ExitUsage)
	if !strings.Contains(oe.Message, "tag") {
		t.Errorf("message %q does not name the tag", oe.Message)
	}
	if readConfig(t, path) != before {
		t.Error("a refused create changed the file")
	}
}

// Each edit flag changes its field and nothing else.
func TestDpkmsProfileEditFlags(t *testing.T) {
	const body = "# keep\nprofile:\n  profiles:\n    ops:\n      description: Ops\n    ada:\n      description: Ada\n      tags: [one, two]\n      mention_namespaces: [team]\n"
	for _, c := range []struct {
		name  string
		args  []string
		check func(t *testing.T, pc config.ProfileConfig)
	}{
		{"description", []string{"--description", "Ada — eng"}, func(t *testing.T, pc config.ProfileConfig) {
			if pc.Profiles["ada"].Description != "Ada — eng" {
				t.Errorf("description = %q", pc.Profiles["ada"].Description)
			}
		}},
		{"tag", []string{"--tag", "three", "--tag", "one"}, func(t *testing.T, pc config.ProfileConfig) {
			if got := strings.Join(pc.Profiles["ada"].Tags, ","); got != "one,two,three" {
				t.Errorf("tags = %s; want one,two,three", got)
			}
		}},
		{"untag", []string{"--untag", "one"}, func(t *testing.T, pc config.ProfileConfig) {
			if got := strings.Join(pc.Profiles["ada"].Tags, ","); got != "two" {
				t.Errorf("tags = %s; want two", got)
			}
		}},
		{"tag and untag", []string{"--tag", "three", "--untag", "two"}, func(t *testing.T, pc config.ProfileConfig) {
			if got := strings.Join(pc.Profiles["ada"].Tags, ","); got != "one,three" {
				t.Errorf("tags = %s; want one,three", got)
			}
		}},
		{"tags", []string{"--tags", "x,y"}, func(t *testing.T, pc config.ProfileConfig) {
			if got := strings.Join(pc.Profiles["ada"].Tags, ","); got != "x,y" {
				t.Errorf("tags = %s; want x,y", got)
			}
		}},
		{"tags empty", []string{"--tags", ""}, func(t *testing.T, pc config.ProfileConfig) {
			if len(pc.Profiles["ada"].Tags) != 0 {
				t.Errorf("tags = %v; want none", pc.Profiles["ada"].Tags)
			}
		}},
		{"default", []string{"--default"}, func(t *testing.T, pc config.ProfileConfig) {
			if pc.EffectiveDefault() != "ada" {
				t.Errorf("default = %q; want ada", pc.EffectiveDefault())
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := profileConfig(t, body)
			out, err := runProfile(t, path, append([]string{"profile", "edit", "ada"}, c.args...)...)
			if err != nil {
				t.Fatalf("edit: %v\n%s", err, out)
			}
			if !strings.Contains(out, "Updated profile: ada") || !strings.Contains(out, restartLine) {
				t.Errorf("output = %q", out)
			}
			pc := loadProfiles(t, path)
			c.check(t, pc)
			if pc.Profiles["ops"].Description != "Ops" || strings.Join(pc.Profiles["ada"].MentionNamespaces, ",") != "team" {
				t.Errorf("an edit touched another field or profile: %+v", pc.Profiles)
			}
			if !strings.HasPrefix(readConfig(t, path), "# keep\n") {
				t.Error("the file's comment is gone")
			}
		})
	}
}

// --default=false stops the profile being the default and leaves the
// instance no default; on a profile that is not the default it changes
// nothing.
func TestDpkmsProfileEditUnsetDefault(t *testing.T) {
	path := profileConfig(t, "profile:\n  default: ops\n  profiles:\n    ops: {}\n    ada: {}\n")
	if _, err := runProfile(t, path, "profile", "edit", "ada", "--default=false"); err != nil {
		t.Fatal(err)
	}
	if d := loadProfiles(t, path).EffectiveDefault(); d != "ops" {
		t.Errorf("default = %q; want ops kept", d)
	}
	if _, err := runProfile(t, path, "profile", "edit", "ops", "--default=false"); err != nil {
		t.Fatal(err)
	}
	if d := loadProfiles(t, path).EffectiveDefault(); d != "" {
		t.Errorf("default = %q; want none", d)
	}
}

// edit refuses, writing nothing: no change asked (exit 2), --tags with
// --tag or --untag (exit 2), a --tag naming no tag or two (exit 2), one
// tag both added and removed (exit 2), a description holding a line
// break (exit 2), a bad name (exit 2) and a missing profile (exit 3).
// The tag rule's own refusals are in profile_tags_test.go.
func TestDpkmsProfileEditRefusals(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ada:\n      tags: [one]\n")
	before := readConfig(t, path)
	for _, c := range []struct {
		args []string
		exit int
		says string
	}{
		{[]string{"ada"}, output.ExitUsage, "nothing to change"},
		{[]string{"ada", "--tags", "x", "--tag", "y"}, output.ExitUsage, "tags"},
		{[]string{"ada", "--tags", "x", "--untag", "one"}, output.ExitUsage, "tags"},
		{[]string{"ada", "--tag", " "}, output.ExitUsage, "names no tag"},
		{[]string{"ada", "--tag", ""}, output.ExitUsage, "names no tag"},
		{[]string{"ada", "--tag", "x", "--untag", "x"}, output.ExitUsage, `"x"`},
		{[]string{"ada", "--tag", "a,b"}, output.ExitUsage, "names 2 tags"},
		{[]string{"ada", "--untag", "a,b"}, output.ExitUsage, "names 2 tags"},
		{[]string{"ada", "--description", "two\nlines"}, output.ExitUsage, "line break"},
		{[]string{"ada", "--description", "two\rlines"}, output.ExitUsage, "line break"},
		{[]string{"Ada", "--description", "x"}, output.ExitUsage, config.ProfileNameRule},
		{[]string{"acme::x", "--description", "x"}, output.ExitUsage, "more than one ':'"},
		{[]string{"absent", "--description", "x"}, output.ExitNotFound, "profile not found: absent"},
	} {
		_, err := runProfile(t, path, append([]string{"profile", "edit"}, c.args...)...)
		var oe *output.Error
		if !errors.As(err, &oe) || oe.ExitCode != c.exit {
			t.Errorf("edit %v: err = %v; want exit %d", c.args, err, c.exit)
			continue
		}
		if !strings.Contains(err.Error(), c.says) {
			t.Errorf("edit %v: %q does not say %q", c.args, err.Error(), c.says)
		}
	}
	if readConfig(t, path) != before {
		t.Fatal("a refused edit changed the file")
	}
}

// The name is fixed once created: edit has no rename flag. create and
// edit state the server's name rule in their help.
func TestDpkmsProfileNameFixedAndStated(t *testing.T) {
	for _, f := range []string{"name", "rename"} {
		if dpkmsProfileEditCmd.Flags().Lookup(f) != nil {
			t.Errorf("edit has a --%s flag; a profile's name is fixed after create", f)
		}
	}
	for _, c := range []string{dpkmsProfileCreateCmd.Long, dpkmsProfileEditCmd.Long} {
		if !strings.Contains(c, config.ProfileNameRule) {
			t.Errorf("help does not state the name rule:\n%s", c)
		}
	}
}

// edit --format json names the profile and the fields it changed.
func TestDpkmsProfileEditJSON(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ada: {}\n")
	out, err := runProfile(t, path, "--format", "json", "profile", "edit", "ada", "--description", "Ada", "--tag", "x")
	if err != nil {
		t.Fatalf("edit: %v\n%s", err, out)
	}
	var got struct {
		Name    string   `json:"name"`
		Updated []string `json:"updated"`
		Applies string   `json:"applies"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &got); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	if got.Name != "ada" || strings.Join(got.Updated, ",") != "description,tags" || got.Applies != "next_start" {
		t.Errorf("json = %+v", got)
	}
}

// list reads the instance config: each profile, its description and
// tags, which one is the default, and "No default" when there is none,
// as after rm of the default with two profiles left (rm leaves none).
func TestDpkmsProfileList(t *testing.T) {
	path := profileConfig(t, "profile:\n  default: ops\n  profiles:\n    ops:\n      description: Ops\n      tags: [infra]\n    ada: {}\n    bob: {}\n")

	out, err := runProfile(t, path, "profile", "list")
	if err != nil {
		t.Fatalf("list: %v\n%s", err, out)
	}
	for _, want := range []string{"Instance default: ops", "* ops - Ops [infra]", "  ada", "  bob"} {
		if !strings.Contains(out, want) {
			t.Errorf("list lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "No default") {
		t.Errorf("list says no default while ops is:\n%s", out)
	}

	if _, err := runProfile(t, path, "profile", "rm", "ops"); err != nil {
		t.Fatal(err)
	}
	out, err = runProfile(t, path, "profile", "list")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "No default") || strings.Contains(out, "* ") {
		t.Errorf("list after rm of the default:\n%s", out)
	}

	out, err = runProfile(t, path, "--format", "json", "profile", "list")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Default  string `json:"default"`
		Profiles []struct {
			Name    string `json:"name"`
			Default bool   `json:"default"`
		} `json:"profiles"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &got); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	if got.Default != "" || len(got.Profiles) != 2 || got.Profiles[0].Name != "ada" || got.Profiles[1].Name != "bob" {
		t.Errorf("json = %+v", got)
	}
}

// --default=false on a profile that is not the default changes nothing:
// it reports no updated field, writes nothing, asks no instance to
// reload and says so ("applies": "unchanged").
func TestDpkmsProfileEditNoChange(t *testing.T) {
	path := profileConfig(t, "profile:\n  default: ops\n  profiles:\n    ops: {}\n    ada:\n      description: Ada\n")
	before := readConfig(t, path)

	out, err := runProfile(t, path, "--format", "json", "profile", "edit", "ada", "--default=false", "--description", "Ada")
	if err != nil {
		t.Fatalf("edit: %v\n%s", err, out)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &got); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	if u, ok := got["updated"].([]any); !ok || len(u) != 0 {
		t.Errorf("updated = %v; want []", got["updated"])
	}
	if got["applies"] != "unchanged" {
		t.Errorf("applies = %v; want unchanged", got["applies"])
	}
	if readConfig(t, path) != before {
		t.Error("a no-op edit changed the file")
	}

	out, err = runProfile(t, path, "profile", "edit", "ada", "--default=false")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "No change to profile: ada") || strings.Contains(out, restartLine) {
		t.Errorf("output = %q", out)
	}
}

// With a single profile, --default=false leaves it the default (the
// only profile is the default), and the help says so.
func TestDpkmsProfileEditUnsetSingleDefault(t *testing.T) {
	if !strings.Contains(strings.Join(strings.Fields(dpkmsProfileEditCmd.Long), " "), "with a single profile, it stays the default") {
		t.Errorf("edit help does not say a single profile stays the default:\n%s", dpkmsProfileEditCmd.Long)
	}
	path := profileConfig(t, "profile:\n  default: ops\n  profiles:\n    ops: {}\n")
	if _, err := runProfile(t, path, "profile", "edit", "ops", "--default=false"); err != nil {
		t.Fatal(err)
	}
	out, err := runProfile(t, path, "profile", "list")
	if err != nil || !strings.Contains(out, "* ops") {
		t.Errorf("list: %v\n%s", err, out)
	}
}

// create refuses (exit 2) a --tag naming two tags or none and a
// description holding a newline, writing nothing.
func TestDpkmsProfileCreateRefusals(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ops: {}\n")
	before := readConfig(t, path)
	for _, c := range []struct {
		args []string
		says string
	}{
		{[]string{"--tag", "a,b"}, "names 2 tags"},
		{[]string{"--tag", ""}, "names no tag"},
		{[]string{"--description", "two\nlines"}, "line break"},
	} {
		_, err := runProfile(t, path, append([]string{"profile", "create", "growth"}, c.args...)...)
		oe := profileExit(t, "create "+strings.Join(c.args, " "), err, output.ExitUsage)
		if !strings.Contains(oe.Message, c.says) {
			t.Errorf("create %v: %q does not say %q", c.args, oe.Message, c.says)
		}
	}
	if readConfig(t, path) != before {
		t.Fatal("a refused create changed the file")
	}
}

// --untag of a tag the profile does not hold changes nothing: exit 0,
// no updated field, the file as it was, "applies": "unchanged". Beside
// another change, only that change is made. The help says so.
func TestDpkmsProfileUntagAbsent(t *testing.T) {
	if !strings.Contains(strings.Join(strings.Fields(dpkmsProfileEditCmd.Long), " "), "one not there changes nothing") {
		t.Errorf("edit help does not say --untag of an absent tag changes nothing:\n%s", dpkmsProfileEditCmd.Long)
	}
	path := profileConfig(t, "profile:\n  profiles:\n    ada:\n      tags: [one]\n")
	before := readConfig(t, path)

	out, err := runProfile(t, path, "--format", "json", "profile", "edit", "ada", "--untag", "two")
	if err != nil {
		t.Fatalf("edit --untag two: %v\n%s", err, out)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &got); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	if u, ok := got["updated"].([]any); !ok || len(u) != 0 || got["applies"] != "unchanged" {
		t.Errorf("json = %v; want no updated field and applies unchanged", got)
	}
	if readConfig(t, path) != before {
		t.Error("--untag of an absent tag changed the file")
	}

	out, err = runProfile(t, path, "profile", "edit", "ada", "--untag", "two")
	if err != nil || !strings.Contains(out, "No change to profile: ada") {
		t.Errorf("edit --untag two: %v\n%s", err, out)
	}

	if _, err := runProfile(t, path, "profile", "edit", "ada", "--untag", "two", "--tag", "three"); err != nil {
		t.Fatal(err)
	}
	if got := profileTagsOf(t, path, "ada"); got != "one,three" {
		t.Errorf("tags = %q; want one,three", got)
	}
}
