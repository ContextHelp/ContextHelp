package cmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
)

// writableProfilesDB is a protected instance whose profiles live in its
// own config file, held the way dpkms serve holds it; the client is the
// owner.
func writableProfilesDB(t *testing.T) *testDB {
	t.Helper()
	return setupTestDB(t, dpkmstest.WithKeys(), dpkmstest.WithWritableProfiles(instanceProfilesFixture()))
}

// servedRow is profile slug as GET /profiles serves it to the owner;
// ok is false when the instance does not serve it.
func servedRow(t *testing.T, db *testDB, slug string) (dpkmsclient.Profile, bool) {
	t.Helper()
	code, body := servedProfiles(t, db, dpkmstest.RoleAdmin)
	if code != http.StatusOK {
		t.Fatalf("GET /profiles: %d %s", code, body)
	}
	var rows []dpkmsclient.Profile
	if err := json.Unmarshal(body, &rows); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Slug == slug {
			return r, true
		}
	}
	return dpkmsclient.Profile{}, false
}

// instanceFile is the instance's config file as it is now.
func instanceFile(t *testing.T, db *testDB) string {
	t.Helper()
	raw, err := os.ReadFile(db.Server.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// ctxt profile create writes the profile on the instance; --format json
// prints the served row, the same one GET /profiles then serves.
func TestProfileCreateOverAPI(t *testing.T) {
	db := writableProfilesDB(t)
	out, err := db.exec("profile", "create", "research", "--description", "Research notes", "--tag", "papers", "--tag", "#reading", "--default")
	if err != nil {
		t.Fatalf("profile create: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Created profile: research") {
		t.Errorf("create output: %q", out)
	}
	row, ok := servedRow(t, db, "research")
	if !ok || row.Description != "Research notes" || !row.Default || strings.Join(row.Tags, ",") != "papers,reading" {
		t.Errorf("served after create: %+v (ok %v)", row, ok)
	}

	out, err = db.exec("profile", "create", "acme:writer", "--format", "json")
	if err != nil {
		t.Fatalf("profile create --format json: %v\n%s", err, out)
	}
	served, _ := servedRow(t, db, "acme:writer")
	want, _ := json.Marshal(served)
	if !bytes.Equal(canonicalProfileJSON(t, []byte(out)), canonicalProfileJSON(t, want)) {
		t.Errorf("CLI and REST differ\n--- cli ---\n%s\n--- rest ---\n%s", out, want)
	}

	before := instanceFile(t, db)
	if _, err := db.exec("profile", "create", "work"); exitOf(err) != output.ExitConflict {
		t.Errorf("create of an existing name: err = %v; want exit 4", err)
	}
	if _, err := db.exec("profile", "create", "Bad Name"); exitOf(err) != output.ExitUsage {
		t.Errorf("create breaking the name rule: err = %v; want exit 2", err)
	}
	if _, err := db.exec("profile", "create", "x", "--description", "two\nlines"); exitOf(err) != output.ExitUsage {
		t.Errorf("create with a control character: err = %v; want exit 2", err)
	}
	if instanceFile(t, db) != before {
		t.Error("a refused create wrote the instance's config")
	}
}

// ctxt profile edit changes only the fields its flags name, against the
// version it read; --format json prints the served row.
func TestProfileEditOverAPI(t *testing.T) {
	db := writableProfilesDB(t)
	out, err := db.exec("profile", "edit", "work", "--tag", "ops", "--untag", "team", "--description", "Work")
	if err != nil {
		t.Fatalf("profile edit: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Updated profile: work") {
		t.Errorf("edit output: %q", out)
	}
	row, _ := servedRow(t, db, "work")
	if strings.Join(row.Tags, ",") != "job,ops" || row.Description != "Work" {
		t.Errorf("served after edit: tags %v, description %q", row.Tags, row.Description)
	}
	if row.RerankBoosts["decision"] != 1.5 || row.SearchStrategy.Mode != "fts" || row.Schema.Version != 2 {
		t.Errorf("edit changed keys it does not name: %+v", row)
	}

	out, err = db.exec("profile", "edit", "home", "--default", "--tags", "a,b", "--format", "json")
	if err != nil {
		t.Fatalf("profile edit --format json: %v\n%s", err, out)
	}
	served, _ := servedRow(t, db, "home")
	want, _ := json.Marshal(served)
	if !bytes.Equal(canonicalProfileJSON(t, []byte(out)), canonicalProfileJSON(t, want)) {
		t.Errorf("CLI and REST differ\n--- cli ---\n%s\n--- rest ---\n%s", out, want)
	}
	if !served.Default {
		t.Error("--default did not move the default")
	}
}

// edit refuses before any request what it can tell is wrong, refuses a
// tag to remove the profile lacks, and with --if-match of an older
// version is refused (exit 4), writing nothing.
func TestProfileEditRefusals(t *testing.T) {
	db := writableProfilesDB(t)
	stale, _ := servedRow(t, db, "work")
	if _, err := db.exec("profile", "edit", "work", "--description", "moved on"); err != nil {
		t.Fatal(err)
	}
	before := instanceFile(t, db)
	for _, tc := range []struct {
		args []string
		exit int
	}{
		{[]string{"profile", "edit", "work"}, output.ExitUsage},
		{[]string{"profile", "edit", "work", "--tags", "a", "--tag", "b"}, output.ExitUsage},
		{[]string{"profile", "edit", "work", "--untag", "nope"}, output.ExitNotFound},
		{[]string{"profile", "edit", "nope", "--description", "x"}, output.ExitNotFound},
		{[]string{"profile", "edit", "work", "--description", "x", "--if-match", stale.ETag}, output.ExitConflict},
	} {
		if _, err := db.exec(tc.args...); exitOf(err) != tc.exit {
			t.Errorf("%v: err = %v; want exit %d", tc.args, err, tc.exit)
		}
	}
	if instanceFile(t, db) != before {
		t.Error("a refused edit wrote the instance's config")
	}
}

// ctxt profile rm deletes through the server's confirm step: the
// instance answers the confirm token, the command sends it back. With
// --if-match of an older version nothing is deleted.
func TestProfileRmOverAPI(t *testing.T) {
	db := writableProfilesDB(t)
	stale, _ := servedRow(t, db, "home")
	if _, err := db.exec("profile", "edit", "home", "--description", "changed"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.exec("profile", "rm", "home", "--if-match", stale.ETag, "--confirm=yes"); exitOf(err) != output.ExitConflict {
		t.Errorf("rm with a stale version: err = %v; want exit 4", err)
	}
	if _, ok := servedRow(t, db, "home"); !ok {
		t.Fatal("a refused rm deleted the profile")
	}

	out, err := db.exec("profile", "rm", "home", "--confirm=yes")
	if err != nil {
		t.Fatalf("profile rm: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Removed profile: home") {
		t.Errorf("rm output: %q", out)
	}
	if _, ok := servedRow(t, db, "home"); ok {
		t.Error("home still served after rm")
	}
	if _, err := db.exec("profile", "rm", "home", "--confirm=yes"); exitOf(err) != output.ExitNotFound {
		t.Errorf("rm of an absent profile: err = %v; want exit 3", err)
	}
}

// A key without admin:profiles (a writer key: capture devices) writes
// no profile: exit 5 on create, edit and rm, the file unchanged.
func TestProfileWritesNeedAdminProfiles(t *testing.T) {
	db := writableProfilesDB(t)
	before := instanceFile(t, db)
	db.useRole(t, dpkmstest.RoleWriter)
	for _, args := range [][]string{
		{"profile", "create", "growth"},
		{"profile", "edit", "work", "--description", "x", "--if-match", "0123456789abcdef0123456789abcdef"},
		{"profile", "rm", "work", "--confirm=yes", "--if-match", "0123456789abcdef0123456789abcdef"},
	} {
		if _, err := db.exec(args...); exitOf(err) != output.ExitUnauthorized {
			t.Errorf("%v as a writer key: err = %v; want exit 5", args, err)
		}
	}
	if instanceFile(t, db) != before {
		t.Error("a writer key wrote the instance's config")
	}
}
