package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// recordAnalyze records every request AnalyzeSubmission receives for the
// rest of the test.
func recordAnalyze(t *testing.T) *[]AnalyzeRequest {
	t.Helper()
	var got []AnalyzeRequest
	SetAnalyzeHook(t, func(req AnalyzeRequest) { got = append(got, req) })
	return &got
}

// captureKinds decodes body into each capture kind's wire type, as the
// adapters decode a request body, and submits it.
var captureKinds = []struct {
	kind   string
	submit func(ctx context.Context, svc *Service, body []byte) error
}{
	{"page", func(ctx context.Context, svc *Service, body []byte) error {
		var w CapturePageWire
		if err := json.Unmarshal(body, &w); err != nil {
			return err
		}
		_, err := svc.SubmitCapture(ctx, w)
		return err
	}},
	{"selection", func(ctx context.Context, svc *Service, body []byte) error {
		var w CaptureSelectionWire
		if err := json.Unmarshal(body, &w); err != nil {
			return err
		}
		_, err := svc.SubmitCapture(ctx, w)
		return err
	}},
	{"element", func(ctx context.Context, svc *Service, body []byte) error {
		var w CaptureElementWire
		if err := json.Unmarshal(body, &w); err != nil {
			return err
		}
		_, err := svc.SubmitCapture(ctx, w)
		return err
	}},
	{"item", func(ctx context.Context, svc *Service, body []byte) error {
		var w CaptureItemWire
		if err := json.Unmarshal(body, &w); err != nil {
			return err
		}
		_, err := svc.CaptureItem(ctx, w)
		return err
	}},
}

// kindBody is the smallest accepted body of kind with extra merged in.
func kindBody(t *testing.T, kind string, extra map[string]any) []byte {
	t.Helper()
	body := map[string]any{"url": "https://example.com/a", "title": "A page", "pipeline": "regr"}
	switch kind {
	case "page":
		body["content"] = "page text"
	case "selection":
		body["selection"] = "selected text"
	case "element":
		body["elements"] = []map[string]any{{"selector": "#main", "content": "element text"}}
	case "item":
		body = map[string]any{"content": "an item", "pipeline": "regr",
			"list": map[string]any{"url": "https://example.com/list"}, "fields": map[string]any{"title": "Item"}}
	}
	for k, v := range extra {
		body[k] = v
	}
	out, err := json.Marshal(body)
	require.NoError(t, err)
	return out
}

// Fields a capture body may not set are ignored, never applied:
// the AnalyzeRequest the service receives has each at its zero value or
// its kind-derived value.
func TestSubmitCapture_ServerSetFieldsNeverApplied(t *testing.T) {
	smuggled := map[string]any{
		"known_hash": "deadbeef", "raw": true, "force": true, "llm_timeout": "1s",
		"metadata": map[string]any{"x": 1}, "no_fanout": true, "data": map[string]any{"y": 2},
		"supplied_content": false, "page_source": "https://evil.example/", "list_of": "obj_evil",
		"SuppliedContent": false, "PageSource": "https://evil.example/", "anchor_override": true,
		"ambient_source": "x", "fingerprint": "x", "session_id": "x",
	}
	for _, k := range captureKinds {
		t.Run(k.kind, func(t *testing.T) {
			svc, _ := jpEnv(t)
			got := recordAnalyze(t)
			require.NoError(t, k.submit(ownerCtx(), svc, kindBody(t, k.kind, smuggled)))
			require.Len(t, *got, 1)
			req := (*got)[0]
			assert.Empty(t, req.KnownHash)
			assert.False(t, req.Raw)
			assert.False(t, req.Force)
			assert.Empty(t, req.LLMTimeout)
			assert.Empty(t, req.Metadata)
			assert.False(t, req.NoFanout)
			assert.True(t, req.SuppliedContent, "supplied text stays supplied")
			assert.NotEqual(t, "https://evil.example/", req.PageSource)
			assert.NotEqual(t, "obj_evil", req.listOf)
			assert.Empty(t, req.AmbientSource)
			assert.Empty(t, req.Fingerprint)
			assert.Empty(t, req.SessionID)
			if k.kind != "item" {
				assert.Empty(t, req.Data, "only an item carries data, from its fields")
			}
		})
	}
}

// SuppliedContent follows the capture kind, at today's values.
func TestSubmitCapture_SuppliedContentMatrix(t *testing.T) {
	cases := []struct {
		name string
		kind string
		body map[string]any
		want bool
	}{
		{"page with content", "page", nil, true},
		{"page without content", "page", map[string]any{"content": ""}, false},
		{"selection", "selection", nil, true},
		{"element", "element", nil, true},
		{"item", "item", nil, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			svc, _ := jpEnv(t)
			got := recordAnalyze(t)
			var submit func(context.Context, *Service, []byte) error
			for _, k := range captureKinds {
				if k.kind == c.kind {
					submit = k.submit
				}
			}
			require.NoError(t, submit(ownerCtx(), svc, kindBody(t, c.kind, c.body)))
			require.Len(t, *got, 1)
			assert.Equal(t, c.want, (*got)[0].SuppliedContent)
		})
	}
}

// Protection fields (encrypt, encrypt_scope, expires_at, expiry_scope, auth_state)
// reach AnalyzeRequest unchanged on every kind; absent, they are zero.
func TestSubmitCapture_ProtectionFieldsPassThrough(t *testing.T) {
	at := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)
	sent := map[string]any{
		"encrypt": true, "encrypt_scope": "PII and phone numbers",
		"expires_at": at.Format(time.RFC3339), "expiry_scope": "raw content, keep summary",
		"auth_state": "auth-marker-7f3",
	}
	for _, k := range captureKinds {
		t.Run(k.kind+" sent", func(t *testing.T) {
			svc, _ := jpEnv(t)
			kp, err := keys.NewMemory("k1")
			require.NoError(t, err)
			svc.keyProvider = kp
			got := recordAnalyze(t)
			require.NoError(t, k.submit(ownerCtx(), svc, kindBody(t, k.kind, sent)))
			require.Len(t, *got, 1)
			req := (*got)[0]
			assert.True(t, req.Encrypt)
			assert.Equal(t, "PII and phone numbers", req.EncryptScope)
			require.NotNil(t, req.ExpiresAt)
			assert.True(t, at.Equal(*req.ExpiresAt))
			assert.Equal(t, "raw content, keep summary", req.ExpiryScope)
			assert.Equal(t, "auth-marker-7f3", req.AuthState)
		})
		t.Run(k.kind+" absent", func(t *testing.T) {
			svc, _ := jpEnv(t)
			got := recordAnalyze(t)
			require.NoError(t, k.submit(ownerCtx(), svc, kindBody(t, k.kind, nil)))
			require.Len(t, *got, 1)
			req := (*got)[0]
			assert.False(t, req.Encrypt)
			assert.Empty(t, req.EncryptScope)
			assert.Nil(t, req.ExpiresAt)
			assert.Empty(t, req.ExpiryScope)
			assert.Empty(t, req.AuthState)
		})
	}
}

// The kind sets the rest: page text or a fetch, fragments linked part-of
// their page unless attached elsewhere, a selection's anchor, an item's
// source falling back to its list URL.
func TestSubmitCapture_KindDerivedFields(t *testing.T) {
	svc, _ := jpEnv(t)
	got := recordAnalyze(t)
	ctx := ownerCtx()

	_, err := svc.SubmitCapture(ctx, CapturePageWire{URL: "https://example.com/p", CaptureKeepWire: CaptureKeepWire{Pipeline: "regr"}})
	require.NoError(t, err)
	page := (*got)[0]
	assert.Equal(t, "url", page.Type)
	assert.Equal(t, "https://example.com/p", page.Content, "no content: the URL is fetched")
	assert.Empty(t, page.PageSource)

	anchor := &storage.QuoteAnchor{Exact: "selected text"}
	_, err = svc.SubmitCapture(ctx, CaptureSelectionWire{URL: "https://example.com/p", Title: "P", Selection: "selected text", Anchor: anchor,
		CaptureKeepWire: CaptureKeepWire{Pipeline: "regr"}})
	require.NoError(t, err)
	sel := (*got)[1]
	assert.Equal(t, "text", sel.Type)
	assert.Equal(t, "selected text", sel.Content)
	assert.Equal(t, "https://example.com/p", sel.Source)
	assert.Equal(t, "P", sel.SourceTitle)
	assert.Equal(t, "https://example.com/p", sel.PageSource, "linked part-of its page")
	assert.Equal(t, *anchor, sel.Anchor)

	_, err = svc.SubmitCapture(ctx, CaptureElementWire{URL: "https://example.com/p", Elements: []CaptureElement{{Selector: "#main", Content: "element text"}},
		CaptureKeepWire: CaptureKeepWire{Pipeline: "regr"}, CaptureSubmissionWire: CaptureSubmissionWire{AttachTo: "jp-vis"}})
	require.NoError(t, err)
	el := (*got)[2]
	assert.Empty(t, el.PageSource, "attached elsewhere: not part of the page")
	assert.Equal(t, "jp-vis", el.AttachTo)
	assert.Equal(t, storage.QuoteAnchor{}, el.Anchor)

	_, err = svc.CaptureItem(ctx, CaptureItemWire{Content: "an item", List: &ItemList{URL: "https://example.com/l"},
		CaptureKeepWire: CaptureKeepWire{Pipeline: "regr"}})
	require.NoError(t, err)
	assert.Equal(t, "https://example.com/l", (*got)[3].Source, "no link: sourced at the list")
}

// A body missing what its kind needs is refused before anything is
// looked up or enqueued, with the sentinel the adapter maps to today's
// code.
func TestSubmitCapture_Refusals(t *testing.T) {
	svc, driver := jpEnv(t)
	ctx := ownerCtx()
	cases := []struct {
		name   string
		submit func() error
		is     error
		msg    string
	}{
		{"page without url", func() error { _, err := svc.SubmitCapture(ctx, CapturePageWire{Content: "x"}); return err },
			ErrCaptureMissingURL, "url is required"},
		{"selection without selection", func() error {
			_, err := svc.SubmitCapture(ctx, CaptureSelectionWire{URL: "https://example.com"})
			return err
		}, ErrCaptureMissingSelection, "selection is required"},
		{"selection with empty anchor", func() error {
			_, err := svc.SubmitCapture(ctx, CaptureSelectionWire{URL: "https://example.com", Selection: "s", Anchor: &storage.QuoteAnchor{}})
			return err
		}, ErrInvalidSubmission, ""},
		{"element without elements", func() error {
			_, err := svc.SubmitCapture(ctx, CaptureElementWire{URL: "https://example.com"})
			return err
		}, ErrCaptureMissingElements, "elements is required"},
		{"element without content", func() error {
			_, err := svc.SubmitCapture(ctx, CaptureElementWire{URL: "https://example.com", Elements: []CaptureElement{{Selector: "#a"}}})
			return err
		}, ErrCaptureMissingContent, "elements[0].content is required"},
		{"item without content", func() error {
			_, err := svc.CaptureItem(ctx, CaptureItemWire{List: &ItemList{URL: "https://example.com/l"}})
			return err
		}, ErrCaptureMissingContent, "content is required"},
		{"item without list", func() error { _, err := svc.CaptureItem(ctx, CaptureItemWire{Content: "x"}); return err },
			ErrCaptureMissingList, "list.url is required"},
		{"item with empty list url", func() error {
			_, err := svc.CaptureItem(ctx, CaptureItemWire{Content: "x", List: &ItemList{}})
			return err
		}, ErrCaptureMissingList, "list.url is required"},
		{"item with source_key", func() error {
			_, err := svc.CaptureItem(ctx, CaptureItemWire{Content: "x", List: &ItemList{URL: "https://example.com/l"},
				CaptureSubmissionWire: CaptureSubmissionWire{SourceKey: "k"}})
			return err
		}, ErrInvalidSubmission, "source_key is not accepted on an item: send source"},
		{"item with attach_to", func() error {
			_, err := svc.CaptureItem(ctx, CaptureItemWire{Content: "x", List: &ItemList{URL: "https://example.com/l"},
				CaptureSubmissionWire: CaptureSubmissionWire{AttachTo: "jp-vis"}})
			return err
		}, ErrInvalidSubmission, "attach_to is not accepted on an item: it is linked to its list"},
		{"invalid feedback", func() error {
			_, err := svc.SubmitCapture(ctx, CapturePageWire{URL: "https://example.com", Content: "x",
				CaptureSubmissionWire: CaptureSubmissionWire{SuggestionsFeedback: []SuggestionFeedback{{Kind: "bogus", Value: "v"}}}})
			return err
		}, ErrInvalidSuggest, ""},
	}
	before := jobCount(t, driver)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.submit()
			require.ErrorIs(t, err, c.is)
			if c.msg != "" {
				assert.Equal(t, c.msg, err.Error())
			}
		})
	}
	assert.Equal(t, before, jobCount(t, driver), "nothing enqueued")
}

// Feedback from a caller other than the owner is refused before
// anything is enqueued.
func TestSubmitCapture_FeedbackOwnerOnly(t *testing.T) {
	svc, driver := jpEnv(t)
	before := jobCount(t, driver)
	_, err := svc.SubmitCapture(writerCtx(t, driver), CapturePageWire{URL: "https://example.com", Content: "x",
		CaptureKeepWire:       CaptureKeepWire{Pipeline: "regr"},
		CaptureSubmissionWire: CaptureSubmissionWire{SuggestionsFeedback: []SuggestionFeedback{{Kind: "tag", Value: "otters", Accepted: true}}}})
	require.ErrorIs(t, err, storage.ErrRestrictedViewer)
	assert.Equal(t, before, jobCount(t, driver))
}

// A replayed capture answers the first job and records its feedback
// once; a failed record keeps the capture and is reported, not returned.
func TestSubmitCapture_ReplayAnswersFirstJob(t *testing.T) {
	svc, _ := jpEnv(t)
	w := CapturePageWire{URL: "https://example.com", Content: "x", CaptureKeepWire: CaptureKeepWire{Pipeline: "regr"},
		CaptureSubmissionWire: CaptureSubmissionWire{IdempotencyKey: "same-key"}}
	first, err := svc.SubmitCapture(ownerCtx(), w)
	require.NoError(t, err)
	require.NotEmpty(t, first.JobID)
	again, err := svc.SubmitCapture(ownerCtx(), w)
	require.NoError(t, err)
	assert.Equal(t, first.JobID, again.JobID)
	assert.NoError(t, again.FeedbackErr)
}

// The served answer of a capture is {"job_id"} and of an item
// {"job_id", "list_id"} (202) or {"list_id", "object_id"} (200).
func TestCaptureResults_ServedShape(t *testing.T) {
	b, err := json.Marshal(CaptureResult{JobID: "j1", FeedbackErr: errors.New("dropped")})
	require.NoError(t, err)
	assert.JSONEq(t, `{"job_id":"j1"}`, string(b))

	b, err = json.Marshal(CaptureItemResult{JobID: "j1", ListID: "l1"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"job_id":"j1","list_id":"l1"}`, string(b))
	assert.True(t, CaptureItemResult{JobID: "j1"}.Accepted())

	b, err = json.Marshal(CaptureItemResult{ObjectID: "o1"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"object_id":"o1"}`, string(b))
	assert.False(t, CaptureItemResult{ObjectID: "o1"}.Accepted())
}

// Recent captures are the last 10 URL-sourced jobs, never nil.
func TestRecentCaptures(t *testing.T) {
	svc, _ := jpEnv(t)
	res, err := svc.RecentCaptures(ownerCtx())
	require.NoError(t, err)
	assert.NotNil(t, res.Items)
	assert.Equal(t, 0, res.Total)
	b, err := json.Marshal(res)
	require.NoError(t, err)
	assert.JSONEq(t, `{"items":[],"total":0}`, string(b))

	for i := 0; i < 12; i++ {
		_, err := svc.SubmitCapture(ownerCtx(), CapturePageWire{URL: "https://example.com/" + string(rune('a'+i)), Content: "x",
			CaptureKeepWire: CaptureKeepWire{Pipeline: "regr"}})
		require.NoError(t, err)
	}
	_, err = svc.AnalyzeSubmission(ownerCtx(), AnalyzeRequest{Content: "a note", Type: "text", Source: "doc:local", Pipeline: "regr"})
	require.NoError(t, err)
	res, err = svc.RecentCaptures(ownerCtx())
	require.NoError(t, err)
	assert.Equal(t, 10, res.Total)
	for _, j := range res.Items {
		assert.Contains(t, j.Source, "http")
	}
}

// Preview takes its wire: a missing URL is refused before any lookup.
func TestPreviewCapture_MissingURL(t *testing.T) {
	svc, _ := jpEnv(t)
	_, err := svc.PreviewCapture(ownerCtx(), CapturePreviewWire{})
	require.ErrorIs(t, err, ErrCaptureMissingURL)
}
