package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// NoHostedModel keeps the draft from a hosted model the operator
// allows: no call, match-only rows, and the answer says the draft went
// to no model. A local model is not affected; without the field a
// hosted model is asked as before.
func TestSuggestNoHostedModel(t *testing.T) {
	for name, tc := range map[string]struct {
		hosted, noHosted bool
		want             string
		calls            int
	}{
		"hosted allowed, refused":     {true, true, SuggestModelNone, 0},
		"hosted allowed, not refused": {true, false, SuggestModelHosted, 2},
		"local, refused":              {false, true, SuggestModelLocal, 2},
	} {
		t.Run(name, func(t *testing.T) {
			svc := newTestService(t)
			seedSuggest(t, svc)
			svc.Cfg.Providers.Suggest.AllowHosted = true
			llm := &recordLLM{reply: "Go, zebrafish"}
			WithSuggestModel(llm, tc.hosted)(svc)
			for _, kind := range suggestKinds {
				res, err := svc.Suggest(ownerCtx(), SuggestRequest{Kind: kind, Content: suggestArticle, NoHostedModel: tc.noHosted})
				require.NoError(t, err, kind)
				assert.Equal(t, tc.want, res.Model, kind)
				if tc.calls == 0 {
					for _, r := range res.Rows {
						assert.True(t, r.Existing, "%s: match-only, got new %q", kind, r.Value)
					}
				}
			}
			assert.Len(t, llm.sent(), tc.calls)
		})
	}
}

// The same request and config always give the same answer: refusing a
// hosted model does not depend on timing or on an earlier request.
func TestSuggestNoHostedModelDeterministic(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)
	svc.Cfg.Providers.Suggest.AllowHosted = true
	llm := &recordLLM{reply: "Go"}
	WithSuggestModel(llm, true)(svc)
	req := SuggestRequest{Kind: SuggestKindTag, Content: suggestArticle, NoHostedModel: true}
	first, err := svc.Suggest(ownerCtx(), req)
	require.NoError(t, err)
	for range 3 {
		again, err := svc.Suggest(ownerCtx(), req)
		require.NoError(t, err)
		assert.Equal(t, first, again)
	}
	assert.Empty(t, llm.sent())
}

// The result names the model and the embedder beside the rows: on a
// query, the model a draft from the caller would go to; on a draft, the
// model it went to. Embedding is the server's draft embedder either way.
func TestSuggestResultNamesModelAndEmbedding(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)
	llm := &recordLLM{reply: "Go"}
	WithSuggestModel(llm, false)(svc)
	var calls int
	WithSuggestEmbedder(embedderReport(true, false, &calls))(svc)

	q, err := svc.Suggest(ownerCtx(), SuggestRequest{Kind: SuggestKindTag, Query: "go"})
	require.NoError(t, err)
	assert.Equal(t, SuggestModelLocal, q.Model, "a draft would go to the local model")
	assert.Equal(t, SuggestModelLocal, q.Embedding)
	assert.Empty(t, llm.sent(), "a query asks no model")

	d, err := svc.Suggest(ownerCtx(), SuggestRequest{Kind: SuggestKindTag, Content: suggestArticle})
	require.NoError(t, err)
	assert.Equal(t, SuggestModelLocal, d.Model)
	assert.Equal(t, SuggestModelLocal, d.Embedding)

	r, err := svc.Suggest(restrictedCtx(), SuggestRequest{Kind: SuggestKindTag, Query: "go"})
	require.NoError(t, err)
	assert.Equal(t, SuggestModelNone, r.Model, "restricted caller")
	assert.Equal(t, SuggestModelNone, r.Embedding, "restricted caller")
}

// SuggestDraft takes the POST body as sent: every field reaches the
// request, the kind and the entity gate come from the route.
func TestSuggestDraftWire(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)
	svc.Cfg.Providers.Suggest.AllowHosted = true
	llm := &recordLLM{reply: "Go"}
	WithSuggestModel(llm, true)(svc)

	res, err := svc.SuggestDraft(ownerCtx(), SuggestKindTag, SuggestDraftWire{
		Content: suggestArticle, Title: "Go", URL: "https://example.com/go", Limit: 1, NoHostedModel: true,
	}, nil)
	require.NoError(t, err)
	assert.Len(t, res.Rows, 1, "limit")
	assert.Equal(t, SuggestModelNone, res.Model, "no_hosted_model reached the request")
	assert.Empty(t, llm.sent())

	_, err = svc.SuggestDraft(ownerCtx(), SuggestKindTag, SuggestDraftWire{Content: suggestArticle, Profile: "nope"}, nil)
	require.ErrorIs(t, err, ErrInvalidSuggest, "profile reached the request")

	none := func(string) bool { return false }
	res, err = svc.SuggestDraft(ownerCtx(), SuggestKindMention, SuggestDraftWire{Content: suggestArticle, NoHostedModel: true}, none)
	require.NoError(t, err)
	for _, r := range res.Rows {
		assert.False(t, r.Existing, "the gate hides every existing entity, got %q", r.Value)
	}
}

// The wire type holds exactly the body's fields; no_hosted_model is
// left out when false, so a client that never sets it sends what it
// sent before.
func TestSuggestDraftWireJSON(t *testing.T) {
	raw, err := json.Marshal(SuggestDraftWire{Content: "c", URL: "u", Title: "t", Profile: "p", Limit: 3})
	require.NoError(t, err)
	assert.JSONEq(t, `{"content":"c","url":"u","title":"t","profile":"p","limit":3}`, string(raw))
	raw, err = json.Marshal(SuggestDraftWire{NoHostedModel: true})
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"no_hosted_model":true`)
}

// The result marshals as the served body: data never null.
func TestSuggestResultJSON(t *testing.T) {
	raw, err := json.Marshal(SuggestResult{Model: SuggestModelNone, Embedding: SuggestModelLocal})
	require.NoError(t, err)
	assert.JSONEq(t, `{"data":[],"model":"none","embedding":"local"}`, string(raw))
	raw, err = json.Marshal(SuggestResult{Rows: []Suggestion{{Value: "go", Kind: "tag", Existing: true, Score: 1, Count: 2}}, Model: "local", Embedding: "none"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"data":[{"value":"go","kind":"tag","existing":true,"score":1,"count":2}],"model":"local","embedding":"none"}`, string(raw))
}

// A served body reads back into the result it was written from.
func TestSuggestResultRoundTrip(t *testing.T) {
	in := SuggestResult{Rows: []Suggestion{{Value: "go", Kind: "tag", Existing: true, Score: 0.5, Count: 1}}, Model: "hosted", Embedding: "local"}
	raw, err := json.Marshal(in)
	require.NoError(t, err)
	var out SuggestResult
	require.NoError(t, json.Unmarshal(raw, &out))
	assert.Equal(t, in, out)
}
