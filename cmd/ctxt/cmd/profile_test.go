package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
)

// instanceProfilesFixture is the instance's profile section: work sets
// every field and is the instance default, home sets none.
func instanceProfilesFixture() config.ProfileConfig {
	return config.ProfileConfig{
		Default: "work",
		Profiles: map[string]config.FocusProfile{
			"work": {
				Description:       "Day job",
				Tags:              []string{"job", "team"},
				MentionNamespaces: []string{"person", "org"},
				RerankBoosts:      map[string]float64{"decision": 1.5},
				SearchStrategy: config.ProfileSearchStrategy{
					Mode:          "fts",
					RRF:           config.RRFConfig{K: 7, FTSWeight: 0.3, VectorWeight: 0.9},
					CandidatePool: config.CandidatePoolConfig{FTS: 11, Vector: 13},
					MinScore:      0.25,
				},
				Schema: config.ProfileSchema{
					Version:             2,
					EntityTypes:         []string{"decision", "risk"},
					TopicVocabulary:     []string{"security"},
					ClassificationRules: []config.ClassificationRule{{Pattern: "(?i)deploy", Type: "task"}},
				},
			},
			"home": {},
		},
	}
}

// profilesDB is a protected instance holding instanceProfilesFixture; the
// client authenticates as the owner.
func profilesDB(t *testing.T) *testDB {
	t.Helper()
	return setupTestDB(t, dpkmstest.WithKeys(), dpkmstest.WithProfiles(instanceProfilesFixture()))
}

// servedProfiles is GET /api/v1/profiles as role, straight from the
// instance: status and body.
func servedProfiles(t *testing.T, db *testDB, role string) (int, []byte) {
	t.Helper()
	resp := db.Server.Request(t, http.MethodGet, "/api/v1/profiles", role, nil)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, body
}

// canonicalProfileJSON re-encodes raw with sorted keys and two-space indent,
// the eva fixture form.
func canonicalProfileJSON(t *testing.T, raw []byte) []byte {
	t.Helper()
	var v any
	if err := json.Unmarshal(bytes.TrimSpace(raw), &v); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, raw)
	}
	out, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(out, '\n')
}

func TestProfileListReadsInstance(t *testing.T) {
	db := profilesDB(t)
	out, err := db.exec("profile", "list")
	if err != nil {
		t.Fatalf("profile list: %v\n%s", err, out)
	}
	for _, want := range []string{"Instance default: work", "This client's default: (none)", "* work - Day job", "  home", "dpkms profile create|rm"} {
		if !strings.Contains(out, want) {
			t.Errorf("profile list lacks %q:\n%s", want, out)
		}
	}
}

// `ctxt profile list --format json` prints exactly the served body
// for the owner; the restricted principal is refused by both (exit 5,
// 403). The CLI's document is the eva profiles-cli-owner fixture, so
// make eva checks it against the profiles contract.
func TestProfileListRESTParity(t *testing.T) {
	db := profilesDB(t)

	out, err := db.exec("profile", "list", "--format", "json")
	if err != nil {
		t.Fatalf("profile list: %v\n%s", err, out)
	}
	code, served := servedProfiles(t, db, dpkmstest.RoleAdmin)
	if code != http.StatusOK {
		t.Fatalf("GET /profiles as owner: %d %s", code, served)
	}
	cli := canonicalProfileJSON(t, []byte(out))
	if !bytes.Equal(cli, canonicalProfileJSON(t, served)) {
		t.Errorf("CLI and REST differ\n--- cli ---\n%s\n--- rest ---\n%s", cli, canonicalProfileJSON(t, served))
	}
	checkEvaFixture(t, "profiles-cli-owner.json", cli)

	db.useRole(t, dpkmstest.RoleReader)
	_, err = db.exec("profile", "list", "--format", "json")
	assertExit(t, "profile list as a restricted principal", err, output.ExitUnauthorized)
	if code, body := servedProfiles(t, db, dpkmstest.RoleReader); code != http.StatusForbidden {
		t.Errorf("GET /profiles as reader: %d %s; want 403", code, body)
	}
}

// checkEvaFixture writes got as the named eva fixture under
// EVA_RECORD=1, else asserts the committed one equals it.
func checkEvaFixture(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("..", "..", "..", "test", "integration", "testdata", "eva-fixtures", name)
	if os.Getenv("EVA_RECORD") == "1" {
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing fixture %s; record with EVA_RECORD=1: %v", name, err)
	}
	if !bytes.Equal(want, got) {
		t.Errorf("%s is stale; re-record with EVA_RECORD=1\n--- want ---\n%s\n--- got ---\n%s", name, want, got)
	}
}

func TestProfileViewReadsInstance(t *testing.T) {
	db := profilesDB(t)
	writeClientDefault(t, db, "work")

	out, err := db.exec("profile", "view", "work")
	if err != nil {
		t.Fatalf("profile view: %v\n%s", err, out)
	}
	for _, want := range []string{"Profile: work", "(instance default)", "(this client's default)", "Description: Day job",
		"Mention Namespaces: [person org]", "decision: 1.50", "rrf: k=7", "Schema: version 2"} {
		if !strings.Contains(out, want) {
			t.Errorf("profile view lacks %q:\n%s", want, out)
		}
	}

	// --format json is the served row for that slug.
	out, err = db.exec("profile", "view", "work", "--format", "json")
	if err != nil {
		t.Fatalf("profile view json: %v\n%s", err, out)
	}
	_, served := servedProfiles(t, db, dpkmstest.RoleAdmin)
	var rows []json.RawMessage
	if err := json.Unmarshal(served, &rows); err != nil {
		t.Fatal(err)
	}
	if got, want := canonicalProfileJSON(t, []byte(out)), canonicalProfileJSON(t, rows[1]); !bytes.Equal(got, want) {
		t.Errorf("view json differs from the served row\n--- cli ---\n%s\n--- rest ---\n%s", got, want)
	}

	_, err = db.exec("profile", "view", "absent")
	assertExit(t, "profile view of an absent profile", err, output.ExitNotFound)
}

func TestProfileViewNoNameError(t *testing.T) {
	db := profilesDB(t)
	if _, err := db.exec("profile", "view"); err == nil {
		t.Error("profile view without name should fail")
	}
}

// Every command that needs a definition exits 5 for a principal other
// than the owner: GET /profiles is owner-only.
func TestProfileCommandsNonOwnerExit5(t *testing.T) {
	db := profilesDB(t)
	db.useRole(t, dpkmstest.RoleReader)
	for _, args := range [][]string{
		{"profile", "list"},
		{"profile", "view", "work"},
		{"profile", "set", "work"},
		{"profile", "schema", "show", "work"},
		{"profile", "schema", "evolve", "work"},
		{"find", "deploy", "--profile", "work"},
	} {
		_, err := db.exec(args...)
		assertExit(t, strings.Join(args, " ")+" as a restricted principal", err, output.ExitUnauthorized)
	}
}

// writeClientDefault sets profile.default in the client's --config file.
func writeClientDefault(t *testing.T, db *testDB, name string) {
	t.Helper()
	appendConfig(t, db, "profile:\n  default: "+name+"\n")
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// set checks the name against the instance and writes only
// profile.default to ctxt's config.
func TestProfileSetChecksInstance(t *testing.T) {
	db := profilesDB(t)
	before := readFile(t, db.ConfigPath)

	_, err := db.exec("profile", "set", "absent")
	assertExit(t, "profile set of an absent profile", err, output.ExitNotFound)
	if readFile(t, db.ConfigPath) != before {
		t.Fatal("a refused set changed ctxt's config")
	}

	out, err := db.exec("profile", "set", "home")
	if err != nil {
		t.Fatalf("profile set: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Set default profile to: home") {
		t.Errorf("output = %q", out)
	}
	if got, want := readFile(t, db.ConfigPath), before+"profile:\n  default: home\n"; got != want {
		t.Errorf("config after set:\n%s\nwant:\n%s", got, want)
	}

	out, err = db.exec("profile", "list")
	if err != nil || !strings.Contains(out, "This client's default: home") || !strings.Contains(out, "Instance default: work") {
		t.Errorf("list after set: %v\n%s", err, out)
	}
}

// unset compares against ctxt's own pointer only: it works with no
// instance to ask.
func TestProfileUnsetComparesOwnPointer(t *testing.T) {
	db := setupTestDB(t, dpkmstest.Unreachable())
	writeClientDefault(t, db, "work")

	_, err := db.exec("profile", "unset", "home")
	if err == nil || !strings.Contains(err.Error(), "the default is work") {
		t.Fatalf("unset of another name: %v", err)
	}
	out, err := db.exec("profile", "unset", "work")
	if err != nil {
		t.Fatalf("profile unset: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Cleared default profile") || !strings.Contains(readFile(t, db.ConfigPath), "default: \"\"") {
		t.Errorf("unset: %q\n%s", out, readFile(t, db.ConfigPath))
	}
}

// The verbs that used to write a definition write nothing, exit 2, and
// answer one line naming the dpkms command.
func TestProfileWriteVerbsPointAtDpkms(t *testing.T) {
	db := setupTestDB(t, dpkmstest.Unreachable())
	before := readFile(t, db.ConfigPath)
	for _, tc := range []struct {
		args []string
		line string
	}{
		{[]string{"profile", "create", "neo"}, "profile definitions live on the instance: run dpkms profile create neo"},
		{[]string{"profile", "rm", "neo"}, "profile definitions live on the instance: run dpkms profile rm neo"},
		{[]string{"profile", "schema", "add-type", "work", "task"}, "profile definitions live on the instance: run dpkms profile schema add-type work task"},
		{[]string{"profile", "schema", "add-topic", "work", "ops"}, "profile definitions live on the instance: run dpkms profile schema add-topic work ops"},
		{[]string{"profile", "schema", "add-rule", "work", "x", "task"}, "profile definitions live on the instance: run dpkms profile schema add-rule work x task"},
		{[]string{"profile", "schema", "remove-type", "work", "risk"}, "profile definitions live on the instance: run dpkms profile schema remove-type work risk"},
		{[]string{"profile", "schema", "remove-topic", "work", "ops"}, "profile definitions live on the instance: run dpkms profile schema remove-topic work ops"},
	} {
		_, err := db.exec(tc.args...)
		var oe *output.Error
		if !errors.As(err, &oe) || oe.ExitCode != output.ExitUsage {
			t.Errorf("%v: err = %v; want exit 2", tc.args, err)
			continue
		}
		if oe.Message != tc.line || oe.SuggestedFix != "" {
			t.Errorf("%v: message %q (fix %q); want exactly %q", tc.args, oe.Message, oe.SuggestedFix, tc.line)
		}
	}
	if readFile(t, db.ConfigPath) != before {
		t.Error("a moved verb wrote ctxt's config")
	}
}

// A ctxt config with a profiles section is refused on load with one
// line pointing at dpkms; no shim reads it.
func TestCtxtConfigWithProfilesRefused(t *testing.T) {
	db := profilesDB(t)
	appendConfig(t, db, "profile:\n  profiles:\n    local: {}\n")
	for _, args := range [][]string{{"profile", "list"}, {"find", "deploy"}, {"status"}} {
		_, err := db.exec(args...)
		var oe *output.Error
		if !errors.As(err, &oe) || oe.ExitCode != output.ExitUsage ||
			oe.Message != "profile definitions live on the instance: use dpkms profile create|rm (ctxt profile list reads them)" {
			t.Errorf("%v with profile.profiles in ctxt config: err = %v; want the exit-2 pointer", args, err)
		}
	}
}
