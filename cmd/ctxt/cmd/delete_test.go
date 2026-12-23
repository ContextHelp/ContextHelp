package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	uri "hop.top/cite/scheme"
	"hop.top/kit/go/console/output"
)

// Object fixtures for the edit, delete and reprocess commands, which work
// over the API only.

var cmdSeedTime = time.Date(2026, 1, 10, 9, 0, 0, 0, time.UTC)

// seedObj stores one object through the driver the in-process dpkms
// serves.
func seedObj(t *testing.T, db *testDB, obj *storage.KnowledgeObject) {
	t.Helper()
	if obj.Type == "" {
		obj.Type = "text"
	}
	if obj.CreatedAt.IsZero() {
		obj.CreatedAt, obj.UpdatedAt = cmdSeedTime, cmdSeedTime
	}
	if err := db.Driver.Objects().Create(context.Background(), obj); err != nil {
		t.Fatalf("seed %s: %v", obj.ID, err)
	}
}

// storedIDs lists every object the instance stores, whatever its status.
func storedIDs(t *testing.T, db *testDB) []string {
	t.Helper()
	objs, _, err := db.Driver.Objects().List(context.Background(), storage.ObjectFilter{Status: "all"})
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, len(objs))
	for _, o := range objs {
		ids = append(ids, o.ID)
	}
	slices.Sort(ids)
	return ids
}

// exitOf returns the kit exit code err carries: 0 for nil, 1 for an
// error without an envelope.
func exitOf(err error) int {
	if err == nil {
		return 0
	}
	var e *output.Error
	if errors.As(err, &e) {
		return e.ExitCode
	}
	return 1
}

// seedDeleteCorpus stores four objects: o-t1 and o-t2 tagged "tmp",
// o-td tagged "tmp" but discarded, o-k tagged "keep" and mentioning
// @project.archived.
func seedDeleteCorpus(t *testing.T, db *testDB) {
	t.Helper()
	seedObj(t, db, &storage.KnowledgeObject{ID: "o-t1", Status: "active", Tags: []storage.Tag{{Label: "tmp"}}})
	seedObj(t, db, &storage.KnowledgeObject{ID: "o-t2", Type: "article", Status: "active", Tags: []storage.Tag{{Label: "tmp"}}})
	seedObj(t, db, &storage.KnowledgeObject{ID: "o-td", Status: "discarded", Tags: []storage.Tag{{Label: "tmp"}}})
	seedObj(t, db, &storage.KnowledgeObject{
		ID: "o-k", Status: "active", Tags: []storage.Tag{{Label: "keep"}},
		Mentions: []uri.URI{{Scheme: "ctxt", Namespace: "entity", ID: "project/archived"}},
	})
}

func TestDeleteByIDOverAPI(t *testing.T) {
	db := setupTestDB(t)
	seedDeleteCorpus(t, db)

	out, err := db.exec("delete", "--id", "o-t1", "--confirm=yes")
	if err != nil {
		t.Fatalf("delete --id: %v", err)
	}
	if !strings.Contains(out, "Deleted o-t1") {
		t.Errorf("output = %q", out)
	}
	if got := storedIDs(t, db); !slices.Equal(got, []string{"o-k", "o-t2", "o-td"}) {
		t.Errorf("stored after delete = %v", got)
	}
}

func TestDeleteByFilterOverAPI(t *testing.T) {
	cases := []struct {
		name string
		args []string
		left []string
	}{
		// The filter selects active objects only, as GET /objects does.
		{"tag", []string{"--tagged", "tmp"}, []string{"o-k", "o-td"}},
		{"mention", []string{"--mention", "@project.archived"}, []string{"o-t1", "o-t2", "o-td"}},
		{"type", []string{"--type", "article"}, []string{"o-k", "o-t1", "o-td"}},
		{"all", []string{"--all"}, []string{"o-td"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := setupTestDB(t)
			seedDeleteCorpus(t, db)
			args := append([]string{"delete", "--confirm=yes"}, tc.args...)
			out, err := db.exec(args...)
			if err != nil {
				t.Fatalf("%v: %v", tc.args, err)
			}
			if !strings.Contains(out, "objects deleted") {
				t.Errorf("output = %q", out)
			}
			if got := storedIDs(t, db); !slices.Equal(got, tc.left) {
				t.Errorf("stored after delete = %v, want %v", got, tc.left)
			}
		})
	}
}

// previewTargets runs a delete preview with --format json and returns the
// object IDs its plan names.
func previewTargets(t *testing.T, db *testDB, args ...string) []string {
	t.Helper()
	out, err := db.exec(append([]string{"delete", "--dry-run", "--format", "json"}, args...)...)
	if err != nil {
		t.Fatalf("preview %v: %v\n%s", args, err, out)
	}
	var plan struct {
		Actions []struct {
			Target string `json:"target"`
		} `json:"actions"`
	}
	if err := json.Unmarshal([]byte(out), &plan); err != nil {
		t.Fatalf("decode plan: %v\n%s", err, out)
	}
	ids := []string{}
	for _, a := range plan.Actions {
		ids = append(ids, strings.TrimPrefix(a.Target, "object:"))
	}
	slices.Sort(ids)
	return ids
}

// TestDeletePreviewMatchesExecutedSet: the IDs a preview names are the
// IDs the committed delete removes, for every selector, and the preview
// itself removes nothing.
func TestDeletePreviewMatchesExecutedSet(t *testing.T) {
	for _, args := range [][]string{
		{"--tagged", "tmp"}, {"--mention", "@project.archived"}, {"--all"}, {"--id", "o-t2"}, {"--id", "o-missing"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			db := setupTestDB(t)
			seedDeleteCorpus(t, db)
			before := storedIDs(t, db)

			planned := previewTargets(t, db, args...)
			if got := storedIDs(t, db); !slices.Equal(got, before) {
				t.Fatalf("preview deleted objects: %v -> %v", before, got)
			}
			if _, err := db.exec(append([]string{"delete", "--confirm=yes"}, args...)...); err != nil && exitOf(err) != 3 {
				t.Fatalf("delete %v: %v", args, err)
			}
			var removed []string
			after := storedIDs(t, db)
			for _, id := range before {
				if !slices.Contains(after, id) {
					removed = append(removed, id)
				}
			}
			if removed == nil {
				removed = []string{}
			}
			if !slices.Equal(planned, removed) {
				t.Errorf("preview named %v; delete removed %v", planned, removed)
			}
		})
	}
}

// TestDeletePreviewLeavesOutAuthorityRecords: deleting an access
// authority record is a change only the authority makes, so a preview
// names what the committed run deletes and never a record it refuses:
// a filter's records left out, an --id on a record and a --source-key
// a record is stored under naming nothing.
func TestDeletePreviewLeavesOutAuthorityRecords(t *testing.T) {
	const plainKey, recordKey = "https://example.com/plain-post", "https://example.com/record-post"
	for _, args := range [][]string{
		{"--tagged", "tmp"}, {"--all"}, {"--type", "note"}, {"--id", "o-rec"}, {"--id", "o-plain"},
		{"--source-key", recordKey}, {"--source-key", plainKey},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			db := setupTestDB(t)
			seedObj(t, db, &storage.KnowledgeObject{ID: "o-plain", Type: "note", Status: "active", SourceKey: plainKey, Tags: []storage.Tag{{Label: "tmp"}}})
			seedObj(t, db, &storage.KnowledgeObject{ID: "o-rec", Type: "note", Status: "active", Source: "bos", SourceKey: recordKey, Tags: []storage.Tag{{Label: "tmp"}}})
			seedObj(t, db, &storage.KnowledgeObject{ID: "o-rec-key", Type: "note", Status: "active", SourceKey: "bos://core.documents/doc_preview", Tags: []storage.Tag{{Label: "tmp"}}})
			before := storedIDs(t, db)

			planned := previewTargets(t, db, args...)
			if _, err := db.exec(append([]string{"delete", "--confirm=yes"}, args...)...); err != nil && exitOf(err) != 5 {
				t.Fatalf("delete %v: %v", args, err)
			}
			removed := []string{}
			after := storedIDs(t, db)
			for _, id := range before {
				if !slices.Contains(after, id) {
					removed = append(removed, id)
				}
			}
			if !slices.Equal(planned, removed) {
				t.Errorf("preview named %v; delete removed %v", planned, removed)
			}
			for _, id := range []string{"o-rec", "o-rec-key"} {
				if !slices.Contains(after, id) {
					t.Errorf("record %s deleted", id)
				}
			}
		})
	}
}

// TestDeletePreviewOfKeyWithDerivedRecord: a plain key whose derived
// objects hold an authority record is refused whole by the run, so its
// preview names nothing either.
func TestDeletePreviewOfKeyWithDerivedRecord(t *testing.T) {
	const plainKey = "https://example.com/parent-post"
	db := setupTestDB(t)
	seedObj(t, db, &storage.KnowledgeObject{ID: "o-parent", Type: "note", Status: "active", Source: plainKey, SourceKey: plainKey})
	seedObj(t, db, &storage.KnowledgeObject{ID: "o-derived-rec", Type: "note", Status: "active", Source: "bos", SourceKey: "bos://core.documents/doc_derived"})
	if err := db.Driver.Edges().Create(context.Background(), &storage.Edge{
		ID: "e-derived-rec", FromType: "object", FromID: "o-derived-rec", ToType: "object", ToID: "o-parent",
		EdgeType: "derives_from", Weight: 1, CreatedAt: cmdSeedTime,
	}); err != nil {
		t.Fatal(err)
	}
	before := storedIDs(t, db)

	if planned := previewTargets(t, db, "--source-key", plainKey); len(planned) != 0 {
		t.Errorf("preview named %v; the run deletes nothing", planned)
	}
	_, err := db.exec("delete", "--confirm=yes", "--source-key", plainKey)
	if exitOf(err) != 5 {
		t.Fatalf("delete --source-key: exit %d (%v), want 5", exitOf(err), err)
	}
	if after := storedIDs(t, db); !slices.Equal(before, after) {
		t.Errorf("run deleted %v -> %v; want nothing", before, after)
	}
}

// TestDeletePreviewOfKeyNeverErasesOnAnOlderServer: a --source-key
// preview against a server that has no erasure check (it answers the
// check's route with 404, or with a body that is not the check's, and
// erases on any DELETE /objects/by-source whatever its parameters) sends
// no erasing request, deletes nothing and exits 70 (a prerequisite the
// instance lacks).
func TestDeletePreviewOfKeyNeverErasesOnAnOlderServer(t *testing.T) {
	const plainKey = "https://example.com/older-server-post"
	for name, answer := range map[string]func(http.ResponseWriter){
		"no check route": func(w http.ResponseWriter) { http.NotFound(w, nil) },
		"another body": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"source_key":"` + plainKey + `"}`))
		},
	} {
		t.Run(name, func(t *testing.T) {
			db := setupTestDB(t)
			seedObj(t, db, &storage.KnowledgeObject{ID: "o-older", Type: "note", Status: "active", Source: plainKey, SourceKey: plainKey})
			before := storedIDs(t, db)

			target, err := url.Parse(db.Server.URL)
			if err != nil {
				t.Fatal(err)
			}
			proxy := httputil.NewSingleHostReverseProxy(target)
			var erasing atomic.Int64
			older := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodDelete:
					// An older server ignores parameters it does not
					// know and erases.
					erasing.Add(1)
					q := r.URL.Query()
					q.Del("check")
					r.URL.RawQuery = q.Encode()
				case strings.HasPrefix(r.URL.Path, "/api/v1/objects/by-source/"):
					answer(w)
					return
				}
				proxy.ServeHTTP(w, r)
			}))
			t.Cleanup(older.Close)

			out, err := db.exec("delete", "--dry-run", "--source-key", plainKey, "--server", older.URL)
			if exitOf(err) != output.ExitPrerequisite {
				t.Errorf("preview against an older server: exit %d (%v), want %d\n%s", exitOf(err), err, output.ExitPrerequisite, out)
			}
			if n := erasing.Load(); n != 0 {
				t.Errorf("preview sent %d DELETE requests; want none", n)
			}
			if after := storedIDs(t, db); !slices.Equal(before, after) {
				t.Errorf("preview deleted %v -> %v", before, after)
			}
		})
	}
}

// TestDeleteRefusalNamesTargets: --confirm=no answers with the targets a
// committed run would remove and deletes nothing.
func TestDeleteRefusalNamesTargets(t *testing.T) {
	db := setupTestDB(t)
	seedDeleteCorpus(t, db)
	out, err := db.exec("delete", "--tagged", "tmp", "--confirm=no", "--format", "json")
	if err != nil {
		t.Fatalf("refusal: %v\n%s", err, out)
	}
	var ref struct {
		Targets []string `json:"targets"`
		Matched int      `json:"matched"`
		Applied bool     `json:"applied"`
	}
	if err := json.Unmarshal([]byte(out), &ref); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	slices.Sort(ref.Targets)
	if ref.Applied || ref.Matched != 2 || !slices.Equal(ref.Targets, []string{"o-t1", "o-t2"}) {
		t.Errorf("refusal = %+v", ref)
	}
	if got := storedIDs(t, db); len(got) != 4 {
		t.Errorf("refusal deleted objects: %v", got)
	}
}

// TestDeleteIsAdminOnly: a writer token gets exit 5 and deletes nothing,
// by ID or by filter; a request without a token is exit 5 too; an admin
// deletes.
func TestDeleteIsAdminOnly(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedDeleteCorpus(t, db)

	db.useRole(t, dpkmstest.RoleWriter)
	for _, args := range [][]string{{"--id", "o-t1"}, {"--tagged", "tmp"}} {
		_, err := db.exec(append([]string{"delete", "--confirm=yes"}, args...)...)
		if exitOf(err) != output.ExitUnauthorized {
			t.Errorf("writer delete %v: exit %d (%v), want 5", args, exitOf(err), err)
		}
	}
	// A writer may still preview: it only reads.
	if got := previewTargets(t, db, "--tagged", "tmp"); len(got) != 2 {
		t.Errorf("writer preview = %v", got)
	}
	// A --source-key preview asks the instance's erasure check, which
	// needs delete:objects as the erasure does.
	if _, err := db.exec("delete", "--dry-run", "--source-key", "https://example.com/any"); exitOf(err) != output.ExitUnauthorized {
		t.Errorf("writer --source-key preview: exit %d (%v), want 5", exitOf(err), err)
	}
	// A refused delete ends the run: the writer's filter delete sends one
	// DELETE, not one per match.
	var deletes atomic.Int64
	target, err := url.Parse(db.Server.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	counting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			deletes.Add(1)
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(counting.Close)
	if _, err := db.exec("delete", "--tagged", "tmp", "--confirm=yes", "--server", counting.URL); exitOf(err) != output.ExitUnauthorized {
		t.Errorf("writer filter delete via proxy: exit %d (%v), want 5", exitOf(err), err)
	}
	if n := deletes.Load(); n != 1 {
		t.Errorf("writer filter delete sent %d DELETE requests; want 1 (stop at the first refusal)", n)
	}

	db.useRole(t, "none")
	if _, err := db.exec("delete", "--id", "o-t1", "--confirm=yes"); exitOf(err) != output.ExitUnauthorized {
		t.Errorf("no token: exit %d (%v), want 5", exitOf(err), err)
	}
	if got := storedIDs(t, db); len(got) != 4 {
		t.Fatalf("unauthorized deletes removed objects: %v", got)
	}

	db.useRole(t, dpkmstest.RoleAdmin)
	if _, err := db.exec("delete", "--id", "o-t1", "--confirm=yes"); err != nil {
		t.Fatalf("admin delete: %v", err)
	}
	if got := storedIDs(t, db); slices.Contains(got, "o-t1") {
		t.Errorf("admin delete left o-t1: %v", got)
	}
}

func TestDeleteMissingIDIsNotFound(t *testing.T) {
	db := setupTestDB(t)
	_, err := db.exec("delete", "--id", "o-missing", "--confirm=yes")
	if exitOf(err) != output.ExitNotFound {
		t.Fatalf("exit %d (%v), want 3", exitOf(err), err)
	}
}

func TestDeleteUnreachableIsPrerequisite(t *testing.T) {
	db := setupTestDB(t, dpkmstest.Unreachable())
	_, err := db.exec("delete", "--id", "o-t1", "--confirm=yes")
	if exitOf(err) != output.ExitPrerequisite {
		t.Fatalf("exit %d (%v), want 70", exitOf(err), err)
	}
}

// TestDeleteNeverOpensLocalStore: with the config's storage path pointing
// somewhere new, delete still acts on the instance and creates no
// database there.
func TestDeleteNeverOpensLocalStore(t *testing.T) {
	db := setupTestDB(t)
	seedDeleteCorpus(t, db)
	local := pointStorageElsewhere(t, db)

	if _, err := db.exec("delete", "--id", "o-t1", "--confirm=yes"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := db.exec("delete", "--tagged", "tmp", "--dry-run"); err != nil {
		t.Fatalf("preview: %v", err)
	}
	assertNoLocalStore(t, local)
	if got := storedIDs(t, db); slices.Contains(got, "o-t1") {
		t.Errorf("instance still stores o-t1: %v", got)
	}
}

func TestDeleteNoFilterError(t *testing.T) {
	db := setupTestDB(t)
	_, err := db.exec("delete", "--confirm=yes")
	if exitOf(err) != output.ExitUsage {
		t.Errorf("no filter: exit %d (%v), want 2", exitOf(err), err)
	}
}

func TestDeleteHelp(t *testing.T) {
	out, err := executeCommand("delete", "--help")
	if err != nil {
		t.Fatalf("delete --help should succeed: %v", err)
	}
	for _, flag := range []string{"--id", "--tagged", "--mention", "--type", "--all"} {
		if !strings.Contains(out, flag) {
			t.Errorf("delete help should list flag %s", flag)
		}
	}
	// Bound but never applied before; removed rather than ported.
	for _, flag := range []string{"--index", "--hint", "--subtype"} {
		if strings.Contains(out, flag+" ") {
			t.Errorf("delete help still lists the dead flag %s", flag)
		}
	}
}

// TestDeleteTaggedIsOneLiteralTag: --tagged on delete never takes the list
// grammar of the read commands; a widening selector is refused before
// anything is previewed or removed.
func TestDeleteTaggedIsOneLiteralTag(t *testing.T) {
	for _, tag := range []string{"tmp,keep", "+tmp", "-tmp", "a, b", " +tmp", "\t-tmp"} {
		t.Run(tag, func(t *testing.T) {
			db := setupTestDB(t)
			seedDeleteCorpus(t, db)
			for _, extra := range [][]string{{"--confirm=yes"}, {"--dry-run"}} {
				args := append([]string{"delete", "--tagged", tag}, extra...)
				_, err := db.exec(args...)
				if err == nil || exitOf(err) != output.ExitUsage {
					t.Fatalf("%v: err = %v, want a usage error", args, err)
				}
			}
			if got := storedIDs(t, db); len(got) != 4 {
				t.Errorf("stored = %v, want all four untouched", got)
			}
		})
	}
}

func TestDeleteTaggedLabelWithSpaces(t *testing.T) {
	db := setupTestDB(t)
	seedDeleteCorpus(t, db)
	if _, err := db.exec("delete", "--tagged", "no such label", "--confirm=yes"); err != nil {
		t.Fatalf("literal spaced label: %v", err)
	}
	if got := storedIDs(t, db); len(got) != 4 {
		t.Errorf("stored = %v, want all four untouched", got)
	}
}

// deleteToken is the typed confirmation kit derives from the command path.
func deleteToken() string {
	h := sha256.Sum256([]byte("ctxt delete"))
	return hex.EncodeToString(h[:6])
}

// withTokenFlag registers --confirm-token on delete, as kit's gate does in a
// real run. These in-process runs bypass the gate, so the flag is absent.
func withTokenFlag(t *testing.T) {
	t.Helper()
	if deleteCmd.Flags().Lookup("confirm-token") == nil {
		deleteCmd.Flags().String("confirm-token", "", "typed confirmation")
	}
}

// TestDeleteDeclinedPromptFailsNonZero: with no token and no --confirm, an
// unanswered prompt deletes nothing and exits non-zero.
func TestDeleteDeclinedPromptFailsNonZero(t *testing.T) {
	db := setupTestDB(t)
	seedDeleteCorpus(t, db)
	out, err := db.exec("delete", "--id", "o-t1")
	if err == nil {
		t.Fatalf("declined delete exited 0:\n%s", out)
	}
	if got := exitOf(err); got != output.ExitConsentRefused {
		t.Errorf("exit = %d, want %d", got, output.ExitConsentRefused)
	}
	if len(storedIDs(t, db)) != 4 {
		t.Errorf("declined delete removed objects: %v", storedIDs(t, db))
	}
}

// TestDeleteTokenIsTheConfirmation: a valid --confirm-token authorizes the
// delete with no y/N prompt, even with stdin closed.
func TestDeleteTokenIsTheConfirmation(t *testing.T) {
	cases := map[string][]string{
		"id":     {"--id", "o-t1"},
		"tagged": {"--tagged", "tmp"},
		"source": {"--source-key", "no-such-source"},
	}
	for name, sel := range cases {
		t.Run(name, func(t *testing.T) {
			withTokenFlag(t)
			db := setupTestDB(t)
			seedDeleteCorpus(t, db)
			out, err := db.exec(append([]string{"delete", "--confirm-token=" + deleteToken()}, sel...)...)
			if err != nil {
				t.Fatalf("delete: %v\n%s", err, out)
			}
			if strings.Contains(out, "cancelled") || strings.Contains(out, "(y/N)") {
				t.Errorf("prompted despite a valid token: %q", out)
			}
			if name != "source" && len(storedIDs(t, db)) == 4 {
				t.Errorf("nothing deleted: %q", out)
			}
		})
	}
}
