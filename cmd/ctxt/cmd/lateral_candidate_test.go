package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func TestLateralCandidateAddOverAPI(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	if err := db.Driver.Objects().Create(ctx, &storage.KnowledgeObject{ID: "parent", Type: "note", TextContent: "a post", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := db.Driver.Entities().Upsert(ctx, &storage.Entity{Slug: "x.profile.jack", Title: "jack", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}

	out, err := db.exec("lateral", "candidate", "add", "--parent", "parent", "--url", "https://x.com/jack",
		"--type", "x_profile", "--strategy", "XStrategy", "--identity-key", "x/profile/jack", "--title", "jack", "--expires-at", laterExpiry(),
		"--preview", `{"username":"jack"}`, "--format", "json")
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	var res struct {
		CandidateID string `json:"candidate_id"`
		Edge        string `json:"edge"`
		Existing    bool   `json:"existing"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil || res.CandidateID == "" || res.Edge != "discovered_by" || res.Existing {
		t.Fatalf("add answered %q (%v)", out, err)
	}
	obj, err := db.Driver.Objects().Get(ctx, res.CandidateID)
	if err != nil || obj.Type != "lateral_candidate" || obj.Source != "https://x.com/jack" {
		t.Fatalf("stored %+v, %v", obj, err)
	}

	again, err := db.exec("lateral", "candidate", "add", "--parent", "parent", "--url", "https://x.com/jack",
		"--type", "x_profile", "--identity-key", "x/profile/jack", "--expires-at", laterExpiry())
	if err != nil || !strings.Contains(again, "already recorded") {
		t.Fatalf("repeat: %q, %v", again, err)
	}

	known, err := db.exec("lateral", "candidate", "add", "--parent", "parent", "--refers-to", "x.profile.jack")
	if err != nil || !strings.Contains(known, "refers_to_canonical") {
		t.Fatalf("refers-to: %q, %v", known, err)
	}
	if _, err := db.exec("lateral", "candidate", "add", "--parent", "nope", "--url", "https://x.com/a", "--type", "x_profile", "--expires-at", laterExpiry()); err == nil {
		t.Fatal("unknown parent accepted")
	}
	if _, err := db.exec("lateral", "candidate", "add", "--url", "https://x.com/a", "--type", "x_profile", "--expires-at", laterExpiry()); err == nil {
		t.Fatal("missing --parent accepted")
	}
}

// Another principal may not record candidates: the route is owner only.
func TestLateralCandidateAddRefusedForNonOwner(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	now := time.Now().Truncate(time.Second)
	if err := db.Driver.Objects().Create(context.Background(), &storage.KnowledgeObject{ID: "p", Type: "note", TextContent: "x", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	db.useRole(t, dpkmstest.RoleWriter)
	if _, err := db.exec("lateral", "candidate", "add", "--parent", "p", "--url", "https://x.com/a", "--type", "x_profile", "--expires-at", laterExpiry()); err == nil {
		t.Fatal("a non-owner recorded a candidate")
	}
}

func TestLateralCandidatePromoteOverAPI(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	if err := db.Driver.Objects().Create(ctx, &storage.KnowledgeObject{ID: "parent", Type: "note", TextContent: "a post", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	out, err := db.exec("lateral", "candidate", "add", "--parent", "parent", "--url", "https://x.com/jack",
		"--type", "x_profile", "--identity-key", "x/profile/jack", "--expires-at", laterExpiry(), "--format", "json")
	if err != nil {
		t.Fatal(err)
	}
	var added struct {
		CandidateID string `json:"candidate_id"`
	}
	if err := json.Unmarshal([]byte(out), &added); err != nil || added.CandidateID == "" {
		t.Fatalf("add answered %q (%v)", out, err)
	}
	if got, err := db.exec("lateral", "candidate", "promote", added.CandidateID); err != nil || !strings.Contains(got, "entity x.profile.jack") {
		t.Fatalf("promote: %q, %v", got, err)
	}
	// The promoted entity now answers the lookup the lateral resolver uses.
	list, err := db.exec("entity", "list", "--identity-key", "x/profile/jack", "--format", "json")
	if err != nil || len(jsonSlugs(t, list)) != 1 {
		t.Fatalf("lookup after promote: %q, %v", list, err)
	}
	if _, err := db.exec("lateral", "candidate", "promote", "nope"); err == nil {
		t.Fatal("unknown candidate promoted")
	}
	db.useRole(t, dpkmstest.RoleWriter)
	if _, err := db.exec("lateral", "candidate", "promote", added.CandidateID); err == nil {
		t.Fatal("a non-owner promoted a candidate")
	}
}

// `lateral start` follows the instance's event stream; when the instance
// refuses the credential the daemon stops with exit 5 (it did exit 0),
// and an instance with no event stream is a clear error, not a retry loop.
func TestLateralStart_StopsWhenTheEventStreamIsRefused(t *testing.T) {
	db := setupTestDB(t)
	refuse := func(status int, code string) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			fmt.Fprintf(w, `{"error":{"code":%q,"message":"refused"}}`, code)
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	start := time.Now()
	_, _, err := db.followFor(t, 0, 20*time.Second, "--server", refuse(http.StatusUnauthorized, "UNAUTHORIZED"), "lateral", "start", "--poll-interval", "1h")
	require.Error(t, err)
	assert.Equal(t, output.ExitUnauthorized, ExitCodeFor(err), "%v", err)

	_, _, err = db.followFor(t, 0, 20*time.Second, "--server", refuse(http.StatusNotFound, "NOT_FOUND"), "lateral", "start", "--poll-interval", "1h")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "event stream")
	assert.Less(t, time.Since(start), 15*time.Second, "an instance without /events must not be retried")
}

func TestLateralStartHelpSaysFollowNeedsAnInstance(t *testing.T) {
	db := setupTestDB(t)
	out, err := db.exec("lateral", "start", "--help")
	require.NoError(t, err)
	assert.Contains(t, out, "--follow")
	assert.Contains(t, out, "default true")
	assert.Contains(t, out, "instance")
}

// The lifecycle policy is the caller's: a new candidate without an expiry
// is refused before any request, and an expiry in the past is refused by
// the instance (nothing defaults a window).
func TestLateralCandidateAddNeedsTheCallersLifecycle(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	if err := db.Driver.Objects().Create(ctx, &storage.KnowledgeObject{ID: "parent", Type: "note", TextContent: "a post", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.exec("lateral", "candidate", "add", "--parent", "parent", "--url", "https://x.com/a", "--type", "x_profile"); err == nil {
		t.Fatal("a candidate without --expires-at accepted")
	}
	if _, err := db.exec("lateral", "candidate", "add", "--parent", "parent", "--url", "https://x.com/a", "--type", "x_profile",
		"--discovered-at", time.Now().UTC().Add(-time.Hour).Format(time.RFC3339), "--expires-at", time.Now().UTC().Add(-48*time.Hour).Format(time.RFC3339)); err == nil {
		t.Fatal("an expiry before the discovery accepted")
	}
}

// Promoting onto a slug another entity holds is a conflict (exit 4), not a
// server error, and the other entity is untouched.
func TestLateralCandidatePromoteConflictIsExitConflict(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	if err := db.Driver.Objects().Create(ctx, &storage.KnowledgeObject{ID: "parent", Type: "note", TextContent: "a post", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := db.Driver.Entities().Upsert(ctx, &storage.Entity{Slug: "x.profile.jack", Title: "not lateral's", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	out, err := db.exec("lateral", "candidate", "add", "--parent", "parent", "--url", "https://x.com/jack", "--type", "x_profile",
		"--identity-key", "x/profile/jack", "--expires-at", laterExpiry(), "--format", "json")
	require.NoError(t, err)
	var added struct {
		CandidateID string `json:"candidate_id"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &added))
	_, err = db.exec("lateral", "candidate", "promote", added.CandidateID)
	require.Error(t, err)
	assert.Equal(t, output.ExitConflict, ExitCodeFor(err), "%v", err)
	if e, _ := db.Driver.Entities().Get(ctx, "x.profile.jack"); e == nil || e.Title != "not lateral's" || e.IdentityKey != "" {
		t.Fatalf("the other entity was changed: %+v", e)
	}
}

// laterExpiry is an expiry comfortably ahead of whenever the tests run.
func laterExpiry() string { return time.Now().UTC().Add(90 * 24 * time.Hour).Format(time.RFC3339) }

// `add` reports the distinct discoveries; with --auto-promote the same
// rule the daemon runs promotes the candidate once a second distinct
// parent found it, and never for the same parent twice.
func TestLateralCandidateAddAutoPromote(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	for _, id := range []string{"p1", "p2"} {
		if err := db.Driver.Objects().Create(ctx, &storage.KnowledgeObject{ID: id, Type: "note", TextContent: "post " + id, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	add := func(parent string, extra ...string) (res struct {
		CandidateID  string `json:"candidate_id"`
		State        string `json:"state"`
		Discoveries  int    `json:"discoveries"`
		AutoPromoted bool   `json:"auto_promoted"`
		EntitySlug   string `json:"entity_slug"`
	}) {
		t.Helper()
		args := append([]string{"lateral", "candidate", "add", "--parent", parent, "--url", "https://x.com/jack",
			"--type", "x_profile", "--identity-key", "x/profile/jack", "--expires-at", laterExpiry(), "--format", "json"}, extra...)
		out, err := db.exec(args...)
		if err != nil {
			t.Fatalf("add %v: %v", args, err)
		}
		// the log line goes to stderr, which the harness merges into out
		if err := json.Unmarshal(jsonAnswer(t, out), &res); err != nil {
			t.Fatalf("answer %q: %v", out, err)
		}
		return res
	}
	if r := add("p1", "--auto-promote"); r.Discoveries != 1 || r.State != "probationary" || r.AutoPromoted {
		t.Fatalf("first %+v", r)
	}
	if r := add("p1", "--auto-promote"); r.Discoveries != 1 || r.AutoPromoted {
		t.Fatalf("same parent again %+v", r)
	}
	if r := add("p2"); r.Discoveries != 2 || r.AutoPromoted {
		t.Fatalf("without the flag nothing is promoted: %+v", r)
	}
	if r := add("p2", "--auto-promote", "--promote-after", "3"); r.AutoPromoted {
		t.Fatalf("threshold 3 promoted at 2: %+v", r)
	}
	r := add("p2", "--auto-promote")
	if !r.AutoPromoted || r.EntitySlug != "x.profile.jack" {
		t.Fatalf("second parent %+v", r)
	}
	if r := add("p2", "--auto-promote"); r.State != "promoted" || r.AutoPromoted {
		t.Fatalf("already promoted %+v", r)
	}
}

// A promotion the instance refuses after a successful add must not eat the
// add's answer: it is printed with the conflict marked, then the command
// fails (exit conflict) naming the candidate.
func TestLateralCandidateAddAutoPromoteConflictKeepsTheAnswer(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	for _, id := range []string{"p1", "p2"} {
		if err := db.Driver.Objects().Create(ctx, &storage.KnowledgeObject{ID: id, Type: "note", TextContent: id, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Driver.Entities().Upsert(ctx, &storage.Entity{Slug: "x.profile.jack", Title: "other", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	add := func(parent string) (string, error) {
		return db.exec("lateral", "candidate", "add", "--parent", parent, "--url", "https://x.com/jack", "--type", "x_profile",
			"--identity-key", "x/profile/jack", "--expires-at", laterExpiry(), "--auto-promote", "--format", "json")
	}
	if _, err := add("p1"); err != nil {
		t.Fatal(err)
	}
	out, err := add("p2")
	require.Error(t, err)
	assert.Equal(t, output.ExitConflict, ExitCodeFor(err), "%v", err)
	var res struct {
		CandidateID     string `json:"candidate_id"`
		Discoveries     int    `json:"discoveries"`
		AutoPromoteConf bool   `json:"auto_promote_conflict"`
		AutoPromoteErr  string `json:"auto_promote_error"`
	}
	require.NoError(t, json.Unmarshal(jsonAnswer(t, out), &res))
	assert.True(t, res.AutoPromoteConf)
	assert.NotEmpty(t, res.AutoPromoteErr)
	assert.Equal(t, 2, res.Discoveries)
	assert.NotEmpty(t, res.CandidateID)
	assert.Contains(t, err.Error(), res.CandidateID)
}

func TestLateralCandidateAddRejectsANegativeThreshold(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	_, err := db.exec("lateral", "candidate", "add", "--parent", "p", "--url", "https://x.com/a", "--type", "x_profile",
		"--expires-at", laterExpiry(), "--auto-promote", "--promote-after", "-1")
	require.Error(t, err)
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
}

// `candidate list` is the sweep's read as a command.
func TestLateralCandidateListOverAPI(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	for _, id := range []string{"p1", "p2"} {
		if err := db.Driver.Objects().Create(ctx, &storage.KnowledgeObject{ID: id, Type: "note", Source: "https://x.com/a/status/" + id, TextContent: id, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"p1", "p2"} {
		if _, err := db.exec("lateral", "candidate", "add", "--parent", p, "--url", "https://x.com/jack", "--type", "x_profile",
			"--identity-key", "x/profile/jack", "--expires-at", laterExpiry()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.exec("lateral", "candidate", "add", "--parent", "p1", "--url", "https://x.com/jill", "--type", "x_profile",
		"--identity-key", "x/profile/jill", "--expires-at", laterExpiry()); err != nil {
		t.Fatal(err)
	}
	out, err := db.exec("lateral", "candidate", "list", "--state", "probationary", "--min-discoveries", "2", "--format", "json")
	require.NoError(t, err)
	var res struct {
		Data []struct {
			IdentityKey string `json:"identity_key"`
			Discoveries int    `json:"discoveries"`
		} `json:"data"`
		Next string `json:"next"`
	}
	require.NoError(t, json.Unmarshal(jsonAnswer(t, out), &res))
	require.Len(t, res.Data, 1, out)
	assert.Equal(t, "x/profile/jack", res.Data[0].IdentityKey)
	assert.Equal(t, 2, res.Data[0].Discoveries)
	assert.Empty(t, res.Next)
	text, err := db.exec("lateral", "candidate", "list", "--state", "probationary")
	require.NoError(t, err)
	assert.Contains(t, text, "CANDIDATE")
	assert.Contains(t, text, "x/profile/jack")
}

// The threshold is settled before anything is written: a bad value in the
// environment stops the command with nothing stored.
func TestLateralCandidateAddBadThresholdStoresNothing(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	if err := db.Driver.Objects().Create(ctx, &storage.KnowledgeObject{ID: "p1", Type: "note", TextContent: "p", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CTXT_LATERAL_LIFECYCLE_PROMOTE_AFTER_DISCOVERIES", "-3")
	_, err := db.exec("lateral", "candidate", "add", "--parent", "p1", "--url", "https://x.com/jack", "--type", "x_profile",
		"--identity-key", "x/profile/jack", "--expires-at", laterExpiry(), "--auto-promote")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "promote_after_discoveries")
	cands, _, _ := db.Driver.Objects().List(ctx, storage.ObjectFilter{Type: "lateral_candidate"})
	assert.Empty(t, cands, "a candidate was stored before the threshold was checked")
}

// With the env set the same command honours it: 1 promotes on the first add.
func TestLateralCandidateAddEnvThreshold(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	if err := db.Driver.Objects().Create(ctx, &storage.KnowledgeObject{ID: "p1", Type: "note", TextContent: "p", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CTXT_LATERAL_LIFECYCLE_PROMOTE_AFTER_DISCOVERIES", "1")
	out, err := db.exec("lateral", "candidate", "add", "--parent", "p1", "--url", "https://x.com/jack", "--type", "x_profile",
		"--identity-key", "x/profile/jack", "--expires-at", laterExpiry(), "--auto-promote", "--format", "json")
	require.NoError(t, err)
	assert.Contains(t, out, `"auto_promoted": true`)
}

// jsonAnswer is the JSON document in a command's combined output: a log
// line on stderr may come before it.
func jsonAnswer(t *testing.T, out string) []byte {
	t.Helper()
	_, doc, ok := strings.Cut(out, "{")
	require.True(t, ok, "no JSON answer printed: %q", out)
	return []byte("{" + doc)
}
