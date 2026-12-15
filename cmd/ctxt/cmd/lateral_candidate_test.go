package cmd

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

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
	if err := db.Driver.Entities().Upsert(ctx, &storage.Entity{Slug: "x-profile-jack", Title: "jack", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}

	out, err := db.exec("lateral", "candidate", "add", "--parent", "parent", "--url", "https://x.com/jack",
		"--type", "x_profile", "--strategy", "XStrategy", "--identity-key", "x/profile/jack", "--title", "jack",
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
		"--type", "x_profile", "--identity-key", "x/profile/jack")
	if err != nil || !strings.Contains(again, "already recorded") {
		t.Fatalf("repeat: %q, %v", again, err)
	}

	known, err := db.exec("lateral", "candidate", "add", "--parent", "parent", "--refers-to", "x-profile-jack")
	if err != nil || !strings.Contains(known, "refers_to_canonical") {
		t.Fatalf("refers-to: %q, %v", known, err)
	}
	if _, err := db.exec("lateral", "candidate", "add", "--parent", "nope", "--url", "https://x.com/a", "--type", "x_profile"); err == nil {
		t.Fatal("unknown parent accepted")
	}
	if _, err := db.exec("lateral", "candidate", "add", "--url", "https://x.com/a", "--type", "x_profile"); err == nil {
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
	if _, err := db.exec("lateral", "candidate", "add", "--parent", "p", "--url", "https://x.com/a", "--type", "x_profile"); err == nil {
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
		"--type", "x_profile", "--identity-key", "x/profile/jack", "--format", "json")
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
