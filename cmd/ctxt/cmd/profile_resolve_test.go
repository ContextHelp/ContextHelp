package cmd

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// activeProfileName: --profile when passed (empty selects none), else
// profile.default (config file or CTXT_PROFILE, merged into cfg), else none.
func TestActiveProfileName(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  *config.Config
		args []string
		want string
	}{
		{name: "no config, no flag", want: ""},
		{name: "no config, flag", args: []string{"--profile", "growth"}, want: "growth"},
		{name: "default, no flag", cfg: &config.Config{Profile: config.ProfileConfig{Default: "ops"}}, want: "ops"},
		{name: "flag over default", cfg: &config.Config{Profile: config.ProfileConfig{Default: "ops"}}, args: []string{"--profile", "growth"}, want: "growth"},
		{name: "empty flag selects none", cfg: &config.Config{Profile: config.ProfileConfig{Default: "ops"}}, args: []string{"--profile", ""}, want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prev := cfg
			t.Cleanup(func() { cfg = prev })
			cfg = tc.cfg
			c := &cobra.Command{Use: "x"}
			c.Flags().String("profile", "", "")
			if err := c.ParseFlags(tc.args); err != nil {
				t.Fatal(err)
			}
			if got := activeProfileName(c); got != tc.want {
				t.Errorf("activeProfileName = %q, want %q", got, tc.want)
			}
		})
	}
}

// profileCase is one row of the per-command precedence tables: the
// config's profile.default, CTXT_PROFILE, the extra args, and the profile
// the command must run under ("" = none).
type profileCase struct {
	name       string
	configured string
	env        string
	args       []string
	want       string
}

var profileCases = []profileCase{
	{name: "none", want: ""},
	{name: "config default", configured: "ops", want: "ops"},
	{name: "env default", env: "ops", want: "ops"},
	{name: "env over config", configured: "growth", env: "ops", want: "ops"},
	{name: "flag", args: []string{"--profile", "growth"}, want: "growth"},
	{name: "flag over config", configured: "ops", args: []string{"--profile", "growth"}, want: "growth"},
	{name: "flag over env", env: "ops", args: []string{"--profile", "growth"}, want: "growth"},
	{name: "empty flag selects none", configured: "ops", args: []string{"--profile", ""}, want: ""},
}

// growthOpsDB is an instance defining growth and ops, with configured
// as this client's profile.default ("" sets none).
func growthOpsDB(t *testing.T, configured string) *testDB {
	t.Helper()
	db := setupTestDB(t, dpkmstest.WithProfiles(config.ProfileConfig{Profiles: map[string]config.FocusProfile{
		"growth": {}, "ops": {},
	}}))
	if configured != "" {
		writeClientDefault(t, db, configured)
	}
	return db
}

// find sends the profile only when --profile is passed: profile.default
// and CTXT_PROFILE shape the local search strategy but never travel.
func TestFindProfilePrecedence(t *testing.T) {
	for _, tc := range profileCases {
		t.Run(tc.name, func(t *testing.T) {
			db := growthOpsDB(t, tc.configured)
			t.Setenv(config.EnvProfile, tc.env)
			rec := recordFind(t, db, dpkmstest.RoleAdmin)
			args := append([]string{"find", "deploy", "--format", "json"}, tc.args...)
			if _, stderr, err := execFind(t, db, args...); err != nil {
				t.Fatalf("find: %v\n%s", err, stderr)
			}
			body := rec.last(t)
			got, sent := body["profile"]
			want := ""
			if len(tc.args) == 2 {
				want = tc.args[1] // the explicit --profile value
			}
			if want == "" {
				if sent {
					t.Errorf("profile = %v, want none sent", got)
				}
				return
			}
			if got != want {
				t.Errorf("profile = %v, want %q", got, want)
			}
		})
	}
}

// resurface lists the resolved profile's queue: its JSON names that
// profile and every item belongs to it.
func TestResurfaceProfilePrecedence(t *testing.T) {
	for _, tc := range profileCases {
		t.Run(tc.name, func(t *testing.T) {
			db := growthOpsDB(t, tc.configured)
			t.Setenv(config.EnvProfile, tc.env)
			seedResurfacing(t, db, "growth", "ops")

			args := append([]string{"resurface", "--format", "json"}, tc.args...)
			stdout, stderr, err := execFind(t, db, args...)
			if err != nil {
				t.Fatalf("resurface: %v\n%s", err, stderr)
			}
			var out struct {
				Profile string                      `json:"profile"`
				Items   []*storage.ResurfacingEntry `json:"items"`
			}
			if err := json.Unmarshal([]byte(stdout), &out); err != nil {
				t.Fatalf("decode: %v\n%s", err, stdout)
			}
			if out.Profile != tc.want {
				t.Errorf("profile = %q, want %q", out.Profile, tc.want)
			}
			if tc.want == "" {
				return
			}
			if len(out.Items) != 1 || out.Items[0].ProfileID != tc.want {
				t.Errorf("items = %+v, want only %s's entry", out.Items, tc.want)
			}
		})
	}
}

// seedResurfacing queues one unseen entry per profile, each on its own
// object.
func seedResurfacing(t *testing.T, db *testDB, profiles ...string) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	for _, p := range profiles {
		id := "obj-" + p
		if err := db.Driver.Objects().Create(ctx, &storage.KnowledgeObject{
			ID: id, Type: "text", Summaries: []string{p + " note"}, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
		if err := db.Driver.Resurfacing().Upsert(ctx, &storage.ResurfacingEntry{
			ID: "rs-" + p, ObjectID: id, ProfileID: p, Score: 0.9, Reason: "test", CreatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	}
}

// The served definition resolves to the same search config as the
// definition the instance holds, over every inherit sentinel: the served
// path agrees with what a local copy would have given.
func TestServedStrategyResolvesLikeTheDefinition(t *testing.T) {
	global := config.DefaultSearchConfig()
	global.MinScore = 0.1
	for _, tc := range []struct {
		name string
		ss   config.ProfileSearchStrategy
	}{
		{"all inherit", config.ProfileSearchStrategy{}},
		{"min_score -1 inherits", config.ProfileSearchStrategy{MinScore: -1}},
		{"min_score 0 inherits", config.ProfileSearchStrategy{MinScore: 0}},
		{"min_score set", config.ProfileSearchStrategy{MinScore: 0.4}},
		{"rrf k 0 inherits, weights set", config.ProfileSearchStrategy{RRF: config.RRFConfig{FTSWeight: 0.2, VectorWeight: 0.8}}},
		{"rrf k set", config.ProfileSearchStrategy{RRF: config.RRFConfig{K: 7}}},
		{"one pool set", config.ProfileSearchStrategy{CandidatePool: config.CandidatePoolConfig{Vector: 9}}},
		{"mode set", config.ProfileSearchStrategy{Mode: "vector"}},
		{"every field", config.ProfileSearchStrategy{Mode: "fts", RRF: config.RRFConfig{K: 3, FTSWeight: 0.6, VectorWeight: 0.4},
			CandidatePool: config.CandidatePoolConfig{FTS: 5, Vector: 6}, MinScore: 0.3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupTestDB(t, dpkmstest.WithKeys(), dpkmstest.WithProfiles(config.ProfileConfig{
				Profiles: map[string]config.FocusProfile{"p": {SearchStrategy: tc.ss}},
			}))
			c, err := dpkmsclient.New(dpkmsclient.Endpoint{URL: db.Server.URL, Token: db.Server.Token(dpkmstest.RoleAdmin)})
			if err != nil {
				t.Fatal(err)
			}
			served, ok, err := c.Profile(context.Background(), "p")
			if err != nil || !ok {
				t.Fatalf("Profile(p) = %v, %v", ok, err)
			}
			got := config.ResolveSearchConfig(global, served.FocusProfile().SearchStrategy)
			want := config.ResolveSearchConfig(global, tc.ss)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("served resolves to %+v\nwant %+v", got, want)
			}
		})
	}
}

// A restricted principal whose ctxt config sets only profile.default
// gets exit 5 from plain find (no --profile): the active profile's
// definition is the instance's, and only its owner reads it.
func TestFindDefaultProfileNonOwnerExit5(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys(), dpkmstest.WithProfiles(instanceProfilesFixture()))
	writeClientDefault(t, db, "work")
	db.useRole(t, dpkmstest.RoleReader)
	_, err := db.exec("find", "deploy")
	assertExit(t, "plain find with profile.default as a restricted principal", err, output.ExitUnauthorized)

	// Without an active profile the reader finds as before: no profile
	// read, no refusal.
	if out, err := db.exec("--profile", "", "find", "deploy"); err != nil {
		t.Errorf("find with no profile as a reader: %v\n%s", err, out)
	}
}
