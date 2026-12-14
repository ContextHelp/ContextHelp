package http

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	uri "hop.top/cite/scheme"

	"github.com/ideacrafterslabs/ctxt/internal/mentions"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// stanceSpreadBody is the GET /entities/{slug}/stance answer.
type stanceSpreadBody struct {
	Total    int            `json:"total"`
	ByStance map[string]int `json:"by_stance"`
}

// spreadMention is the entity the spread tests' objects mention.
const spreadMention = "@acme.api"

// seedStanceSpread stores the entity and objects mentioning it (agree
// twice, neutral, disagree, none, lean-agree in profile "work", an inbox
// lean-disagree) plus an agree object mentioning another entity, each
// with its mention edges.
func seedStanceSpread(t *testing.T, ts *testServerBundle) {
	t.Helper()
	ctx := ownerCtx()
	st := ts.svc.Store(ctx)
	now := time.Now().Truncate(time.Second)
	require.NoError(t, st.Entities().Upsert(ctx, &storage.Entity{Slug: "acme/api", Title: "Acme API", CreatedAt: now, UpdatedAt: now}))
	agree, lean, neutral, leanDis, disagree := storage.StanceAgree, storage.StanceLeanAgree, storage.StanceNeutral, storage.StanceLeanDisagree, storage.StanceDisagree
	rows := []struct {
		id, mention, profile, status string
		stance                       *storage.Stance
	}{
		{"sp-agree-1", spreadMention, "", "", &agree},
		{"sp-agree-2", spreadMention, "", "", &agree},
		{"sp-neutral", spreadMention, "", "", &neutral},
		{"sp-disagree", spreadMention, "", "", &disagree},
		{"sp-none", spreadMention, "", "", nil},
		{"sp-work", spreadMention, "work", "", &lean},
		{"sp-inbox", spreadMention, "", "inbox", &leanDis},
		{"sp-other", "@acme.web", "", "", &agree},
	}
	for _, r := range rows {
		u, ok := mentions.Parse(r.mention)
		require.True(t, ok)
		status := r.status
		if status == "" {
			status = storage.ObjectStatusActive
		}
		obj := &storage.KnowledgeObject{
			ID: r.id, Type: "note", RawContent: "spread " + r.id, ContentHash: "sha256:" + r.id,
			Status: status, ProfileID: r.profile, Stance: r.stance, CreatedAt: now, UpdatedAt: now,
		}
		require.NoError(t, st.Objects().Create(ctx, obj))
		for _, e := range storage.MentionEdges(obj, []uri.URI{u}, true, now) {
			require.NoError(t, st.Edges().Create(ctx, e))
		}
	}
}

func getStanceSpread(t *testing.T, ts *testServerBundle, path string) (int, stanceSpreadBody, string) {
	t.Helper()
	resp, err := http.Get(ts.URL + path)
	require.NoError(t, err)
	defer resp.Body.Close()
	var raw json.RawMessage
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&raw))
	var body stanceSpreadBody
	if resp.StatusCode == http.StatusOK {
		require.NoError(t, json.Unmarshal(raw, &body))
	}
	return resp.StatusCode, body, string(raw)
}

// The spread counts the active objects mentioning the entity per stance,
// every stance and "none" named, and total sums them.
func TestEntityStanceSpread_CountsPerValue(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	seedStanceSpread(t, ts)

	code, got, raw := getStanceSpread(t, ts, "/api/v1/entities/"+spreadMention+"/stance")
	require.Equal(t, http.StatusOK, code, raw)
	assert.Equal(t, 6, got.Total)
	assert.Equal(t, map[string]int{
		"agree": 2, "lean-agree": 1, "neutral": 1, "lean-disagree": 0, "disagree": 1, "none": 1,
	}, got.ByStance)
}

// profile narrows the spread to one profile's objects.
func TestEntityStanceSpread_Profile(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	seedStanceSpread(t, ts)

	code, got, raw := getStanceSpread(t, ts, "/api/v1/entities/"+spreadMention+"/stance?profile=work")
	require.Equal(t, http.StatusOK, code, raw)
	assert.Equal(t, 1, got.Total)
	assert.Equal(t, map[string]int{
		"agree": 0, "lean-agree": 1, "neutral": 0, "lean-disagree": 0, "disagree": 0, "none": 0,
	}, got.ByStance)
}

// Each count equals the total of the owner's matching stance=in=(...)
// search, and the spread's total that of the mention search.
func TestEntityStanceSpread_SearchParity(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	seedStanceSpread(t, ts)

	code, got, raw := getStanceSpread(t, ts, "/api/v1/entities/"+spreadMention+"/stance")
	require.Equal(t, http.StatusOK, code, raw)

	u, _ := mentions.Parse(spreadMention)
	mention := `mention=="` + storage.MentionTarget(u) + `"`
	searchTotal := func(q string) int {
		t.Helper()
		resp, err := http.Get(ts.URL + "/api/v1/search?history=false&q=" + url.QueryEscape(q))
		require.NoError(t, err)
		defer resp.Body.Close()
		var body struct {
			Total int `json:"total"`
		}
		require.Equal(t, http.StatusOK, resp.StatusCode, q)
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
		return body.Total
	}

	assert.Equal(t, searchTotal(mention), got.Total, "total")
	stanced := 0
	for _, s := range storage.Stances {
		assert.Equal(t, searchTotal(mention+";stance=in=("+string(s)+")"), got.ByStance[string(s)], "stance %s", s)
		stanced += got.ByStance[string(s)]
	}
	assert.Equal(t, searchTotal(mention+";stance=in=(agree,lean-agree,neutral,lean-disagree,disagree)"), stanced)
	assert.Equal(t, got.Total-stanced, got.ByStance["none"])
}

// An entity the store does not hold is a 404.
func TestEntityStanceSpread_UnknownEntity(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	code, _, raw := getStanceSpread(t, ts, "/api/v1/entities/@nobody.here/stance")
	assert.Equal(t, http.StatusNotFound, code, raw)
	assert.Contains(t, raw, CodeNotFound)
}

// The spread records no search history and says so, history=false or
// not: the extension sends it only once the server confirms.
func TestEntityStanceSpread_NoHistory(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	seedStanceSpread(t, ts)

	for _, q := range []string{"?history=false", ""} {
		resp, err := http.Get(ts.URL + "/api/v1/entities/" + spreadMention + "/stance" + q)
		require.NoError(t, err)
		_ = resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode, q)
		assert.Equal(t, "off", resp.Header.Get(HeaderSearchHistory), q)
	}
}

// history, when sent, must be a boolean, as on GET /search.
func TestEntityStanceSpread_BadHistory(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	seedStanceSpread(t, ts)

	code, _, raw := getStanceSpread(t, ts, "/api/v1/entities/"+spreadMention+"/stance?history=nope")
	require.Equal(t, http.StatusBadRequest, code, raw)
	var env ErrorEnvelope
	require.NoError(t, json.Unmarshal([]byte(raw), &env), raw)
	assert.Equal(t, CodeInvalidParam, env.Error.Code)
	assert.Equal(t, "history", env.Error.Details["param"])
}
