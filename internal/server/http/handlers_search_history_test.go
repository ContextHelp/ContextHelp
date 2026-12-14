package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListSearchHistory_Empty(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/v1/search-history")
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	var out struct {
		Data []*storage.SearchHistoryEntry `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	assert.Empty(t, out.Data)
}

func TestListSearchHistory_WithEntries(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	ctx := ownerCtx()
	for i := 0; i < 3; i++ {
		require.NoError(t, ts.svc.AppendSearchHistory(ctx, "query", "prof_hist", "fts", i))
	}

	resp, err := http.Get(ts.URL + "/api/v1/search-history?profile_id=prof_hist")
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	var out struct {
		Data []*storage.SearchHistoryEntry `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	assert.Len(t, out.Data, 3)
}

func TestClearSearchHistory(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	ctx := ownerCtx()
	require.NoError(t, ts.svc.AppendSearchHistory(ctx, "q", "prof_clear", "fts", 1))

	req, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/search-history?profile_id=prof_clear", nil)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)

	resp, err = http.Get(ts.URL + "/api/v1/search-history?profile_id=prof_clear")
	require.NoError(t, err)
	defer resp.Body.Close()

	var out struct {
		Data []*storage.SearchHistoryEntry `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	assert.Empty(t, out.Data)
}

// Without profile_id the caller's whole history is cleared, entries
// recorded with no profile (ctxt find without --profile) included.
func TestClearSearchHistory_AllProfiles(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	ctx := ownerCtx()
	require.NoError(t, ts.svc.AppendSearchHistory(ctx, "q1", "", "fts", 1))
	require.NoError(t, ts.svc.AppendSearchHistory(ctx, "q2", "work", "fts", 1))

	req, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/search-history", nil)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)

	left, err := ts.svc.ListSearchHistory(ctx, storage.SearchHistoryFilter{})
	require.NoError(t, err)
	assert.Empty(t, left)
}

// seedPrincipalHistory records one owner search and one of another
// principal's, both under profile work, straight into the driver.
func seedPrincipalHistory(t *testing.T, ts *testServerBundle) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	for _, e := range []storage.SearchHistoryEntry{
		{ID: "sh_owner", Query: "q", ProfileID: "work", SearchedAt: now},
		{ID: "sh_guest", Query: "q", ProfileID: "work", OwnerPrincipal: "prn_guest", SearchedAt: now},
	} {
		e := e
		require.NoError(t, ts.svc.Store(ownerCtx()).SearchHistory().Append(context.Background(), &e))
	}
}

func deleteHistory(t *testing.T, ts *testServerBundle, query string) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/search-history"+query, nil)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	return resp.StatusCode
}

func historyIDsLeft(t *testing.T, ts *testServerBundle) []string {
	t.Helper()
	all, err := ts.svc.Store(ownerCtx()).SearchHistory().List(context.Background(), storage.SearchHistoryFilter{})
	require.NoError(t, err)
	ids := make([]string, 0, len(all))
	for _, e := range all {
		ids = append(ids, e.ID)
	}
	return ids
}

// The owner's DELETE removes the owner's own searches only, with and
// without profile_id, and all_principals=false is the same clear.
func TestClearSearchHistory_OwnerLeavesOtherPrincipals(t *testing.T) {
	for _, query := range []string{"", "?profile_id=work", "?all_principals=false"} {
		ts := newTestServerBundle(t)
		seedPrincipalHistory(t, ts)
		require.Equal(t, http.StatusNoContent, deleteHistory(t, ts, query), query)
		assert.Equal(t, []string{"sh_guest"}, historyIDsLeft(t, ts), query)
		ts.Close()
	}
}

// all_principals=true removes every principal's searches, one profile's
// with profile_id.
func TestClearSearchHistory_AllPrincipals(t *testing.T) {
	for _, query := range []string{"?all_principals=true", "?all_principals=true&profile_id=work"} {
		ts := newTestServerBundle(t)
		seedPrincipalHistory(t, ts)
		require.Equal(t, http.StatusNoContent, deleteHistory(t, ts, query), query)
		assert.Empty(t, historyIDsLeft(t, ts), query)
		ts.Close()
	}
}

// An all_principals value that is not a boolean is 400 and clears nothing.
func TestClearSearchHistory_AllPrincipalsInvalid(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	seedPrincipalHistory(t, ts)
	for _, v := range []string{"", "yes", "TRUE"} {
		assert.Equal(t, http.StatusBadRequest, deleteHistory(t, ts, "?all_principals="+v), v)
	}
	assert.Len(t, historyIDsLeft(t, ts), 2)
}

// A search through /search is recorded and listable through /search-history.
func TestSearch_RecordsHistory(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	for i := 0; i < 2; i++ {
		resp, err := http.Get(ts.URL + "/api/v1/search?q=type==article&profile=prof_rec")
		require.NoError(t, err)
		resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode)
	}

	resp, err := http.Get(ts.URL + "/api/v1/search-history?profile_id=prof_rec")
	require.NoError(t, err)
	defer resp.Body.Close()
	var out struct {
		Data []*storage.SearchHistoryEntry `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	require.Len(t, out.Data, 2, "repeated identical queries are separate entries")
	assert.Equal(t, "type==article", out.Data[0].Query)
	assert.Equal(t, "rsql", out.Data[0].StrategiesUsed, "GET /search runs an RSQL query")
}

// search.history.enabled=false: GET /search answers and records nothing.
func TestSearch_HistoryDisabled(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	ts.svc.Cfg.Search.History.Enabled = false

	resp, err := http.Get(ts.URL + "/api/v1/search?q=type==article&profile=prof_off")
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	resp, err = http.Get(ts.URL + "/api/v1/search-history?profile_id=prof_off")
	require.NoError(t, err)
	defer resp.Body.Close()
	var out struct {
		Data []*storage.SearchHistoryEntry `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	assert.Empty(t, out.Data)
}

// POST /find is a person's search and is recorded, under the mode that ran.
func TestFindHandler_RecordsHistory(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	body := strings.NewReader(`{"query":"hello","mode":"fts","profile":"prof_find"}`)
	resp, err := http.Post(ts.URL+"/api/v1/find", "application/json", body)
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	got, err := ts.svc.ListSearchHistory(ownerCtx(), storage.SearchHistoryFilter{ProfileID: "prof_find"})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "fts", got[0].StrategiesUsed)
}

// history=false: GET /search answers and records nothing; history=true
// records as the default does.
func TestSearch_HistoryOptOut(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	for _, q := range []string{"history=false", "history=true"} {
		resp, err := http.Get(ts.URL + "/api/v1/search?q=type==article&profile=prof_opt&" + q)
		require.NoError(t, err)
		resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode, q)
	}

	got, err := ts.svc.ListSearchHistory(ownerCtx(), storage.SearchHistoryFilter{ProfileID: "prof_opt"})
	require.NoError(t, err)
	require.Len(t, got, 1, "only the history=true search is recorded")
}

// A history value that is not a boolean is 400, and nothing runs or records.
func TestSearch_HistoryInvalid(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	for _, q := range []string{"history=nope", "history=", "history=F", "history=TRUE", "history=t"} {
		resp, err := http.Get(ts.URL + "/api/v1/search?q=type==article&profile=prof_bad&" + q)
		require.NoError(t, err)
		resp.Body.Close()
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, q)
	}

	got, err := ts.svc.ListSearchHistory(ownerCtx(), storage.SearchHistoryFilter{ProfileID: "prof_bad"})
	require.NoError(t, err)
	assert.Empty(t, got)
}

// "history": false in the POST /find body records nothing; true records.
func TestFindHandler_HistoryOptOut(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	for _, h := range []string{"false", "true"} {
		body := strings.NewReader(`{"query":"hello","mode":"fts","profile":"prof_fopt","history":` + h + `}`)
		resp, err := http.Post(ts.URL+"/api/v1/find", "application/json", body)
		require.NoError(t, err)
		resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode, h)
	}

	got, err := ts.svc.ListSearchHistory(ownerCtx(), storage.SearchHistoryFilter{ProfileID: "prof_fopt"})
	require.NoError(t, err)
	require.Len(t, got, 1, "only the history:true search is recorded")
}

// A non-boolean history in the POST /find body is 400 and records nothing.
func TestFindHandler_HistoryInvalid(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	for _, h := range []string{`"false"`, `0`, `null`} {
		body := strings.NewReader(`{"query":"hello","mode":"fts","profile":"prof_fbad","history":` + h + `}`)
		resp, err := http.Post(ts.URL+"/api/v1/find", "application/json", body)
		require.NoError(t, err)
		resp.Body.Close()
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, h)
	}

	got, err := ts.svc.ListSearchHistory(ownerCtx(), storage.SearchHistoryFilter{ProfileID: "prof_fbad"})
	require.NoError(t, err)
	assert.Empty(t, got)
}

// A search served without recording because the caller asked says so in
// X-Search-History: off; a recorded search sends no such header.
func TestSearch_HistoryOffHeader(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	for q, want := range map[string]string{"history=false": "off", "history=true": "", "": ""} {
		resp, err := http.Get(ts.URL + "/api/v1/search?q=type==article&profile=prof_hdr&" + q)
		require.NoError(t, err)
		resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode, q)
		assert.Equal(t, want, resp.Header.Get(HeaderSearchHistory), q)
	}
}

// POST /find with "history": false answers with X-Search-History: off;
// the default and "history": true send no such header.
func TestFindHandler_HistoryOffHeader(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	for h, want := range map[string]string{`,"history":false`: "off", `,"history":true`: "", "": ""} {
		body := strings.NewReader(`{"query":"hello","mode":"fts","profile":"prof_fhdr"` + h + `}`)
		resp, err := http.Post(ts.URL+"/api/v1/find", "application/json", body)
		require.NoError(t, err)
		resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode, h)
		assert.Equal(t, want, resp.Header.Get(HeaderSearchHistory), h)
	}
}

// parseHistoryParam takes exactly true/1 and false/0; every other spelling
// (case variants, ParseBool short forms, empty) is an error.
func TestParseHistoryParam(t *testing.T) {
	for v, want := range map[string]bool{"true": true, "1": true, "false": false, "0": false} {
		got, err := parseHistoryParam(v)
		require.NoError(t, err, v)
		assert.Equal(t, want, got, v)
	}
	for _, v := range []string{"", "t", "T", "TRUE", "True", "f", "F", "FALSE", "yes", " true"} {
		_, err := parseHistoryParam(v)
		assert.Error(t, err, v)
	}
}

// flagParam is on only for the exact lower-case "true".
func TestFlagParam(t *testing.T) {
	for v, want := range map[string]bool{"true": true, "": false, "1": false, "TRUE": false, "t": false} {
		assert.Equal(t, want, flagParam(url.Values{"f": {v}}, "f"), v)
	}
	assert.False(t, flagParam(url.Values{}, "f"), "absent")
}
