package service

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// srSeed stores two notes an RSQL query on type matches.
func srSeed(t *testing.T, svc *Service) {
	t.Helper()
	at := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	for i, id := range []string{"sr-a", "sr-b"} {
		require.NoError(t, svc.store.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
			ID: id, Type: "note", RawContent: "body " + id, ContentHash: "sha256:" + id,
			Status: storage.ObjectStatusActive, CreatedAt: at.Add(time.Duration(i) * time.Hour), UpdatedAt: at,
		}))
	}
}

func srHistory(t *testing.T, svc *Service, profile string) []*storage.SearchHistoryEntry {
	t.Helper()
	got, err := svc.ListSearchHistory(ownerCtx(), storage.SearchHistoryFilter{ProfileID: profile, Limit: 10})
	require.NoError(t, err)
	return got
}

// An RSQL search answers one page and the total, and is recorded in the
// caller's history (query, profile, rsql, result count) only when the
// request says so.
func TestSearchRSQL_RecordsOnlyWhenAsked(t *testing.T) {
	svc := newTestService(t)
	srSeed(t, svc)

	res, err := svc.SearchRSQL(ownerCtx(), SearchRSQLRequest{Query: "type==note", Limit: 1, Profile: "lens", RecordHistory: true})
	require.NoError(t, err)
	assert.Equal(t, 2, res.Total)
	require.Len(t, res.Data, 1)
	got := srHistory(t, svc, "lens")
	require.Len(t, got, 1)
	assert.Equal(t, "type==note", got[0].Query)
	assert.Equal(t, "rsql", got[0].StrategiesUsed)
	assert.Equal(t, 1, got[0].ResultCount)

	res, err = svc.SearchRSQL(ownerCtx(), SearchRSQLRequest{Query: "type==note", Limit: 5, Profile: "quiet"})
	require.NoError(t, err)
	assert.Len(t, res.Data, 2)
	assert.Empty(t, srHistory(t, svc, "quiet"), "RecordHistory unset: nothing recorded")
}

// A query that does not parse is an error and records nothing.
func TestSearchRSQL_BadQueryRecordsNothing(t *testing.T) {
	svc := newTestService(t)
	_, err := svc.SearchRSQL(ownerCtx(), SearchRSQLRequest{Query: "(((", Profile: "bad", RecordHistory: true})
	require.Error(t, err)
	assert.Empty(t, srHistory(t, svc, "bad"))
}

// RecordHistory is never read from a body: a request that sends it
// decodes with the field unset, and the request marshals without it.
func TestSearchRSQLRequest_RecordHistoryNotOnTheWire(t *testing.T) {
	var req SearchRSQLRequest
	require.NoError(t, json.Unmarshal([]byte(`{"query":"type==note","record_history":true,"RecordHistory":true}`), &req))
	assert.False(t, req.RecordHistory)
	b, err := json.Marshal(SearchRSQLRequest{Query: "q", RecordHistory: true})
	require.NoError(t, err)
	assert.NotContains(t, string(b), "ecord")
}

// The result marshals as GET /search serves it: data (never null) and
// total.
func TestSearchRSQLResult_Shape(t *testing.T) {
	svc := newTestService(t)
	res, err := svc.SearchRSQL(ownerCtx(), SearchRSQLRequest{Query: "type==nothing", Limit: 5})
	require.NoError(t, err)
	b, err := json.Marshal(res)
	require.NoError(t, err)
	assert.JSONEq(t, `{"data":[],"total":0}`, string(b))
}
