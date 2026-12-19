package http

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	uri "hop.top/cite/scheme"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/mentions"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/service/servicetest"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// evaStanceClock is the fixed instant the stance recording's seeded
// objects are dated from.
var evaStanceClock = time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)

// evaLiveStamp is what a timestamp the server stamped while the
// recording ran (updated_at and changed_at of a PATCH) is replaced by.
const evaLiveStamp = "2030-01-01T00:00:00Z"

var rfc3339RE = regexp.MustCompile(`"\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})"`)

// pinLiveStamps replaces every timestamp within a day of now (one the
// server stamped during the recording, not a seeded or pinned one) by
// evaLiveStamp.
func pinLiveStamps(body []byte) []byte {
	now := time.Now()
	return rfc3339RE.ReplaceAllFunc(body, func(q []byte) []byte {
		ts, err := time.Parse(time.RFC3339Nano, string(q[1:len(q)-1]))
		if err != nil || ts.Sub(now).Abs() > 24*time.Hour {
			return q
		}
		return []byte(`"` + evaLiveStamp + `"`)
	})
}

// evaPeer serves handler as viewer (a principal other than the owner),
// the way RequireAuth would attach it, with params as the chi URL
// params.
func evaPeer(t *testing.T, viewer sharing.Viewer, handler http.Handler, method, target string, body any, params map[string]string) (int, []byte) {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		rd = bytes.NewReader(raw)
	} else {
		rd = bytes.NewReader(nil)
	}
	ctx := sharing.WithViewer(context.Background(), viewer)
	if len(params) > 0 {
		rctx := chi.NewRouteContext()
		for k, v := range params {
			rctx.URLParams.Add(k, v)
		}
		ctx = context.WithValue(ctx, chi.RouteCtxKey, rctx)
	}
	req := httptest.NewRequestWithContext(ctx, method, target, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	return rr.Code, rr.Body.Bytes()
}

// TestEvaStanceFixtures records the eva fixtures of the stance, suggest,
// related and page-capture surfaces from the handlers through the
// router: capture bodies carrying stance, anchor, attach_to, sitting_id
// and suggestions_feedback (capture-page-*, capture-selection-anchor,
// capture-recent-stance), PATCH /objects/{id} stance writes and a
// highlight's note and colour (objects-patch-*), suggest (suggest-tags-*, suggest-mentions-*,
// no_hosted_model against an allowed hosted model in *-no-hosted),
// POST /related (related-*), GET /captures (page-captures-*) and the
// entity stance spread (entity-stance-*). Owner answers go through the
// router (a private instance: every caller is the owner); the
// restricted shapes are served to a principal with a share grant, as
// RequireAuth would attach it, and the restricted refusals are asserted
// here, not recorded. With EVA_RECORD=1 it writes the fixtures;
// otherwise it asserts the committed fixtures equal what the handlers
// answer now. Normalisation as TestEvaCaptureFixtures, plus timestamps
// the server stamps while recording replaced by evaLiveStamp.
//
//	EVA_RECORD=1 go test ./internal/server/http/ -run TestEvaStanceFixtures
func TestEvaStanceFixtures(t *testing.T) {
	t.Setenv("TZ", "UTC")
	f := servicetest.NewHybridFixture(t, storageutil.NewTestDriver(t), true)
	// The capture pipelines, and a local embedder taking the owner's
	// drafts.
	f.Svc = service.New(f.Drv, jobs.NewQueue(f.Drv.Jobs()), builtins.Registry(), search.NewEngine(f.Drv), "", nil,
		config.Config{Search: config.DefaultSearchConfig()})
	service.WithSuggestEmbedder(func(context.Context) (bool, bool) { return true, false })(f.Svc)
	sqlDB, ok := f.Drv.(interface{ DB() *sql.DB })
	require.True(t, ok, "test driver exposes no DB()")
	rec := &evaRecording{
		t:      t,
		router: NewRouterWithConfig(f.Svc, RouterConfig{Semantic: f.Sem}),
		bodies: map[string][]byte{},
		ids:    map[string]string{},
	}
	ctx := ownerCtx()
	objs := f.Drv.Objects()

	// A principal other than the owner, shown every note in full.
	notes := sharing.Policy{Name: "notes", Data: "type==note", Fields: map[string][]string{"*": {"*"}}}
	peer, err := sharing.Compile(sharing.Input{PrincipalID: "prn-colleague", Grants: []sharing.Grant{{ID: "g", Audience: "a", Policy: notes}}})
	require.NoError(t, err)

	const (
		page      = "https://example.com/articles/orbital"
		highlight = "https://example.com/articles/burns"
	)
	for _, e := range []storage.Entity{
		{Slug: "person/ada", Title: "Ada Lovelace", Namespace: "person"},
		{Slug: "person/grace", Title: "Grace Hopper", Namespace: "person"},
	} {
		e.CreatedAt, e.UpdatedAt = evaStanceClock, evaStanceClock
		require.NoError(t, f.Drv.Entities().Upsert(ctx, &e))
	}
	ada, ok := mentions.Parse("@person.ada")
	require.True(t, ok)
	leanAgree, disagree := storage.StanceLeanAgree, storage.StanceDisagree
	for i, s := range []struct {
		id, source, title string
		tags              []string
		stance            *storage.Stance
		mention           bool
		vector            bool
		anchor            *storage.QuoteAnchor
		note              string
	}{
		{id: "page-first", source: page, title: "Orbital primer, first visit", tags: []string{"orbital"}, stance: &leanAgree},
		{id: "page-second", source: page, title: "Orbital primer", tags: []string{"orbital", "mechanics"}},
		{id: "ada-note", title: "Notes with Ada", tags: []string{"mechanics"}, stance: &disagree, mention: true},
		{id: "ada-call", title: "Call with Ada", mention: true},
		{id: "transfer-note", title: "Transfer orbits", vector: true},
		{id: "patch-target", title: "Launch windows"},
		{id: "hl-first", source: highlight, anchor: &storage.QuoteAnchor{Exact: "the burn is short", Prefix: "In practice ", Suffix: " and precise."}, note: "contradicts the primer"},
		{id: "hl-second", source: highlight, anchor: &storage.QuoteAnchor{Exact: "coast for months", Prefix: "", Suffix: " before arrival"}},
	} {
		at := evaStanceClock.Add(time.Duration(i) * time.Hour)
		o := &storage.KnowledgeObject{
			ID: s.id, Type: "note", RawContent: "seed " + s.id, ContentHash: "sha256:" + s.id,
			Source: s.source, Status: storage.ObjectStatusActive, Stance: s.stance, InboxNote: s.note,
			CreatedAt: at, UpdatedAt: at,
		}
		if s.title != "" {
			o.Metadata = map[string]any{"title": s.title}
		}
		for _, l := range s.tags {
			o.Tags = append(o.Tags, storage.Tag{Label: l, Source: "user"})
		}
		if s.anchor != nil {
			s.anchor.SetOn(&o.Metadata)
		}
		require.NoError(t, objs.Create(ctx, o))
		if s.mention {
			for _, e := range storage.MentionEdges(o, []uri.URI{ada}, true, at) {
				require.NoError(t, f.Drv.Edges().Create(ctx, e))
			}
		}
		if s.vector {
			require.NoError(t, f.Drv.Embeddings().Put(ctx, s.id, []storage.ObjectVector{{ModelID: servicetest.ModelID, Vector: servicetest.QueryVector}}))
		}
	}
	_, err = objs.SetStance(ctx, "hl-first", storage.StanceUpdate{
		Next: storage.StancePtr(storage.StanceAgree), By: storage.OwnerPrincipal, At: evaStanceClock.Add(12 * time.Hour),
	})
	require.NoError(t, err)
	pink := storage.HighlightPink
	_, err = objs.SetHighlightColor(ctx, "hl-first", storage.HighlightColorUpdate{Next: &pink, At: evaStanceClock.Add(12 * time.Hour)})
	require.NoError(t, err)

	// Related: the owner's rows carry the stance (null when none) under
	// each reason; seen-before and the local embedder are named.
	draft := map[string]any{
		"url": page, "title": "Orbital primer", "content": "Transfer orbits and short burns.",
		"mentions": []string{"@person.ada"}, "limit": 10,
	}
	code, raw := rec.do(http.MethodPost, "/api/v1/related", draft)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	rec.keep("related-owner.json", raw)
	code, raw = rec.do(http.MethodPost, "/api/v1/related", map[string]any{"url": "https://example.com/articles/unseen"})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	rec.keep("related-unseen.json", raw)
	// Any other caller: the rows it sees, no stance key on any of them.
	code, raw = evaPeer(t, peer, RelatedDraft(f.Svc, f.Sem), http.MethodPost, "/api/v1/related", draft, nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.NotContains(t, string(raw), `"stance"`)
	rec.keep("related-restricted.json", raw)
	// A hosted embedder the operator allows, and a draft that refuses
	// one: no similar rows, embedding hosted (the server's embedder).
	service.WithSuggestEmbedder(func(context.Context) (bool, bool) { return true, true })(f.Svc)
	f.Svc.Cfg.Providers.Suggest.AllowHosted = true
	noHosted := maps.Clone(draft)
	noHosted["no_hosted_embedding"] = true
	code, raw = rec.do(http.MethodPost, "/api/v1/related", noHosted)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.NotContains(t, string(raw), `"similar"`)
	rec.keep("related-no-hosted.json", raw)
	service.WithSuggestEmbedder(func(context.Context) (bool, bool) { return true, false })(f.Svc)
	f.Svc.Cfg.Providers.Suggest.AllowHosted = false

	// The page's set note: the owner sets it (page-note-set); a
	// restricted principal's write is refused, naming note.
	code, raw = rec.do(http.MethodPatch, "/api/v1/captures/note", map[string]any{"source": highlight, "note": "why this page matters"})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	rec.keep("page-note-set.json", raw)
	code, raw = evaPeer(t, peer, SetPageNote(f.Svc), http.MethodPatch, "/api/v1/captures/note", map[string]any{"source": highlight, "note": "peer note"}, nil)
	require.Equal(t, http.StatusForbidden, code, "%s", raw)
	assert.Equal(t, CodeOwnerOnlyField, errorCode(t, raw))
	assert.Contains(t, string(raw), `"field":"note"`)

	// Page captures: the owner's rows carry note, stance, history and
	// colour, and the body the page's set note; anyone else's carry none
	// of the four keys and no set note.
	lookup := "/api/v1/captures?source=" + highlight + "&kind=selection"
	code, raw = rec.do(http.MethodGet, lookup, nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.Contains(t, string(raw), `"set_note":"why this page matters"`)
	rec.keep("page-captures-owner.json", raw)
	code, raw = rec.do(http.MethodGet, "/api/v1/captures?source=https://example.com/articles/unseen", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	rec.keep("page-captures-empty.json", raw)
	code, raw = evaPeer(t, peer, PageCaptures(f.Svc), http.MethodGet, lookup, nil, nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	for _, key := range []string{`"stance"`, `"stance_history"`, `"note"`, `"highlight_color"`, `"set_note"`, "why this page matters"} {
		assert.NotContains(t, string(raw), key)
	}
	rec.keep("page-captures-restricted.json", raw)
	code, raw = rec.do(http.MethodPatch, "/api/v1/captures/note", map[string]any{"source": highlight, "note": ""})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	rec.keep("page-note-cleared.json", raw)

	// Entity stance spread: the owner's counts; a restricted principal
	// is refused.
	code, raw = rec.do(http.MethodGet, "/api/v1/entities/@person.ada/stance", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	rec.keep("entity-stance-spread.json", raw)
	code, raw = rec.do(http.MethodGet, "/api/v1/entities/@person.grace/stance", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	rec.keep("entity-stance-none.json", raw)
	code, raw = evaPeer(t, peer, EntityStanceSpread(f.Svc), http.MethodGet, "/api/v1/entities/@person.ada/stance", nil, map[string]string{"slug": "@person.ada"})
	require.Equal(t, http.StatusForbidden, code, "%s", raw)
	assert.Equal(t, CodeOwnerOnlyField, errorCode(t, raw))

	// Captures carrying stance, attach_to, sitting_id, an anchor and
	// suggestion feedback; a restricted principal sending a stance or
	// feedback is refused before anything is enqueued.
	rec.jobOrder = append(rec.jobOrder,
		rec.capture("capture-page-stance.json", "/api/v1/capture/page", map[string]any{
			"url": page, "title": "Orbital primer", "content": "Transfer orbits and short burns.",
			"source_key": page, "stance": "lean-agree", "sitting_id": "sitting-3",
		}),
		rec.capture("capture-page-attach.json", "/api/v1/capture/page", map[string]any{
			"url": page + "#appendix", "title": "Orbital primer, appendix", "content": "Tables of delta-v.",
			"attach_to": "page-second", "sitting_id": "sitting-3",
		}),
		rec.capture("capture-page-feedback.json", "/api/v1/capture/page", map[string]any{
			"url": "https://example.com/articles/hohmann", "title": "Hohmann transfers", "content": "Two burns, one ellipse.",
			"suggestions_feedback": []map[string]any{
				{"value": "orbital", "kind": "tag", "accepted": true},
				{"value": "@person.ada", "kind": "mention", "accepted": false},
			},
		}),
		rec.capture("capture-selection-anchor.json", "/api/v1/capture/selection", map[string]any{
			"url": highlight, "title": "Burns", "selection": "the burn is short",
			"anchor":     map[string]any{"exact": "the burn is short", "prefix": "In practice ", "suffix": " and precise."},
			"stance":     "agree",
			"sitting_id": "sitting-4",
		}))
	for name, body := range map[string]map[string]any{
		"stance":   {"url": page, "content": "peer page", "stance": "agree"},
		"feedback": {"url": page, "content": "peer page", "suggestions_feedback": []map[string]any{{"value": "orbital", "kind": "tag", "accepted": true}}},
	} {
		code, raw = evaPeer(t, peer, CapturePage(f.Svc), http.MethodPost, "/api/v1/capture/page", body, nil)
		require.Equal(t, http.StatusForbidden, code, "%s: %s", name, raw)
		want := CodeOwnerOnlyField
		if name == "feedback" {
			want = "NOT_SHARED"
		}
		assert.Equal(t, want, errorCode(t, raw), name)
	}
	pinClock(t, sqlDB.DB(), rec.jobOrder)
	code, raw = rec.do(http.MethodGet, "/api/v1/capture/recent", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	rec.keep("capture-recent-stance.json", raw)

	// Suggest, after the owner's feedback: tags and mentions, by query
	// and by draft; a restricted caller is told no draft of its would
	// reach a model or an embedder.
	for _, req := range []struct {
		fixture, method, path string
		body                  any
	}{
		{"suggest-tags-query.json", http.MethodGet, "/api/v1/suggest/tags?q=orb", nil},
		{"suggest-tags-draft.json", http.MethodPost, "/api/v1/suggest/tags", map[string]any{"title": "Orbital mechanics", "content": "Notes on orbital transfers and the mechanics of short burns.", "url": page}},
		{"suggest-tags-empty.json", http.MethodGet, "/api/v1/suggest/tags?q=zzz", nil},
		{"suggest-mentions-query.json", http.MethodGet, "/api/v1/suggest/mentions?q=ada", nil},
		{"suggest-mentions-draft.json", http.MethodPost, "/api/v1/suggest/mentions", map[string]any{"title": "Call notes", "content": "Spoke with Ada Lovelace about the engine."}},
	} {
		code, raw = rec.do(req.method, req.path, req.body)
		require.Equal(t, http.StatusOK, code, "%s: %s", req.fixture, raw)
		rec.keep(req.fixture, raw)
	}
	code, raw = evaPeer(t, peer, SuggestQuery(f.Svc, service.SuggestKindTag, nil), http.MethodGet, "/api/v1/suggest/tags?q=orb", nil, nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	rec.keep("suggest-tags-restricted.json", raw)
	// A hosted model the operator allows, and drafts that refuse it
	// (no_hosted_model): the model is not called and each answer says
	// the draft went to none.
	hosted := &echoLLM{}
	service.WithSuggestModel(hosted, true)(f.Svc)
	f.Svc.Cfg.Providers.Suggest.AllowHosted = true
	for _, req := range []struct{ fixture, path string }{
		{"suggest-tags-no-hosted.json", "/api/v1/suggest/tags"},
		{"suggest-mentions-no-hosted.json", "/api/v1/suggest/mentions"},
	} {
		code, raw = rec.do(http.MethodPost, req.path, map[string]any{
			"title": "Orbital mechanics", "content": "Notes on orbital transfers and the mechanics of short burns, with Ada Lovelace.",
			"url": page, "no_hosted_model": true,
		})
		require.Equal(t, http.StatusOK, code, "%s: %s", req.fixture, raw)
		assert.Equal(t, service.SuggestModelNone, suggestModelOf(t, raw), req.fixture)
		rec.keep(req.fixture, raw)
	}
	assert.Empty(t, hosted.prompts, "a refused hosted model was called")
	service.WithSuggestModel(nil, false)(f.Svc)
	f.Svc.Cfg.Providers.Suggest.AllowHosted = false

	// PATCH /objects/{id}: set, change and clear the stance; each answer
	// is the stored object with its stance history. A restricted
	// principal's stance write is refused.
	for _, step := range []struct {
		fixture string
		stance  any
	}{
		{"objects-patch-stance.json", "lean-agree"},
		{"objects-patch-changed.json", "agree"},
		{"objects-patch-cleared.json", nil},
	} {
		code, raw = rec.do(http.MethodPatch, "/api/v1/objects/patch-target", map[string]any{"stance": step.stance})
		require.Equal(t, http.StatusOK, code, "%s: %s", step.fixture, raw)
		rec.keep(step.fixture, raw)
	}
	code, raw = evaPeer(t, peer, UpdateObject(f.Svc), http.MethodPatch, "/api/v1/objects/patch-target", map[string]any{"stance": "agree"}, map[string]string{"id": "patch-target"})
	require.Equal(t, http.StatusForbidden, code, "%s", raw)
	assert.Equal(t, CodeOwnerOnlyField, errorCode(t, raw))

	// PATCH /objects/{id} on a highlight: set the note and change the
	// colour, then clear both. A restricted principal's note or colour
	// write is refused, naming the field.
	for _, step := range []struct {
		fixture string
		body    map[string]any
	}{
		{"objects-patch-highlight.json", map[string]any{"note": "the burn is the point", "highlight_color": "cyan"}},
		{"objects-patch-highlight-cleared.json", map[string]any{"note": "", "highlight_color": nil}},
	} {
		code, raw = rec.do(http.MethodPatch, "/api/v1/objects/hl-second", step.body)
		require.Equal(t, http.StatusOK, code, "%s: %s", step.fixture, raw)
		rec.keep(step.fixture, raw)
	}
	for field, body := range map[string]map[string]any{
		"note":            {"note": "peer note"},
		"highlight_color": {"highlight_color": "yellow"},
	} {
		code, raw = evaPeer(t, peer, UpdateObject(f.Svc), http.MethodPatch, "/api/v1/objects/hl-first", body, map[string]string{"id": "hl-first"})
		require.Equal(t, http.StatusForbidden, code, "%s: %s", field, raw)
		assert.Equal(t, CodeOwnerOnlyField, errorCode(t, raw), field)
		assert.Contains(t, string(raw), `"field":"`+field+`"`)
	}

	for i, id := range rec.jobOrder {
		rec.ids[id] = fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1)
	}
	record := os.Getenv("EVA_RECORD") == "1"
	for _, name := range rec.order {
		got := pinLiveStamps(rec.normalise(rec.bodies[name]))
		path := filepath.Join(evaFixturesDir, name)
		if record {
			require.NoError(t, os.WriteFile(path, got, 0o600))
			continue
		}
		want, err := os.ReadFile(path)
		require.NoError(t, err, "missing fixture; record with EVA_RECORD=1")
		assert.Equal(t, string(want), string(got), "%s is stale; re-record with EVA_RECORD=1", name)
	}
}
