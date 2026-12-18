package cmd

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	uri "hop.top/cite/scheme"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/mentions"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// stClock is the stance corpus's first creation time.
var stClock = time.Date(2026, 2, 1, 9, 0, 0, 0, time.UTC)

// stByCanary is the principal recorded on the corpus's stance changes;
// it must never reach a restricted principal.
const stByCanary = "ST-STANCE-BY-CANARY"

// seedStanceCorpus stores four active notes mentioning @acme.api,
// created an hour apart, oldest first: st-dis (disagree), st-none (no
// stance), st-agree (agree), st-lean (lean-agree), plus the entity.
func seedStanceCorpus(t *testing.T, db *testDB) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, db.Driver.Entities().Upsert(ctx, &storage.Entity{Slug: "acme/api", Title: "Acme API", CreatedAt: stClock, UpdatedAt: stClock}))
	u, ok := mentions.Parse("@acme.api")
	require.True(t, ok)
	for i, s := range []struct {
		id     string
		stance *storage.Stance
	}{
		{"st-dis", storage.StancePtr(storage.StanceDisagree)},
		{"st-none", nil},
		{"st-agree", storage.StancePtr(storage.StanceAgree)},
		{"st-lean", storage.StancePtr(storage.StanceLeanAgree)},
	} {
		at := stClock.Add(time.Duration(i) * time.Hour)
		obj := &storage.KnowledgeObject{
			ID: s.id, Type: "note", RawContent: "stance corpus " + s.id, TextContent: "stance corpus " + s.id,
			ContentHash: "sha256:" + s.id, Summaries: []string{"About " + s.id},
			Status: storage.ObjectStatusActive, CreatedAt: at, UpdatedAt: at,
		}
		require.NoError(t, db.Driver.Objects().Create(ctx, obj))
		for _, e := range storage.MentionEdges(obj, []uri.URI{u}, true, at) {
			require.NoError(t, db.Driver.Edges().Create(ctx, e))
		}
		if s.stance != nil {
			_, err := db.Driver.Objects().SetStance(ctx, s.id, storage.StanceUpdate{Next: s.stance, By: stByCanary, At: at})
			require.NoError(t, err)
		}
	}
}

// restAnswer issues method path as role and returns the status and body.
func restAnswer(t *testing.T, db *testDB, method, path, role string) (int, []byte) {
	t.Helper()
	resp := db.Server.Request(t, method, path, role, nil)
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, b
}

// errCode is the dpkms error code a failed command carries.
func errCode(t *testing.T, err error) string {
	t.Helper()
	require.Error(t, err)
	var e *output.Error
	require.ErrorAs(t, err, &e)
	return e.Message
}

// edit --stance sets the owner's stance, --clear-stance clears it, each
// change kept in the history; the text names the field and the new
// version.
func TestEditCmd_Stance(t *testing.T) {
	db := setupTestDB(t)
	seedStanceCorpus(t, db)

	out, err := db.exec("edit", "st-none", "--stance", "lean-disagree")
	require.NoError(t, err, out)
	assert.Contains(t, out, "Updated st-none")
	assert.Contains(t, out, "stance: lean-disagree")
	obj := storedObj(t, db, "st-none")
	require.NotNil(t, obj.Stance)
	assert.Equal(t, storage.StanceLeanDisagree, *obj.Stance)
	assert.Contains(t, out, "version: "+vstr(obj.Version))

	out, err = db.exec("edit", "st-none", "--clear-stance")
	require.NoError(t, err, out)
	assert.Contains(t, out, "stance: (cleared)")
	assert.Nil(t, storedObj(t, db, "st-none").Stance)
	hist, err := db.Driver.Objects().StanceHistory(context.Background(), "st-none")
	require.NoError(t, err)
	assert.Len(t, hist, 2)
}

// Refused before any request: a stance outside the set, --stance with
// --clear-stance, --if-version below 1, --if-version with nothing to
// change. Nothing is written.
func TestEditCmd_StanceRefusals(t *testing.T) {
	db := setupTestDB(t)
	seedStanceCorpus(t, db)
	before := storedObj(t, db, "st-agree").Version
	for name, args := range map[string][]string{
		"unknown stance":      {"--stance", "maybe"},
		"stance and clear":    {"--stance", "agree", "--clear-stance"},
		"zero if-version":     {"--stance", "neutral", "--if-version", "0"},
		"negative if-version": {"--stance", "neutral", "--if-version", "-2"},
		"if-version alone":    {"--if-version", "1"},
	} {
		_, err := db.exec(append([]string{"edit", "st-agree"}, args...)...)
		assert.Equal(t, output.ExitUsage, exitOf(err), "%s: %v", name, err)
	}
	obj := storedObj(t, db, "st-agree")
	assert.Equal(t, before, obj.Version, "a refused edit wrote")
	assert.Equal(t, storage.StanceAgree, *obj.Stance)
}

// The stance is the owner's: a restricted writer's --stance and
// --clear-stance are refused (403 OWNER_ONLY_FIELD, exit 5) and nothing
// is written; its other edits still apply.
func TestEditCmd_StanceOwnerOnly(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedStanceCorpus(t, db)
	db.useRole(t, dpkmstest.RoleWriter)
	for _, args := range [][]string{{"--stance", "neutral"}, {"--clear-stance"}, {"--stance", "neutral", "--title", "x"}} {
		_, err := db.exec(append([]string{"edit", "st-agree"}, args...)...)
		assert.Equal(t, output.ExitUnauthorized, exitOf(err), "%v: %v", args, err)
		assert.Contains(t, errCode(t, err), "OWNER_ONLY_FIELD")
	}
	obj := storedObj(t, db, "st-agree")
	assert.Equal(t, storage.StanceAgree, *obj.Stance)
	assert.Equal(t, []string{"About st-agree"}, obj.Summaries)
}

// --if-version applies the edit only at that version: a stale one exits
// 4 (412) and writes nothing; the current one applies.
func TestEditCmd_IfVersion(t *testing.T) {
	db := setupTestDB(t)
	seedStanceCorpus(t, db)
	v := storedObj(t, db, "st-dis").Version

	_, err := db.exec("edit", "st-dis", "--stance", "neutral", "--if-version", vstr(v+1))
	assert.Equal(t, output.ExitConflict, exitOf(err), "%v", err)
	assert.Equal(t, storage.StanceDisagree, *storedObj(t, db, "st-dis").Stance)

	out, err := db.exec("edit", "st-dis", "--stance", "neutral", "--if-version", vstr(v))
	require.NoError(t, err, out)
	obj := storedObj(t, db, "st-dis")
	assert.Equal(t, storage.StanceNeutral, *obj.Stance)
	assert.Equal(t, v+1, obj.Version)
}

// edit --format json is the object PATCH answers, which a GET of the
// object then serves the same principal byte for byte (canonical).
func TestEditCmd_Parity(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedStanceCorpus(t, db)
	for _, c := range []struct {
		role string
		args []string
	}{
		{dpkmstest.RoleAdmin, []string{"--stance", "agree"}},
		{dpkmstest.RoleWriter, []string{"--subtype", "memo"}},
	} {
		db.useRole(t, c.role)
		cli, err := db.exec(append([]string{"edit", "st-lean", "--format", "json"}, c.args...)...)
		require.NoError(t, err, cli)
		_, rest := restAnswer(t, db, http.MethodGet, "/api/v1/objects/st-lean", c.role)
		assert.Equal(t, canonicalJSON(t, rest), canonicalJSON(t, []byte(cli)), c.role)
	}
}

// show prints the version and, for the owner, the stance; show
// --format json is the served object. A restricted principal's JSON and
// text carry no stance, stance history or who changed it (nor a
// version: the instance serves it none).
func TestShowCmd_VersionStanceAndParity(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedStanceCorpus(t, db)
	v := storedObj(t, db, "st-agree").Version

	db.useRole(t, dpkmstest.RoleAdmin)
	text, err := db.exec("show", "st-agree")
	require.NoError(t, err, text)
	assert.Contains(t, text, "Version:   "+vstr(v))
	assert.Contains(t, text, "Stance:    agree")

	for _, role := range []string{dpkmstest.RoleAdmin, dpkmstest.RoleReader} {
		db.useRole(t, role)
		cli, err := db.exec("show", "st-agree", "--format", "json")
		require.NoError(t, err, cli)
		_, rest := restAnswer(t, db, http.MethodGet, "/api/v1/objects/st-agree", role)
		assert.Equal(t, canonicalJSON(t, rest), canonicalJSON(t, []byte(cli)), role)
	}

	js, err := db.exec("show", "st-agree", "--format", "json")
	require.NoError(t, err, js)
	var keys map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(js), &keys))
	assert.NotContains(t, keys, "stance")
	assert.NotContains(t, keys, "stance_history")
	text, err = db.exec("show", "st-agree")
	require.NoError(t, err, text)
	assert.NotContains(t, js, `"agree"`)
	for _, out := range []string{js, text} {
		assert.NotContains(t, out, stByCanary)
	}
	assert.NotContains(t, text, "Stance")
}

// list --sort stance orders agree to disagree, objects without a stance
// last; --dir desc reverses the stances. --format json carries the
// objects GET /objects serves, in its order.
func TestListCmd_SortStance(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedStanceCorpus(t, db)
	db.useRole(t, dpkmstest.RoleAdmin)

	assert.Equal(t, []string{"st-agree", "st-lean", "st-dis", "st-none"}, listIDs(t, db, "--sort", "stance"))
	assert.Equal(t, []string{"st-dis", "st-lean", "st-agree", "st-none"}, listIDs(t, db, "--sort", "stance", "--dir", "desc"))

	cli, err := db.exec("list", "--sort", "stance", "--format", "json")
	require.NoError(t, err, cli)
	var doc struct {
		Objects json.RawMessage `json:"objects"`
		Total   int             `json:"total"`
	}
	require.NoError(t, json.Unmarshal([]byte(cli), &doc))
	_, rest := restAnswer(t, db, http.MethodGet, "/api/v1/objects?limit=50&sort=stance", dpkmstest.RoleAdmin)
	var served struct {
		Data  json.RawMessage `json:"data"`
		Total int             `json:"total"`
	}
	require.NoError(t, json.Unmarshal(rest, &served))
	assert.Equal(t, canonicalJSON(t, served.Data), canonicalJSON(t, doc.Objects))
	assert.Equal(t, served.Total, doc.Total)
}

// The stance order is the owner's: a restricted principal's --sort
// stance is refused (400 OWNER_ONLY_SORT, exit 2), as the route refuses
// it; its plain list carries no stance.
func TestListCmd_SortStanceOwnerOnly(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedStanceCorpus(t, db)
	db.useRole(t, dpkmstest.RoleReader)

	_, err := db.exec("list", "--sort", "stance")
	assert.Equal(t, output.ExitUsage, exitOf(err), "%v", err)
	assert.Contains(t, errCode(t, err), "OWNER_ONLY_SORT")
	status, _ := restAnswer(t, db, http.MethodGet, "/api/v1/objects?sort=stance", dpkmstest.RoleReader)
	assert.Equal(t, http.StatusBadRequest, status)

	js, err := db.exec("list", "--format", "json")
	require.NoError(t, err, js)
	assert.NotContains(t, js, `"stance":`)
	assert.NotContains(t, js, `"stance_history":`)
	assert.NotContains(t, js, stByCanary)
}

// list --facets renders the stance counts for the owner (text and
// JSON); its facets and stance_facets are the data and stance GET
// /objects/facets serves. A restricted principal gets the type counts
// only, in JSON and text.
func TestListCmd_FacetsStance(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedStanceCorpus(t, db)

	db.useRole(t, dpkmstest.RoleAdmin)
	text, err := db.exec("list", "--facets")
	require.NoError(t, err, text)
	assert.Contains(t, text, "Facets (stance):")
	assert.Regexp(t, `agree\s+1`, text)
	assert.Regexp(t, `lean-agree\s+1`, text)
	assert.Regexp(t, `neutral\s+0`, text)

	for _, role := range []string{dpkmstest.RoleAdmin, dpkmstest.RoleReader} {
		db.useRole(t, role)
		cli, err := db.exec("list", "--facets", "--format", "json")
		require.NoError(t, err, cli)
		var doc map[string]json.RawMessage
		require.NoError(t, json.Unmarshal([]byte(cli), &doc))
		_, rest := restAnswer(t, db, http.MethodGet, "/api/v1/objects/facets", role)
		var served map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(rest, &served))
		assert.Equal(t, canonicalJSON(t, served["data"]), canonicalJSON(t, doc["facets"]), role)
		if role == dpkmstest.RoleAdmin {
			require.Contains(t, served, "stance")
			assert.Equal(t, canonicalJSON(t, served["stance"]), canonicalJSON(t, doc["stance_facets"]))
		} else {
			assert.NotContains(t, served, "stance")
			assert.NotContains(t, doc, "stance_facets")
		}
	}

	text, err = db.exec("list", "--facets")
	require.NoError(t, err, text)
	assert.Contains(t, text, "Facets (metadata type):")
	assert.NotContains(t, text, "Facets (stance)")
	assert.NotRegexp(t, `lean-agree|neutral|disagree\s`, text)
}

// historyCount is the number of search history entries the instance
// holds.
func historyCount(t *testing.T, db *testDB) int {
	t.Helper()
	got, err := db.Driver.SearchHistory().List(context.Background(), storage.SearchHistoryFilter{Limit: 100})
	require.NoError(t, err)
	return len(got)
}

// --no-history keeps list --q and find out of the search history;
// without it each is recorded. --no-history without --q is a usage
// error: a plain list records nothing anyway.
func TestNoHistoryCmd(t *testing.T) {
	db := setupTestDB(t)
	seedStanceCorpus(t, db)

	out, err := db.exec("list", "--q", "type==note", "--no-history")
	require.NoError(t, err, out)
	assert.Contains(t, out, "st-agree")
	out, err = db.exec("find", "corpus", "--fts", "--no-history")
	require.NoError(t, err, out)
	assert.Equal(t, 0, historyCount(t, db))

	_, err = db.exec("list", "--q", "type==note")
	require.NoError(t, err)
	_, err = db.exec("find", "corpus", "--fts")
	require.NoError(t, err)
	assert.Equal(t, 2, historyCount(t, db))

	_, err = db.exec("list", "--no-history")
	assert.Equal(t, output.ExitUsage, exitOf(err), "%v", err)
}

// list --q --format json carries the objects and total GET /search
// serves the same principal.
func TestListQueryCmd_Parity(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedStanceCorpus(t, db)
	for _, role := range []string{dpkmstest.RoleAdmin, dpkmstest.RoleReader} {
		db.useRole(t, role)
		cli, err := db.exec("list", "--q", "type==note", "--no-history", "--format", "json")
		require.NoError(t, err, cli)
		var doc struct {
			Objects json.RawMessage `json:"objects"`
			Total   int             `json:"total"`
		}
		require.NoError(t, json.Unmarshal([]byte(cli), &doc))
		_, rest := restAnswer(t, db, http.MethodGet, "/api/v1/search?q=type%3D%3Dnote&limit=50&offset=0&history=false", role)
		var served struct {
			Data  json.RawMessage `json:"data"`
			Total int             `json:"total"`
		}
		require.NoError(t, json.Unmarshal(rest, &served))
		assert.Equal(t, canonicalJSON(t, served.Data), canonicalJSON(t, doc.Objects), role)
		assert.Equal(t, served.Total, doc.Total, role)
		if role == dpkmstest.RoleReader {
			assert.NotContains(t, cli, `"stance":`)
			assert.NotContains(t, cli, `"stance_history":`)
			assert.NotContains(t, cli, stByCanary)
		}
	}
}

// entity stance prints the owner's spread: --format json is the body GET
// /entities/{slug}/stance serves, byte for byte (canonical); the text
// names every stance with its count. --profile narrows it.
func TestEntityStanceCmd(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedStanceCorpus(t, db)
	db.useRole(t, dpkmstest.RoleAdmin)

	cli, err := db.exec("entity", "stance", "acme.api", "--format", "json")
	require.NoError(t, err, cli)
	status, rest := restAnswer(t, db, http.MethodGet, "/api/v1/entities/acme.api/stance", dpkmstest.RoleAdmin)
	require.Equal(t, http.StatusOK, status, "%s", rest)
	assert.Equal(t, canonicalJSON(t, rest), canonicalJSON(t, []byte(cli)))
	assert.JSONEq(t, `{"total":4,"by_stance":{"agree":1,"lean-agree":1,"neutral":0,"lean-disagree":0,"disagree":1,"none":1}}`, cli)

	text, err := db.exec("entity", "stance", "acme.api")
	require.NoError(t, err, text)
	for _, re := range []string{`agree\s+1`, `lean-agree\s+1`, `neutral\s+0`, `lean-disagree\s+0`, `disagree\s+1`, `none\s+1`, `Total\s+4`} {
		assert.Regexp(t, re, text)
	}

	cli, err = db.exec("entity", "stance", "acme.api", "--profile", "nobody", "--format", "json")
	require.NoError(t, err, cli)
	_, rest = restAnswer(t, db, http.MethodGet, "/api/v1/entities/acme.api/stance?profile=nobody", dpkmstest.RoleAdmin)
	assert.Equal(t, canonicalJSON(t, rest), canonicalJSON(t, []byte(cli)))
	assert.Contains(t, cli, `"total": 0`)
}

// A restricted principal is refused through the CLI as over REST: 403
// OWNER_ONLY_FIELD (exit 5), no counts printed. An unknown entity exits
// 3; a missing slug is a usage error.
func TestEntityStanceCmd_Refusals(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedStanceCorpus(t, db)

	db.useRole(t, dpkmstest.RoleReader)
	out, err := db.exec("entity", "stance", "acme.api", "--format", "json")
	assert.Equal(t, output.ExitUnauthorized, exitOf(err), "%v", err)
	assert.Contains(t, errCode(t, err), "OWNER_ONLY_FIELD")
	assert.NotContains(t, out, "by_stance")
	status, rest := restAnswer(t, db, http.MethodGet, "/api/v1/entities/acme.api/stance", dpkmstest.RoleReader)
	assert.Equal(t, http.StatusForbidden, status)
	assert.Contains(t, string(rest), "OWNER_ONLY_FIELD")

	db.useRole(t, dpkmstest.RoleAdmin)
	_, err = db.exec("entity", "stance", "acme.nothing")
	assert.Equal(t, output.ExitNotFound, exitOf(err), "%v", err)
	_, err = db.exec("entity", "stance")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
}

// The owner's entity stance and edit --stance JSON are recorded as one
// extra fixture per route contract (<contract>.cli-owner.json), so make
// eva checks the CLI's output too. A restricted principal is refused on
// both, so neither has a restricted fixture.
func TestStanceCLIEvaFixtures(t *testing.T) {
	db := setupTestDB(t)
	seedStanceCorpus(t, db)
	out, stderr, err := db.execIO(t, "", "entity", "stance", "acme.api", "--format", "json")
	require.NoError(t, err, out+stderr)
	checkCLIFixture(t, "entity-stance.cli-owner.json", out)
	out, stderr, err = db.execIO(t, "", "edit", "st-lean", "--stance", "neutral", "--format", "json")
	require.NoError(t, err, out+stderr)
	checkCLIFixture(t, "objects-patch.cli-owner.json", out)
}

// stats prints the job replays; job status and job list show each
// job's replay count.
func TestStatsAndJobsShowReplays(t *testing.T) {
	db := setupTestDB(t)
	seedJob(t, db, "job_replayed", "analyze", "text.short", storage.JobFailed)
	moved, err := db.Driver.Jobs().Replay(context.Background(), "job_replayed", "")
	require.NoError(t, err)
	require.True(t, moved)

	out, err := db.exec("stats")
	require.NoError(t, err, out)
	assert.Regexp(t, `replays: 1`, out)

	out, err = db.exec("job", "status", "job_replayed")
	require.NoError(t, err, out)
	assert.Contains(t, out, "Replays:    1")

	out, err = db.exec("job", "list")
	require.NoError(t, err, out)
	assert.True(t, strings.Contains(out, "Replays"), out)
	out, err = db.exec("job", "list", "--format", "csv")
	require.NoError(t, err, out)
	assert.Contains(t, out, "Replays")
}

// vstr is a version as the CLI prints and takes it.
func vstr(n int64) string { return strconv.FormatInt(n, 10) }
