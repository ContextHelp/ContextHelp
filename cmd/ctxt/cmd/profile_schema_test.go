package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
)

// schema show prints the schema the instance defines for the profile.
func TestSchemaShowReadsInstance(t *testing.T) {
	db := profilesDB(t)
	out, err := db.exec("profile", "schema", "show", "work")
	if err != nil {
		t.Fatalf("schema show: %v\n%s", err, out)
	}
	for _, want := range []string{`Schema for profile "work" (version 2)`, "- decision", "- risk", "- security", "(?i)deploy -> task"} {
		if !strings.Contains(out, want) {
			t.Errorf("schema show lacks %q:\n%s", want, out)
		}
	}

	out, err = db.exec("profile", "schema", "show", "work", "--format", "json")
	if err != nil {
		t.Fatalf("schema show json: %v\n%s", err, out)
	}
	var got struct {
		Profile string               `json:"profile"`
		Schema  config.ProfileSchema `json:"schema"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	want := instanceProfilesFixture().Profiles["work"].Schema
	if got.Profile != "work" || got.Schema.Version != want.Version || len(got.Schema.EntityTypes) != 2 ||
		len(got.Schema.ClassificationRules) != 1 {
		t.Errorf("schema show json = %+v", got)
	}
}

// An unset schema prints the empty-schema lines.
func TestSchemaShowEmpty(t *testing.T) {
	db := profilesDB(t)
	out, err := db.exec("profile", "schema", "show", "home")
	if err != nil {
		t.Fatalf("schema show: %v\n%s", err, out)
	}
	for _, want := range []string{"version 0", "(none — uses global defaults)", "(none — unconstrained)", "(none)"} {
		if !strings.Contains(out, want) {
			t.Errorf("schema show lacks %q:\n%s", want, out)
		}
	}
}

func TestSchemaShowNotFound(t *testing.T) {
	db := profilesDB(t)
	_, err := db.exec("profile", "schema", "show", "absent")
	assertExit(t, "schema show of an absent profile", err, output.ExitNotFound)
}

func TestSchemaHelp(t *testing.T) {
	out, err := executeCommand("profile", "schema", "--help")
	if err != nil {
		t.Fatalf("schema --help: %v", err)
	}
	for _, want := range []string{"show", "evolve", "dpkms profile schema"} {
		if !strings.Contains(out, want) {
			t.Errorf("schema help lacks %q:\n%s", want, out)
		}
	}
}

// With an instance that defines no profiles, schema show is NOT_FOUND
// rather than an empty schema: ctxt has no local copy to fall back on.
func TestSchemaShowNoLocalFallback(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	_, err := db.exec("profile", "schema", "show", "work")
	assertExit(t, "schema show on an instance without profiles", err, output.ExitNotFound)
}
