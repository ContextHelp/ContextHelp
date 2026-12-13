package http

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/service/servicetest"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const relatedPage = "https://example.test/page"

// relatedDraftCanary is draft content no answer may echo.
const relatedDraftCanary = "DRAFT-BODY-CANARY-7f3a"

func newRelatedServer(t *testing.T) (*httptest.Server, *servicetest.HybridFixture) {
	t.Helper()
	return newRelatedServerModel(t, false)
}

// newRelatedServerModel is newRelatedServer with the fixture's
// embedding model on the semantic leg when withModel is set.
func newRelatedServerModel(t *testing.T, withModel bool) (*httptest.Server, *servicetest.HybridFixture) {
	t.Helper()
	f := servicetest.NewHybridFixture(t, storageutil.NewTestDriver(t), withModel)
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	at := time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC)
	for i, o := range []*storage.KnowledgeObject{
		{ID: "page-1", Source: relatedPage, Metadata: map[string]any{"title": "First capture"}},
		{ID: "page-2", Source: relatedPage, Metadata: map[string]any{"title": "Second capture"}},
		{ID: "ada-note"},
	} {
		o.Type, o.Status, o.ContentHash = "note", storage.ObjectStatusActive, "sha256:"+o.ID
		o.CreatedAt = at.Add(time.Duration(i) * time.Hour)
		o.UpdatedAt = o.CreatedAt
		require.NoError(t, f.Drv.Objects().Create(ctx, o))
	}
	require.NoError(t, f.Drv.Edges().Create(ctx, &storage.Edge{
		ID: "ada", FromType: "object", FromID: "ada-note", ToType: "entity", ToID: "ctxt://entity/person/ada",
		EdgeType: storage.EdgeTypeMentions, Weight: 1, CreatedAt: at,
	}))
	ts := httptest.NewServer(NewRouterWithConfig(f.Svc, RouterConfig{Semantic: f.Sem}))
	t.Cleanup(ts.Close)
	return ts, f
}

func postRelated(t *testing.T, url, body string) (int, []byte) {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	require.NoError(t, err)
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, b
}

// The draft goes in the body; the answer lists rows with id, title,
// type, date and reason, same source first, and seen-before for the URL.
// No row carries content; the owner's rows carry a stance, null when
// none.
func TestRelatedDraft_RowsAndSeenBefore(t *testing.T) {
	ts, _ := newRelatedServer(t)
	status, body := postRelated(t, ts.URL+"/api/v1/related", `{
		"url": "`+relatedPage+`", "title": "Page", "content": "`+relatedDraftCanary+`",
		"mentions": ["@person.ada"], "profile": "work"}`)
	require.Equal(t, http.StatusOK, status, string(body))

	var out struct {
		Data []map[string]any `json:"data"`
		Seen *struct {
			ObjectID   string    `json:"object_id"`
			CapturedAt time.Time `json:"captured_at"`
			Count      int       `json:"count"`
		} `json:"seen_before"`
	}
	require.NoError(t, json.Unmarshal(body, &out))
	require.Len(t, out.Data, 3)
	assert.Equal(t, map[string]any{
		"object_id": "page-2", "title": "Second capture", "type": "note",
		"created_at": "2026-11-02T09:00:00Z", "reason": service.RelatedSameSource, "stance": nil,
	}, out.Data[0])
	assert.Equal(t, "page-1", out.Data[1]["object_id"])
	assert.Equal(t, "ada-note", out.Data[2]["object_id"])
	assert.Equal(t, service.RelatedSharedMention, out.Data[2]["reason"])
	assert.Equal(t, "", out.Data[2]["title"])

	require.NotNil(t, out.Seen)
	assert.Equal(t, "page-2", out.Seen.ObjectID)
	assert.Equal(t, 2, out.Seen.Count)
	assert.NotContains(t, string(body), relatedDraftCanary)
}

// An unknown URL answers an empty list and seen_before null.
func TestRelatedDraft_UnknownURL(t *testing.T) {
	ts, _ := newRelatedServer(t)
	status, body := postRelated(t, ts.URL+"/api/v1/related", `{"url":"https://example.test/new"}`)
	require.Equal(t, http.StatusOK, status, string(body))
	assert.JSONEq(t, `{"data":[],"seen_before":null,"embedding":"none"}`, string(body))
}

// The answer names the embedder the draft went to: a local one embeds
// it; a hosted one without providers.suggest.allow_hosted gets no call
// and the answer says none.
func TestRelatedDraft_Embedding(t *testing.T) {
	for name, tc := range map[string]struct {
		hosted bool
		want   string
		embeds int32
	}{
		"local":                     {false, service.SuggestModelLocal, 1},
		"hosted without allow flag": {true, service.SuggestModelNone, 0},
	} {
		t.Run(name, func(t *testing.T) {
			ts, f := newRelatedServerModel(t, true)
			service.WithSuggestEmbedder(func(context.Context) (bool, bool) { return true, tc.hosted })(f.Svc)
			status, body := postRelated(t, ts.URL+"/api/v1/related",
				`{"url":"https://example.test/new","title":"Page","content":"`+relatedDraftCanary+`"}`)
			require.Equal(t, http.StatusOK, status, string(body))
			var out struct {
				Embedding string `json:"embedding"`
			}
			require.NoError(t, json.Unmarshal(body, &out))
			assert.Equal(t, tc.want, out.Embedding)
			assert.Equal(t, tc.embeds, f.Embeds.Load())
		})
	}
}

// no_hosted_embedding keeps the draft's text from a hosted embedder even
// with providers.suggest.allow_hosted: no embed call, the similar leg
// skipped as for a draft without text, and the answer still names the
// server's embedder, hosted. A local embedder still embeds it.
func TestRelatedDraft_NoHostedEmbedding(t *testing.T) {
	for name, tc := range map[string]struct {
		hosted bool
		flag   string
		want   string
		embeds int32
	}{
		"hosted allowed, flag":    {true, `,"no_hosted_embedding":true`, service.SuggestModelHosted, 0},
		"hosted allowed, no flag": {true, ``, service.SuggestModelHosted, 1},
		"local, flag":             {false, `,"no_hosted_embedding":true`, service.SuggestModelLocal, 1},
	} {
		t.Run(name, func(t *testing.T) {
			ts, f := newRelatedServerModel(t, true)
			service.WithSuggestEmbedder(func(context.Context) (bool, bool) { return true, tc.hosted })(f.Svc)
			f.Svc.Cfg.Providers.Suggest.AllowHosted = true
			status, body := postRelated(t, ts.URL+"/api/v1/related",
				`{"url":"`+relatedPage+`","title":"Page","content":"`+relatedDraftCanary+`"`+tc.flag+`}`)
			require.Equal(t, http.StatusOK, status, string(body))
			var out struct {
				Data      []map[string]any `json:"data"`
				Embedding string           `json:"embedding"`
			}
			require.NoError(t, json.Unmarshal(body, &out))
			assert.Equal(t, tc.want, out.Embedding)
			assert.Equal(t, tc.embeds, f.Embeds.Load())
			if tc.embeds == 0 {
				for _, b := range f.EmbedLog.Bodies() {
					assert.NotContains(t, b, relatedDraftCanary)
				}
			}
			// The other legs still answer.
			require.NotEmpty(t, out.Data)
			assert.Equal(t, service.RelatedSameSource, out.Data[0]["reason"])
		})
	}
}

// Malformed requests are refused without echoing the draft: a query
// string (draft content never travels there), unknown fields, a bad
// limit, no url, trailing data and an oversized body.
func TestRelatedDraft_Refusals(t *testing.T) {
	ts, _ := newRelatedServer(t)
	big := `{"url":"` + relatedPage + `","content":"` + strings.Repeat("x", maxRelatedBody) + `"}`
	for name, tc := range map[string]struct {
		path, body string
		status     int
	}{
		"query string":  {"/api/v1/related?content=" + relatedDraftCanary, `{"url":"` + relatedPage + `"}`, http.StatusBadRequest},
		"unknown field": {"/api/v1/related", `{"url":"` + relatedPage + `","secret":"` + relatedDraftCanary + `"}`, http.StatusBadRequest},
		"bad type":      {"/api/v1/related", `{"url":"` + relatedPage + `","content":"` + relatedDraftCanary + `","limit":"many"}`, http.StatusBadRequest},
		"limit":         {"/api/v1/related", `{"url":"` + relatedPage + `","content":"` + relatedDraftCanary + `","limit":99}`, http.StatusBadRequest},
		"no url":        {"/api/v1/related", `{"content":"` + relatedDraftCanary + `"}`, http.StatusBadRequest},
		"trailing":      {"/api/v1/related", `{"url":"` + relatedPage + `"} {"content":"` + relatedDraftCanary + `"}`, http.StatusBadRequest},
		"too large":     {"/api/v1/related", big, http.StatusRequestEntityTooLarge},
	} {
		t.Run(name, func(t *testing.T) {
			status, body := postRelated(t, ts.URL+tc.path, tc.body)
			assert.Equal(t, tc.status, status, string(body))
			assert.NotContains(t, string(body), relatedDraftCanary)
			assert.NotContains(t, string(body), "xxxx")
		})
	}
}

// A draft is not a search the user typed: nothing lands in the
// search history.
func TestRelatedDraft_RecordsNoHistory(t *testing.T) {
	ts, f := newRelatedServer(t)
	status, _ := postRelated(t, ts.URL+"/api/v1/related", `{"url":"`+relatedPage+`","title":"`+relatedDraftCanary+`","profile":"work"}`)
	require.Equal(t, http.StatusOK, status)
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	got, err := f.Svc.ListSearchHistory(ctx, storage.SearchHistoryFilter{Limit: 10})
	require.NoError(t, err)
	assert.Empty(t, got)
}

// The owner's rows carry their own stance, null when none; a restricted
// caller's rows carry no stance key at all, even on an object the owner
// holds a stance on.
func TestRelatedDraft_StanceOwnerOnly(t *testing.T) {
	ts, f := newRelatedServer(t)
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	_, err := f.Drv.Objects().SetStance(ctx, "page-2", storage.StanceUpdate{
		Next: storage.StancePtr(storage.StanceLeanAgree), By: storage.OwnerPrincipal, At: time.Now(),
	})
	require.NoError(t, err)
	draft := `{"url":"` + relatedPage + `","mentions":["@person.ada"]}`

	status, body := postRelated(t, ts.URL+"/api/v1/related", draft)
	require.Equal(t, http.StatusOK, status, string(body))
	var out struct {
		Data []map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &out))
	require.Len(t, out.Data, 3)
	got := map[string]any{}
	for _, row := range out.Data {
		require.Contains(t, row, "stance", row["object_id"])
		got[row["object_id"].(string)] = row["stance"]
	}
	assert.Equal(t, map[string]any{"page-2": "lean-agree", "page-1": nil, "ada-note": nil}, got)

	p := sharing.Policy{Name: "all", Data: "type==note", Fields: map[string][]string{"*": {"*"}}}
	v, err := sharing.Compile(sharing.Input{PrincipalID: "prn-colleague", Grants: []sharing.Grant{{ID: "g", Audience: "a", Policy: p}}})
	require.NoError(t, err)
	req := httptest.NewRequestWithContext(sharing.WithViewer(context.Background(), v), http.MethodPost, "/api/v1/related", strings.NewReader(draft))
	rr := httptest.NewRecorder()
	RelatedDraft(f.Svc, f.Sem).ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	body = rr.Body.Bytes()
	out.Data = nil
	require.NoError(t, json.Unmarshal(body, &out))
	require.Len(t, out.Data, 3)
	for _, row := range out.Data {
		assert.NotContains(t, row, "stance", row["object_id"])
	}
	assert.NotContains(t, string(body), "lean-agree")
}
