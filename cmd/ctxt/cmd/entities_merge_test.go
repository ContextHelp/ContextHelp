package cmd

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/entitymerge"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// seedMergeEntities stores the entities the merge commands work on: a
// country and its French name in one namespace, a company and a fruit
// named alike in two.
func seedMergeEntities(t *testing.T, db *testDB) {
	t.Helper()
	now := time.Now().Truncate(time.Second)
	for _, e := range []*storage.Entity{
		{Slug: "concept/germany", Title: "Germany", Namespace: "concept", Aliases: []string{"Allemagne"}, CreatedAt: now.Add(-2 * time.Hour)},
		{Slug: "concept/allemagne", Title: "Allemagne", Namespace: "concept", CreatedAt: now.Add(-time.Hour)},
		{Slug: "org/orange", Title: "Orange", Namespace: "org", CreatedAt: now},
		{Slug: "concept/orange", Title: "Orange", Namespace: "concept", CreatedAt: now},
	} {
		e.UpdatedAt = e.CreatedAt
		if err := db.Driver.Entities().Upsert(context.Background(), e); err != nil {
			t.Fatalf("seed %s: %v", e.Slug, err)
		}
	}
}

func mergedInto(t *testing.T, db *testDB, slug string) string {
	t.Helper()
	e, err := db.Driver.Entities().Get(context.Background(), slug)
	if err != nil {
		t.Fatalf("get %s: %v", slug, err)
	}
	return e.MergedInto
}

func TestEntityLabelsAndCandidatesCommands(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedMergeEntities(t, db)
	db.useRole(t, dpkmstest.RoleAdmin)

	out, err := db.exec("entity", "labels", "concept/germany", "--format", "json")
	if err != nil {
		t.Fatalf("entity labels: %v", err)
	}
	var labels []storage.EntityLabel
	if err := json.Unmarshal([]byte(out), &labels); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	var names []string
	for _, l := range labels {
		names = append(names, l.Label)
	}
	if !strings.Contains(strings.Join(names, ","), "Allemagne") || !strings.Contains(strings.Join(names, ","), "Germany") {
		t.Errorf("labels = %v, want Germany and Allemagne", names)
	}
	out, err = db.exec("entity", "labels", "concept/germany")
	if err != nil || !strings.Contains(out, "Allemagne") || !strings.Contains(out, "und") {
		t.Errorf("entity labels table = %v\n%s", err, out)
	}
	if _, err := db.exec("entity", "labels", "concept/nothing"); err == nil || ExitCodeFor(err) != output.ExitNotFound {
		t.Errorf("entity labels, unknown: %v (exit %d), want not found", err, ExitCodeFor(err))
	}

	out, err = db.exec("entity", "candidates", "--format", "json")
	if err != nil {
		t.Fatalf("entity candidates: %v", err)
	}
	var cands []entitymerge.Candidate
	if err := json.Unmarshal([]byte(out), &cands); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	if len(cands) != 1 || cands[0].Loser != "concept/allemagne" || cands[0].Winner != "concept/germany" {
		t.Errorf("candidates = %+v, want allemagne into germany only (Orange crosses namespaces)", cands)
	}
	if mergedInto(t, db, "concept/allemagne") != "" {
		t.Error("candidates wrote a merge")
	}
}

func TestEntityMergeUnmergeCommands(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedMergeEntities(t, db)
	db.useRole(t, dpkmstest.RoleAdmin)

	// A mutation asks for --yes; nothing changes without it.
	if _, err := db.exec("entity", "merge", "concept/allemagne", "concept/germany"); err == nil || ExitCodeFor(err) != output.ExitUsage {
		t.Fatalf("merge without --yes: %v (exit %d), want usage", err, ExitCodeFor(err))
	}
	out, err := db.exec("entity", "merge", "concept/allemagne", "concept/germany", "--dry-run")
	if err != nil || !strings.Contains(out, "concept/germany") {
		t.Fatalf("merge --dry-run: %v\n%s", err, out)
	}
	if mergedInto(t, db, "concept/allemagne") != "" {
		t.Fatal("--dry-run wrote a merge")
	}
	// The namespace gate: a conflict, nothing written.
	if _, err := db.exec("entity", "merge", "concept/orange", "org/orange", "--yes"); err == nil || ExitCodeFor(err) != output.ExitConflict {
		t.Fatalf("cross-namespace merge: %v (exit %d), want conflict", err, ExitCodeFor(err))
	}
	if mergedInto(t, db, "concept/orange") != "" {
		t.Fatal("a cross-namespace merge landed")
	}
	if _, err := db.exec("entity", "merge", "concept/nothing", "concept/germany", "--yes"); err == nil || ExitCodeFor(err) != output.ExitNotFound {
		t.Fatalf("merge of an unknown entity: %v (exit %d), want not found", err, ExitCodeFor(err))
	}

	out, err = db.exec("entity", "merge", "concept/allemagne", "concept/germany", "--yes", "--format", "json")
	if err != nil {
		t.Fatalf("merge --yes: %v", err)
	}
	var res entitymerge.Result
	if err := json.Unmarshal([]byte(out), &res); err != nil || !res.Merged || res.Winner != "concept/germany" {
		t.Fatalf("merge result = %+v (%v)\n%s", res, err, out)
	}
	if got := mergedInto(t, db, "concept/allemagne"); got != "concept/germany" {
		t.Fatalf("merged into %q", got)
	}

	if _, err := db.exec("entity", "unmerge", "concept/allemagne"); err == nil || ExitCodeFor(err) != output.ExitUsage {
		t.Fatalf("unmerge without --yes: %v (exit %d), want usage", err, ExitCodeFor(err))
	}
	if _, err := db.exec("entity", "unmerge", "concept/allemagne", "--dry-run"); err != nil {
		t.Fatalf("unmerge --dry-run: %v", err)
	}
	if mergedInto(t, db, "concept/allemagne") == "" {
		t.Fatal("unmerge --dry-run cleared the redirect")
	}
	if _, err := db.exec("entity", "unmerge", "concept/allemagne", "--yes"); err != nil {
		t.Fatalf("unmerge --yes: %v", err)
	}
	if mergedInto(t, db, "concept/allemagne") != "" {
		t.Fatal("unmerge left the redirect")
	}
	if _, err := db.exec("entity", "unmerge", "concept/allemagne", "--yes"); err == nil || ExitCodeFor(err) != output.ExitConflict {
		t.Fatalf("unmerge of a canonical entity: %v (exit %d), want conflict", err, ExitCodeFor(err))
	}
}

func TestEntityMergeAutoCommand(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedMergeEntities(t, db)
	db.useRole(t, dpkmstest.RoleAdmin)

	if _, err := db.exec("entity", "merge", "--auto"); err == nil || ExitCodeFor(err) != output.ExitUsage {
		t.Fatalf("merge --auto without --yes: %v (exit %d), want usage", err, ExitCodeFor(err))
	}
	if _, err := db.exec("entity", "merge", "--auto", "concept/allemagne", "--yes"); err == nil || ExitCodeFor(err) != output.ExitUsage {
		t.Fatalf("merge --auto with an entity argument: %v (exit %d), want usage", err, ExitCodeFor(err))
	}
	out, err := db.exec("entity", "merge", "--auto", "--dry-run")
	if err != nil || !strings.Contains(out, "concept/allemagne") {
		t.Fatalf("merge --auto --dry-run: %v\n%s", err, out)
	}
	if mergedInto(t, db, "concept/allemagne") != "" {
		t.Fatal("--dry-run wrote a merge")
	}
	if _, err := db.exec("entity", "merge", "--auto", "--namespace", "org", "--yes"); err != nil {
		t.Fatalf("merge --auto --namespace org: %v", err)
	}
	if mergedInto(t, db, "concept/allemagne") != "" {
		t.Fatal("a namespace filter was ignored")
	}
	if _, err := db.exec("entity", "merge", "--auto", "--yes"); err != nil {
		t.Fatalf("merge --auto --yes: %v", err)
	}
	if got := mergedInto(t, db, "concept/allemagne"); got != "concept/germany" {
		t.Errorf("allemagne merged into %q, want germany", got)
	}
	for _, slug := range []string{"org/orange", "concept/orange"} {
		if mergedInto(t, db, slug) != "" {
			t.Errorf("%s merged: a name in two namespaces is two entities", slug)
		}
	}
}

func TestEntityMergeNeedsTheAdminRole(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedMergeEntities(t, db)
	db.useRole(t, dpkmstest.RoleWriter)
	if _, err := db.exec("entity", "merge", "concept/allemagne", "concept/germany", "--yes"); err == nil || ExitCodeFor(err) != output.ExitUnauthorized {
		t.Fatalf("merge as a writer: %v (exit %d), want unauthorized", err, ExitCodeFor(err))
	}
	if mergedInto(t, db, "concept/allemagne") != "" {
		t.Fatal("a writer merged an entity")
	}
}
