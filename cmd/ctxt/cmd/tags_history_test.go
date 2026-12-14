package cmd

import (
	"context"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/console/output"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// seedTags stores three active objects tagged api/ux/design, so the
// counts are api 2, ux 2, design 1.
func seedTags(t *testing.T, db *testDB) {
	t.Helper()
	for id, labels := range map[string][]string{
		"tag-a": {"api", "ux"},
		"tag-b": {"api", "design"},
		"tag-c": {"ux"},
	} {
		tags := make([]storage.Tag, 0, len(labels))
		for _, l := range labels {
			tags = append(tags, storage.Tag{Label: l})
		}
		seedObj(t, db, &storage.KnowledgeObject{ID: id, Status: storage.ObjectStatusActive, RawContent: id, ContentHash: "sha256:" + id, Tags: tags})
	}
}

// tags --format json is the body GET /tags serves the same principal
// (canonical), owner and restricted, with and without --prefix and
// --limit.
func TestTagsCmd_Parity(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedTags(t, db)
	for _, role := range []string{dpkmstest.RoleAdmin, dpkmstest.RoleReader} {
		db.useRole(t, role)
		for _, c := range []struct {
			args  []string
			query string
		}{
			{nil, ""},
			{[]string{"--prefix", "U"}, "?prefix=U"},
			{[]string{"--limit", "1"}, "?limit=1"},
		} {
			cli, err := db.exec(append([]string{"tags", "--format", "json"}, c.args...)...)
			require.NoError(t, err, cli)
			assert.Equal(t, canonicalJSON(t, restBody(t, db, "/api/v1/tags"+c.query, role)), canonicalJSON(t, []byte(cli)), "%s %v", role, c.args)
		}
	}
}

// tags prints label and count, most objects first; a prefix with no
// match says so; --prefix-file reads the prefix, exclusive with
// --prefix; a refused parameter is a usage error (exit 2).
func TestTagsCmd_TextAndRefusals(t *testing.T) {
	db := setupTestDB(t)
	seedTags(t, db)

	out, err := db.exec("tags")
	require.NoError(t, err, out)
	assert.Regexp(t, `(?s)Label.*Count.*api\s+\S+\s+2\s.*ux\s+\S+\s+2\s.*design\s+\S+\s+1\s`, out)

	out, err = db.exec("tags", "--prefix", "zz")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No tags.")

	f := tempText(t, "prefix.txt", "des\n")
	out, err = db.exec("tags", "--prefix-file", f, "--format", "json")
	require.NoError(t, err, out)
	assert.JSONEq(t, `{"data":[{"label":"design","count":1}]}`, out)

	_, err = db.exec("tags", "--prefix-file", f, "--prefix", "a")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
	_, err = db.exec("tags", "--limit", "0")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
	_, err = db.exec("tags", "--prefix", "")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
	_, err = db.exec("tags", "extra")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
}

var historyClock = time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)

// seedHistory stores two of the owner's searches (one under profile
// work) and one of the reader's.
func seedHistory(t *testing.T, db *testDB) {
	t.Helper()
	ctx := context.Background()
	for i, e := range []storage.SearchHistoryEntry{
		{ID: "sh_own1", Query: "otters holding hands", ProfileID: "work", StrategiesUsed: "fts", ResultCount: 3, OwnerPrincipal: storage.OwnerPrincipal},
		{ID: "sh_own2", Query: "burn rate", StrategiesUsed: "fts,vector", ResultCount: 1, OwnerPrincipal: storage.OwnerPrincipal},
		{ID: "sh_rdr1", Query: "reader query", ResultCount: 0, OwnerPrincipal: dpkmstest.PrincipalReader},
	} {
		e.SearchedAt = historyClock.Add(time.Duration(i) * time.Minute)
		require.NoError(t, db.Driver.SearchHistory().Append(ctx, &e))
	}
}

// history list --format json is the body GET /search-history serves
// the same principal (canonical): the owner and the reader each get
// what the instance answers them, with and without --profile-id,
// --limit and --offset.
func TestHistoryListCmd_Parity(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedHistory(t, db)
	for _, role := range []string{dpkmstest.RoleAdmin, dpkmstest.RoleReader} {
		db.useRole(t, role)
		for _, c := range []struct {
			args  []string
			query string
		}{
			{nil, ""},
			{[]string{"--profile-id", "work"}, "?profile_id=work"},
			{[]string{"--limit", "1", "--offset", "1"}, "?limit=1&offset=1"},
		} {
			cli, err := db.exec(append([]string{"history", "list", "--format", "json"}, c.args...)...)
			require.NoError(t, err, cli)
			assert.Equal(t, canonicalJSON(t, restBody(t, db, "/api/v1/search-history"+c.query, role)), canonicalJSON(t, []byte(cli)), "%s %v", role, c.args)
		}
	}

	db.useRole(t, dpkmstest.RoleReader)
	out, err := db.exec("history", "list", "--format", "json")
	require.NoError(t, err, out)
	assert.NotContains(t, out, "otters holding hands", "the owner's searches reach the reader")
}

// history list prints one row per search, newest first; an empty
// history says so; a bad --limit or --offset is a usage error.
func TestHistoryListCmd_Text(t *testing.T) {
	db := setupTestDB(t)
	out, err := db.exec("history", "list")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No search history.")

	seedHistory(t, db)
	out, err = db.exec("history", "list")
	require.NoError(t, err, out)
	assert.Regexp(t, `(?s)Query.*reader query.*burn rate.*otters holding hands`, out)
	assert.Contains(t, out, "work")

	_, err = db.exec("history", "list", "--limit", "0")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
	_, err = db.exec("history", "list", "--offset", "-1")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
}

// historyIDs lists the ids the instance still holds.
func historyIDs(t *testing.T, db *testDB) []string {
	t.Helper()
	got, err := db.Driver.SearchHistory().List(context.Background(), storage.SearchHistoryFilter{Limit: 100})
	require.NoError(t, err)
	ids := make([]string, 0, len(got))
	for _, e := range got {
		ids = append(ids, e.ID)
	}
	return ids
}

// history clear removes what DELETE /search-history removes for the
// same principal and query: the CLI and REST each run on an identically
// seeded instance, with and without --profile-id, and leave the same
// searches behind. The JSON and text answers say what was cleared.
func TestHistoryClearCmd_Parity(t *testing.T) {
	for _, c := range []struct {
		args  []string
		query string
	}{
		{nil, ""},
		{[]string{"--profile-id", "work"}, "?profile_id=work"},
	} {
		rest := setupTestDB(t, dpkmstest.WithKeys())
		seedHistory(t, rest)
		resp := rest.Server.Request(t, http.MethodDelete, "/api/v1/search-history"+c.query, dpkmstest.RoleAdmin, nil)
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		require.Equal(t, http.StatusNoContent, resp.StatusCode)

		cli := setupTestDB(t, dpkmstest.WithKeys())
		seedHistory(t, cli)
		out, err := cli.exec(append([]string{"history", "clear", "--format", "json"}, c.args...)...)
		require.NoError(t, err, out)
		assert.ElementsMatch(t, historyIDs(t, rest), historyIDs(t, cli), "%v", c.args)
		if c.query == "" {
			assert.JSONEq(t, `{"cleared":true}`, out)
		} else {
			assert.JSONEq(t, `{"cleared":true,"profile_id":"work"}`, out)
		}
	}

}

// The owner's history clear removes every principal's searches, the
// reader's included, and the text answer says so: with --profile-id
// that profile's searches of every principal, otherwise all of them.
func TestHistoryClearCmd_OwnerClearsEveryPrincipal(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	require.NoError(t, db.Driver.SearchHistory().Append(context.Background(), &storage.SearchHistoryEntry{
		ID: "sh_rdr2", Query: "reader work query", ProfileID: "work", OwnerPrincipal: dpkmstest.PrincipalReader, SearchedAt: historyClock,
	}))
	seedHistory(t, db)

	out, err := db.exec("history", "clear", "--profile-id", "work")
	require.NoError(t, err, out)
	assert.Equal(t, "Cleared every principal's recorded searches under profile work on this instance.\n", out)
	assert.ElementsMatch(t, []string{"sh_own2", "sh_rdr1"}, historyIDs(t, db))

	out, err = db.exec("history", "clear")
	require.NoError(t, err, out)
	assert.Equal(t, "Cleared all recorded searches on this instance, every principal's.\n", out)
	assert.Empty(t, historyIDs(t, db))
}

// historyClearer is a principal other than the owner that holds
// delete:searches; its key carries scopes when given, its role's
// otherwise.
func historyClearer(t *testing.T, db *testDB, scopes ...authn.Scope) {
	t.Helper()
	ctx := context.Background()
	const id = "test-clearer"
	require.NoError(t, db.Driver.Auth().Principals().Create(ctx, &storage.Principal{
		ID: id, Kind: storage.PrincipalKindPerson, DisplayName: "Clearer", Roles: []string{authn.RoleAdmin},
	}))
	sharingtest.GrantEverything(t, db.Driver, id)
	secret, _, err := authn.NewKeysOver(db.Driver.Auth(), nil).Mint(ctx, authn.MintKey{PrincipalID: id, Name: "clearer", Scopes: scopes})
	require.NoError(t, err)
	db.useToken(t, secret)
	require.NoError(t, db.Driver.SearchHistory().Append(ctx, &storage.SearchHistoryEntry{
		ID: "sh_clr1", Query: "clearer query", OwnerPrincipal: id, SearchedAt: historyClock,
	}))
}

// Any other principal's history clear removes its own searches only,
// and the text answer says it was its own. A key that cannot ask who
// it acts for (no read:system) gets an answer naming both cases.
func TestHistoryClearCmd_OtherPrincipalClearsItsOwn(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedHistory(t, db)
	historyClearer(t, db)
	out, err := db.exec("history", "clear")
	require.NoError(t, err, out)
	assert.Equal(t, "Cleared your own recorded searches.\n", out)
	assert.ElementsMatch(t, []string{"sh_own1", "sh_own2", "sh_rdr1"}, historyIDs(t, db))

	db = setupTestDB(t, dpkmstest.WithKeys())
	seedHistory(t, db)
	historyClearer(t, db, authn.ScopeDeleteSearches)
	out, err = db.exec("history", "clear", "--profile-id", "work")
	require.NoError(t, err, out)
	assert.Equal(t, "Cleared the recorded searches under profile work: every principal's if this key acts for the owner, its own otherwise.\n", out)
}

// The help names what clear removes for the owner and for anyone else;
// none of it reads as if the owner's clear stayed within its own
// searches.
func TestHistoryCmds_HelpNamesWhoseSearches(t *testing.T) {
	for _, c := range []*cobra.Command{historyCmd, historyClearCmd} {
		text := c.Short + "\n" + c.Long
		assert.Contains(t, text, "every principal's", c.Name())
		assert.NotContains(t, text, "your own", c.Name())
		assert.NotContains(t, text, "your search history", c.Name())
	}
	assert.NotContains(t, historyCmd.Short, "your")
}

// history clear as another principal answers as DELETE /search-history
// answers it: the reader's and the writer's keys hold no
// delete:searches, so both are refused (403, exit 5) and nothing is
// removed.
func TestHistoryClearCmd_Restricted(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedHistory(t, db)
	for _, role := range []string{dpkmstest.RoleReader, dpkmstest.RoleWriter} {
		resp := db.Server.Request(t, http.MethodDelete, "/api/v1/search-history", role, nil)
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		require.Equal(t, http.StatusForbidden, resp.StatusCode, role)

		db.useRole(t, role)
		_, err := db.exec("history", "clear")
		assert.Equal(t, output.ExitUnauthorized, ExitCodeFor(err), "%s: %v", role, err)
		assert.ElementsMatch(t, []string{"sh_own1", "sh_own2", "sh_rdr1"}, historyIDs(t, db), role)
	}
}

// history clear is destructive and goes through the confirmation gate
// as inbox clear does: refused until --confirm-token echoes the token
// the refusal prints. history list and tags only read.
func TestHistoryCmds_SideEffects(t *testing.T) {
	c, _, err := rootCmd.Find([]string{"history", "clear"})
	require.NoError(t, err)
	assert.Equal(t, "destructive", c.Annotations["kit/side-effect"])
	assert.NotEmpty(t, c.Annotations["kit/destructive-token"], "clear asks for the typed token")

	c, _, err = rootCmd.Find([]string{"history", "list"})
	require.NoError(t, err)
	assert.Equal(t, "read", c.Annotations["kit/side-effect"])
	c, _, err = rootCmd.Find([]string{"tags"})
	require.NoError(t, err)
	assert.Equal(t, "read", c.Annotations["kit/side-effect"])
}
