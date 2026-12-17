package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

func TestCapturePage_MissingURL(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	handler := CapturePage(ts.svc)

	body, _ := json.Marshal(map[string]string{"title": "Test Page"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/capture/page", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rr.Code)
	}
}

func TestCapturePage_ValidRequest(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	handler := CapturePage(ts.svc)

	body, _ := json.Marshal(map[string]string{
		"url":     "https://example.com/article",
		"title":   "Example Article",
		"content": "The article body text.",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/capture/page", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusAccepted {
		t.Errorf("expected 202, got %d: %s", rr.Code, rr.Body.String())
	}
	var resp map[string]string
	json.NewDecoder(rr.Body).Decode(&resp)
	if resp["job_id"] == "" {
		t.Error("expected non-empty job_id")
	}
}

func TestCaptureSelection_MissingSelection(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	handler := CaptureSelection(ts.svc)

	body, _ := json.Marshal(map[string]string{"url": "https://example.com"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/capture/selection", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rr.Code)
	}
}

func TestListRecentCaptures(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	handler := ListRecentCaptures(ts.svc)

	// Called without the router, so the owner's viewer is attached by hand.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/capture/recent", nil).WithContext(ownerCtx())
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rr.Code)
	}
}

// A capture aimed at an archived pipeline is refused with 409.
func TestCapturePage_ArchivedPipelineConflicts(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	now := time.Now().Truncate(time.Second)
	if err := ts.svc.Store(ownerCtx()).Pipelines().Create(ownerCtx(), &storage.Pipeline{
		ID: "p-arch", Name: "user.archived", Archived: true, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	body, _ := json.Marshal(map[string]string{
		"url": "https://example.com/a", "title": "t", "content": "body", "pipeline": "user.archived",
	})
	resp, err := http.Post(ts.URL+"/api/v1/capture/page", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Errorf("expected 409, got %d", resp.StatusCode)
	}
}

// postCapture posts body to a capture endpoint through the router and
// returns the status and decoded response.
func postCapture(t *testing.T, ts *testServerBundle, path string, body map[string]any) (int, map[string]string) {
	t.Helper()
	raw, _ := json.Marshal(body)
	resp, err := http.Post(ts.URL+path, "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	out := map[string]string{}
	if err := json.Unmarshal(data, &out); err != nil {
		out["raw"] = string(data)
	}
	return resp.StatusCode, out
}

// Every capture body threads hints, mentions, note, profile, source_key
// and idempotency_key onto the enqueued job.
func TestCapture_PassesThroughSubmissionFields(t *testing.T) {
	cases := []struct {
		name string
		path string
		body map[string]any
	}{
		{"page", "/api/v1/capture/page", map[string]any{
			"url": "https://example.com/p", "title": "P", "content": "page body",
		}},
		{"selection", "/api/v1/capture/selection", map[string]any{
			"url": "https://example.com/s", "title": "S", "selection": "selected text",
			"pipeline": "text.short",
		}},
		{"element", "/api/v1/capture/element", map[string]any{
			"url": "https://example.com/e", "title": "E", "elements": []map[string]any{{"selector": "#main", "content": "element text"}},
			"pipeline": "text.short",
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := newTestServerBundle(t)
			defer ts.Close()
			tc.body["hints"] = []string{"research", "later"}
			tc.body["mentions"] = []string{"@client.acme"}
			tc.body["note"] = "kickoff notes"
			tc.body["profile"] = "founder"
			tc.body["source_key"] = "ext:" + tc.name
			tc.body["idempotency_key"] = "idem-" + tc.name

			code, resp := postCapture(t, ts, tc.path, tc.body)
			if code != http.StatusAccepted {
				t.Fatalf("expected 202, got %d: %v", code, resp)
			}
			job, err := ts.svc.Store(ownerCtx()).Jobs().Get(ownerCtx(), resp["job_id"])
			if err != nil || job == nil {
				t.Fatalf("job %q: %v", resp["job_id"], err)
			}
			if got := job.UserHints; len(got) != 2 || got[0] != "research" || got[1] != "later" {
				t.Errorf("UserHints = %v", got)
			}
			if got := job.UserMentions; len(got) != 1 || got[0] != "@client.acme" {
				t.Errorf("UserMentions = %v", got)
			}
			if job.UserNote != "kickoff notes" {
				t.Errorf("UserNote = %q", job.UserNote)
			}
			if job.UserProfile != "founder" {
				t.Errorf("UserProfile = %q", job.UserProfile)
			}
			if job.UserSourceKey != "ext:"+tc.name {
				t.Errorf("UserSourceKey = %q", job.UserSourceKey)
			}
			if job.IdempotencyKey != "idem-"+tc.name {
				t.Errorf("IdempotencyKey = %q", job.IdempotencyKey)
			}
		})
	}
}

// A replayed capture carrying the same idempotency_key resolves to the
// job the first post enqueued.
func TestCapture_IdempotentReplay(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	body := map[string]any{
		"url": "https://example.com/r", "title": "R", "content": "replayed body",
		"idempotency_key": "replay-1",
	}
	code1, first := postCapture(t, ts, "/api/v1/capture/page", body)
	code2, second := postCapture(t, ts, "/api/v1/capture/page", body)
	if code1 != http.StatusAccepted || code2 != http.StatusAccepted {
		t.Fatalf("expected 202/202, got %d/%d", code1, code2)
	}
	if first["job_id"] == "" || first["job_id"] != second["job_id"] {
		t.Errorf("job ids differ: %q vs %q", first["job_id"], second["job_id"])
	}
}

// A hint the tag rule refuses is the caller's to fix: 400, not 500.
func TestCapture_InvalidHintIsBadRequest(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	code, resp := postCapture(t, ts, "/api/v1/capture/selection", map[string]any{
		"url": "https://example.com/x", "selection": "text", "hints": []string{strings.Repeat("a", 300)},
	})
	if code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d: %v", code, resp)
	}
}

// /capture/recent lists URL-sourced jobs only: a text job with no source
// is left out, an http job and a URL-only page capture are listed.
func TestListRecentCaptures_URLSourcedOnly(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	now := time.Now().Truncate(time.Second)
	for id, source := range map[string]string{"recent-text": "", "recent-http": "https://example.com/x"} {
		if err := ts.svc.Store(ownerCtx()).Jobs().Create(ownerCtx(), &storage.Job{
			ID: id, Type: "ingest:text", Status: storage.JobPending, Payload: "p", Pipeline: "text.short",
			Source: source, MaxRetries: 1, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	}
	code, page := postCapture(t, ts, "/api/v1/capture/page", map[string]any{
		"url": "https://example.com/page", "title": "P",
	})
	if code != http.StatusAccepted {
		t.Fatalf("capture page: %d %v", code, page)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/capture/recent", nil).WithContext(ownerCtx())
	rr := httptest.NewRecorder()
	ListRecentCaptures(ts.svc).ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
	var resp struct {
		Items []storage.Job `json:"items"`
	}
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, j := range resp.Items {
		got[j.ID] = true
	}
	if got["recent-text"] {
		t.Error("text job with empty source listed")
	}
	if !got["recent-http"] {
		t.Error("http job not listed")
	}
	if !got[page["job_id"]] {
		t.Errorf("page capture %q not listed; items %v", page["job_id"], got)
	}
}

// postedJob posts body to path through the router, expects 202 and
// returns the enqueued job.
func postedJob(t *testing.T, path string, body map[string]any) *storage.Job {
	t.Helper()
	ts := newTestServerBundle(t)
	defer ts.Close()
	code, resp := postCapture(t, ts, path, body)
	if code != http.StatusAccepted {
		t.Fatalf("%s: expected 202, got %d: %v", path, code, resp)
	}
	job, err := ts.svc.Store(ownerCtx()).Jobs().Get(ownerCtx(), resp["job_id"])
	if err != nil || job == nil {
		t.Fatalf("job %q: %v", resp["job_id"], err)
	}
	return job
}

// fetchesSource reports whether the named pipeline runs a fetch step.
func fetchesSource(t *testing.T, svc *service.Service, name string) bool {
	t.Helper()
	p, err := svc.Pipes.Get(name)
	if err != nil {
		t.Fatalf("pipeline %q: %v", name, err)
	}
	for _, step := range p.Steps {
		if step.Name() == "url_fetcher" {
			return true
		}
	}
	return false
}

// A capture that supplies content is ingested as that content: an
// ingest:text job on a non-url pipeline (no server fetch to overwrite
// it), the URL as posted as its source.
func TestCapture_WithContentKeepsContentAndURLSource(t *testing.T) {
	const src = "https://example.com/members/post?id=7"
	const body = "# Post\n\nBody only visible when logged in."
	cases := []struct {
		name, path string
		body       map[string]any
	}{
		{"page", "/api/v1/capture/page", map[string]any{"url": src, "title": "Post", "content": body}},
		{"selection", "/api/v1/capture/selection", map[string]any{"url": src, "title": "Post", "selection": body}},
		{"element", "/api/v1/capture/element", map[string]any{"url": src, "title": "Post", "elements": []map[string]any{{"selector": "#x", "content": body}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := newTestServerBundle(t)
			defer ts.Close()
			code, resp := postCapture(t, ts, tc.path, tc.body)
			if code != http.StatusAccepted {
				t.Fatalf("expected 202, got %d: %v", code, resp)
			}
			job, err := ts.svc.Store(ownerCtx()).Jobs().Get(ownerCtx(), resp["job_id"])
			if err != nil || job == nil {
				t.Fatalf("job %q: %v", resp["job_id"], err)
			}
			if job.Type != "ingest:text" {
				t.Errorf("Type = %q, want ingest:text", job.Type)
			}
			if job.Source != src {
				t.Errorf("Source = %q, want %q", job.Source, src)
			}
			if job.Payload != body {
				t.Errorf("Payload = %q, want the posted content", job.Payload)
			}
			if strings.HasPrefix(job.Pipeline, "url.") || fetchesSource(t, ts.svc, job.Pipeline) {
				t.Errorf("Pipeline = %q, want a text pipeline without a fetch", job.Pipeline)
			}
		})
	}
}

// A page capture without content is fetched by the server: normal
// routing picks the url.* pipeline from the URL.
func TestCapturePage_WithoutContentRoutesToURLPipeline(t *testing.T) {
	for url, want := range map[string]string{
		"https://example.com/public":               "url.generic",
		"https://github.com/ideacrafterslabs/ctxt": "url.github.repo",
	} {
		job := postedJob(t, "/api/v1/capture/page", map[string]any{"url": url, "title": "Public"})
		if job.Type != "ingest:url" {
			t.Errorf("%s: Type = %q, want ingest:url", url, job.Type)
		}
		if job.Source != url || job.Payload != url {
			t.Errorf("%s: Source/Payload = %q/%q, want the page URL", url, job.Source, job.Payload)
		}
		if job.Pipeline != want {
			t.Errorf("%s: Pipeline = %q, want %q", url, job.Pipeline, want)
		}
	}
}

// An unknown pipeline name is refused with 422 PIPELINE_NOT_FOUND.
func TestCapture_UnknownPipelineIs422(t *testing.T) {
	const src = "https://example.com/p"
	for path, body := range map[string]map[string]any{
		"/api/v1/capture/page":      {"url": src, "content": "words", "pipeline": "no.such"},
		"/api/v1/capture/selection": {"url": src, "selection": "words", "pipeline": "no.such"},
		"/api/v1/capture/element":   {"url": src, "elements": []map[string]any{{"selector": "#x", "content": "words"}}, "pipeline": "no.such"},
	} {
		ts := newTestServerBundle(t)
		raw, _ := json.Marshal(body)
		resp, err := http.Post(ts.URL+path, "application/json", bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		var e ErrorEnvelope
		_ = json.NewDecoder(resp.Body).Decode(&e)
		resp.Body.Close()
		ts.Close()
		if resp.StatusCode != http.StatusUnprocessableEntity || e.Error.Code != "PIPELINE_NOT_FOUND" {
			t.Errorf("%s: got %d %q, want 422 PIPELINE_NOT_FOUND", path, resp.StatusCode, e.Error.Code)
		}
	}
}

// An omitted pipeline is left to the service's routing: the capture is
// accepted and lands on the pipeline /analyze picks for the same input.
func TestCapture_OmittedPipelineRoutesLikeAnalyze(t *testing.T) {
	const src = "https://example.com/routed"
	cases := []struct {
		name    string
		path    string
		body    map[string]any
		content string
	}{
		{"page", "/api/v1/capture/page", map[string]any{
			"url": src, "title": "R", "content": "page markdown body",
		}, "page markdown body"},
		{"selection", "/api/v1/capture/selection", map[string]any{
			"url": src, "title": "R", "selection": "selected words",
		}, "selected words"},
		{"element", "/api/v1/capture/element", map[string]any{
			"url": src, "title": "R", "elements": []map[string]any{{"selector": "#x", "content": "element words"}},
		}, "element words"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			captured := postedJob(t, tc.path, tc.body)
			analyzed := postedJob(t, "/api/v1/analyze", map[string]any{
				"content": tc.content, "type": "text", "source": src,
			})
			if captured.Pipeline == "" || captured.Pipeline != analyzed.Pipeline {
				t.Errorf("Pipeline = %q, /analyze picked %q", captured.Pipeline, analyzed.Pipeline)
			}
		})
	}
}

// /capture/recent lists page captures with and without content.
func TestListRecentCaptures_IncludesPageWithAndWithoutContent(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	_, withContent := postCapture(t, ts, "/api/v1/capture/page", map[string]any{
		"url": "https://example.com/a", "title": "A", "content": "extracted markdown",
	})
	_, urlOnly := postCapture(t, ts, "/api/v1/capture/page", map[string]any{
		"url": "https://example.com/b", "title": "B",
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/capture/recent", nil).WithContext(ownerCtx())
	rr := httptest.NewRecorder()
	ListRecentCaptures(ts.svc).ServeHTTP(rr, req)
	var resp struct {
		Items []storage.Job `json:"items"`
	}
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, j := range resp.Items {
		got[j.ID] = true
	}
	for _, id := range []string{withContent["job_id"], urlOnly["job_id"]} {
		if id == "" || !got[id] {
			t.Errorf("capture %q not listed; items %v", id, got)
		}
	}
}

// A capture that supplies content keeps it as text under the posted URL
// even when the content is itself a URL: no type flip to url, no source
// replacement, no pipeline that fetches.
func TestCapture_URLShapedContentStaysText(t *testing.T) {
	const page = "https://example.com/article"
	const link = "https://other.example/x"
	cases := []struct {
		name, path string
		body       map[string]any
	}{
		{"page", "/api/v1/capture/page", map[string]any{"url": page, "title": "A", "content": link}},
		{"selection", "/api/v1/capture/selection", map[string]any{"url": page, "title": "A", "selection": link}},
		{"element", "/api/v1/capture/element", map[string]any{"url": page, "title": "A", "elements": []map[string]any{{"selector": "a", "content": "  " + link + "\n"}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := newTestServerBundle(t)
			defer ts.Close()
			code, resp := postCapture(t, ts, tc.path, tc.body)
			if code != http.StatusAccepted {
				t.Fatalf("expected 202, got %d: %v", code, resp)
			}
			job, err := ts.svc.Store(ownerCtx()).Jobs().Get(ownerCtx(), resp["job_id"])
			if err != nil || job == nil {
				t.Fatalf("job %q: %v", resp["job_id"], err)
			}
			if job.Type != "ingest:text" {
				t.Errorf("Type = %q, want ingest:text", job.Type)
			}
			if job.Source != page {
				t.Errorf("Source = %q, want the posted url %q", job.Source, page)
			}
			if !strings.Contains(job.Payload, link) {
				t.Errorf("Payload = %q, want the posted content", job.Payload)
			}
			if strings.HasPrefix(job.Pipeline, "url.") || fetchesSource(t, ts.svc, job.Pipeline) {
				t.Errorf("Pipeline = %q, want a pipeline without a fetch", job.Pipeline)
			}
		})
	}
}

// Every capture body carries the stance onto the enqueued job.
func TestCapture_PassesThroughStance(t *testing.T) {
	for _, tc := range []struct {
		name string
		path string
		body map[string]any
	}{
		{"page", "/api/v1/capture/page", map[string]any{"url": "https://example.com/p", "content": "page body"}},
		{"selection", "/api/v1/capture/selection", map[string]any{"url": "https://example.com/s", "selection": "selected", "pipeline": "text.short"}},
		{"element", "/api/v1/capture/element", map[string]any{"url": "https://example.com/e", "elements": []map[string]any{{"selector": "#e", "content": "element text"}}, "pipeline": "text.short"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.body["stance"] = "lean-disagree"
			job := postedJob(t, tc.path, tc.body)
			if job.UserStance != storage.StanceLeanDisagree {
				t.Errorf("UserStance = %q", job.UserStance)
			}
		})
	}
}

// A stance outside the set is a 400 naming the allowed values, on every
// capture body.
func TestCapture_InvalidStanceIsBadRequest(t *testing.T) {
	for _, tc := range []struct {
		path string
		body map[string]any
	}{
		{"/api/v1/capture/page", map[string]any{"url": "https://example.com/p", "content": "page body"}},
		{"/api/v1/capture/selection", map[string]any{"url": "https://example.com/s", "selection": "selected"}},
		{"/api/v1/capture/element", map[string]any{"url": "https://example.com/e", "elements": []map[string]any{{"selector": "#e", "content": "element text"}}}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			ts := newTestServerBundle(t)
			defer ts.Close()
			tc.body["stance"] = "very-agree"
			code, resp := postCapture(t, ts, tc.path, tc.body)
			if code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d: %v", code, resp)
			}
			if raw, _ := json.Marshal(resp); !strings.Contains(string(raw), "lean-agree") {
				t.Errorf("error does not name the allowed set: %v", resp)
			}
		})
	}
}

// Supplied content with an explicit pipeline that fetches the source is
// refused with 422 PIPELINE_CONTENT_CONFLICT before anything is
// enqueued; the same pipeline on a page without content is accepted.
func TestCapture_ContentWithFetchingPipelineIs422(t *testing.T) {
	const src = "https://github.com/ideacrafterslabs/ctxt"
	cases := []struct {
		name, path string
		body       map[string]any
	}{
		{"page", "/api/v1/capture/page", map[string]any{"url": src, "content": "readme text", "pipeline": "url.generic"}},
		{"selection", "/api/v1/capture/selection", map[string]any{"url": src, "selection": "words", "pipeline": "url.repo"}},
		{"element", "/api/v1/capture/element", map[string]any{"url": src, "elements": []map[string]any{{"selector": "#x", "content": "words"}}, "pipeline": "url.github.repo"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := newTestServerBundle(t)
			defer ts.Close()
			raw, _ := json.Marshal(tc.body)
			resp, err := http.Post(ts.URL+tc.path, "application/json", bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			var e ErrorEnvelope
			_ = json.NewDecoder(resp.Body).Decode(&e)
			resp.Body.Close()
			if resp.StatusCode != http.StatusUnprocessableEntity || e.Error.Code != "PIPELINE_CONTENT_CONFLICT" {
				t.Fatalf("got %d %q, want 422 PIPELINE_CONTENT_CONFLICT", resp.StatusCode, e.Error.Code)
			}
			jobs, _, err := ts.svc.ListJobs(ownerCtx(), storage.JobFilter{Limit: 10})
			if err != nil {
				t.Fatal(err)
			}
			if len(jobs) != 0 {
				t.Errorf("%d job(s) enqueued, want none", len(jobs))
			}
		})
	}

	job := postedJob(t, "/api/v1/capture/page", map[string]any{"url": src, "pipeline": "url.generic"})
	if job.Pipeline != "url.generic" || job.Type != "ingest:url" {
		t.Errorf("page without content: %q %q, want url.generic ingest:url", job.Pipeline, job.Type)
	}
}

// principalViewer is a restricted viewer for principal id.
func principalViewer(t *testing.T, id string) sharing.Viewer {
	t.Helper()
	tpl, _ := sharing.Template(sharing.TemplateColleagues)
	v, err := sharing.Compile(sharing.Input{PrincipalID: id, Grants: []sharing.Grant{{ID: "g-" + id, Audience: "a", Policy: tpl}}})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// serveCaptureAs runs handler on body as viewer and returns the recorder.
func serveCaptureAs(t *testing.T, v sharing.Viewer, handler http.HandlerFunc, path string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequestWithContext(sharing.WithViewer(context.Background(), v), http.MethodPost, path, bytes.NewReader(raw))
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	return rr
}

// Idempotency keys are scoped to the submitting principal: a restricted
// principal's replay resolves to its own first job, never a 5xx; another
// principal, or the owner, reusing the key gets a job of its own.
func TestCapture_RestrictedIdempotentReplay(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	h := CapturePage(ts.svc)
	body := map[string]any{
		"url": "https://example.com/r", "title": "R", "content": "replayed body", "idempotency_key": "shared-key",
	}
	jobID := func(rr *httptest.ResponseRecorder) string {
		t.Helper()
		if rr.Code != http.StatusAccepted {
			t.Fatalf("expected 202, got %d: %s", rr.Code, rr.Body.String())
		}
		var out map[string]string
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil || out["job_id"] == "" {
			t.Fatalf("no job_id in %s", rr.Body.String())
		}
		return out["job_id"]
	}

	alice, bob := principalViewer(t, "prn_alice"), principalViewer(t, "prn_bob")
	a1 := jobID(serveCaptureAs(t, alice, h, "/api/v1/capture/page", body))
	a2 := jobID(serveCaptureAs(t, alice, h, "/api/v1/capture/page", body))
	if a1 != a2 {
		t.Errorf("restricted replay: job ids differ: %q vs %q", a1, a2)
	}
	b1 := jobID(serveCaptureAs(t, bob, h, "/api/v1/capture/page", body))
	if b1 == a1 {
		t.Error("another principal's key reuse resolved to the first principal's job")
	}
	o1 := jobID(serveCaptureAs(t, sharing.Unrestricted, h, "/api/v1/capture/page", body))
	o2 := jobID(serveCaptureAs(t, sharing.Unrestricted, h, "/api/v1/capture/page", body))
	if o1 == a1 || o1 == b1 {
		t.Error("the owner's key reuse resolved to a restricted principal's job")
	}
	if o1 != o2 {
		t.Errorf("owner replay: job ids differ: %q vs %q", o1, o2)
	}
}

// failingJobs is a JobStore whose Create and List fail with internal
// driver text.
type failingJobs struct{ storage.JobStore }

const internalErrText = "UNIQUE constraint failed: jobs.secret_internal_column"

func (failingJobs) Create(context.Context, *storage.Job) error {
	return errors.New(internalErrText)
}

func (failingJobs) List(context.Context, storage.JobFilter) ([]*storage.Job, int, error) {
	return nil, 0, errors.New(internalErrText)
}

// failingJobsDriver is a driver whose job store is failingJobs.
type failingJobsDriver struct{ storage.StorageDriver }

func (d failingJobsDriver) Jobs() storage.JobStore { return failingJobs{d.StorageDriver.Jobs()} }

// A 5xx on a capture endpoint carries a generic message and its code,
// never the internal error text.
func TestCapture_ServerErrorsDoNotEchoInternals(t *testing.T) {
	driver := failingJobsDriver{storageutil.NewTestDriver(t)}
	svc := service.New(driver, jobs.NewQueue(driver.Jobs()), builtins.Registry(), search.NewEngine(driver), "", nil)

	rr := serveCaptureAs(t, sharing.Unrestricted, CaptureSelection(svc), "/api/v1/capture/selection",
		map[string]any{"url": "https://example.com/x", "selection": "words"})
	assertGeneric5xx(t, rr, "ANALYZE_FAILED")

	req := httptest.NewRequest(http.MethodGet, "/api/v1/capture/recent", nil).WithContext(ownerCtx())
	rr = httptest.NewRecorder()
	ListRecentCaptures(svc).ServeHTTP(rr, req)
	assertGeneric5xx(t, rr, "LIST_FAILED")
}

func assertGeneric5xx(t *testing.T, rr *httptest.ResponseRecorder, code string) {
	t.Helper()
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d: %s", rr.Code, rr.Body.String())
	}
	var e ErrorEnvelope
	if err := json.Unmarshal(rr.Body.Bytes(), &e); err != nil {
		t.Fatal(err)
	}
	if e.Error.Code != code {
		t.Errorf("code = %q, want %q", e.Error.Code, code)
	}
	if strings.Contains(rr.Body.String(), "secret_internal_column") || strings.Contains(rr.Body.String(), "UNIQUE") {
		t.Errorf("body echoes internal error text: %s", rr.Body.String())
	}
}

// /capture/recent is owner-only: a restricted principal is answered 403
// NOT_SHARED, not a server error.
func TestListRecentCaptures_RestrictedIsForbidden(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	req := httptest.NewRequestWithContext(sharing.WithViewer(context.Background(), principalViewer(t, "prn_alice")),
		http.MethodGet, "/api/v1/capture/recent", nil)
	rr := httptest.NewRecorder()
	ListRecentCaptures(ts.svc).ServeHTTP(rr, req)
	var e ErrorEnvelope
	_ = json.Unmarshal(rr.Body.Bytes(), &e)
	if rr.Code != http.StatusForbidden || e.Error.Code != CodeNotShared {
		t.Errorf("got %d %q, want 403 %s", rr.Code, e.Error.Code, CodeNotShared)
	}
}

// idempotency_key and source_key over 512 bytes are refused with 400.
func TestCapture_KeyLengthLimits(t *testing.T) {
	long := strings.Repeat("k", service.MaxAnalyzeKeyBytes+1)
	for _, field := range []string{"idempotency_key", "source_key"} {
		ts := newTestServerBundle(t)
		code, resp := postCapture(t, ts, "/api/v1/capture/selection", map[string]any{
			"url": "https://example.com/x", "selection": "words", field: long,
		})
		ts.Close()
		if code != http.StatusBadRequest {
			t.Errorf("%s over limit: got %d %v, want 400", field, code, resp)
		}
	}
	ts := newTestServerBundle(t)
	defer ts.Close()
	ok := strings.Repeat("k", service.MaxAnalyzeKeyBytes)
	code, resp := postCapture(t, ts, "/api/v1/capture/selection", map[string]any{
		"url": "https://example.com/x", "selection": "words", "idempotency_key": ok, "source_key": ok,
	})
	if code != http.StatusAccepted {
		t.Errorf("keys at the limit: got %d %v, want 202", code, resp)
	}
}

// With no URL-sourced jobs /capture/recent answers an empty items array,
// never null, so a client can iterate it without a guard.
func TestListRecentCaptures_EmptyIsArray(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/capture/recent", nil).WithContext(ownerCtx())
	rr := httptest.NewRecorder()
	ListRecentCaptures(ts.svc).ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
	var resp map[string]json.RawMessage
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if got := string(resp["items"]); got != "[]" {
		t.Errorf("items = %s, want []", got)
	}
	if got := string(resp["total"]); got != "0" {
		t.Errorf("total = %s, want 0", got)
	}
}

// A restricted principal sending a stance is refused 403
// OWNER_ONLY_FIELD before anything is stored, on every capture body, the
// inbox, analyze, enqueue and PATCH: the stance is owner-private.
func TestStance_RestrictedPrincipalIsForbidden(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	alice := principalViewer(t, "prn_alice")
	patch := func(w http.ResponseWriter, r *http.Request) {
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("id", "any-object")
		UpdateObject(ts.svc).ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx)))
	}
	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
		path    string
		body    map[string]any
	}{
		{"page", CapturePage(ts.svc), "/api/v1/capture/page", map[string]any{"url": "https://example.com/p", "content": "page body"}},
		{"selection", CaptureSelection(ts.svc), "/api/v1/capture/selection", map[string]any{"url": "https://example.com/s", "selection": "selected"}},
		{"element", CaptureElement(ts.svc), "/api/v1/capture/element", map[string]any{"url": "https://example.com/e", "elements": []map[string]any{{"selector": "#e", "content": "element text"}}}},
		{"inbox", CaptureInbox(ts.svc), "/api/v1/inbox", map[string]any{"content": "inbox body"}},
		{"analyze", Analyze(ts.svc), "/api/v1/analyze", map[string]any{"content": "analyze body", "type": "text"}},
		{"enqueue", Enqueue(ts.svc), "/api/v1/pipelines/enqueue", map[string]any{"content": "enqueue body", "type": "text", "pipeline": "text.short"}},
		{"patch", patch, "/api/v1/objects/any-object", map[string]any{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.body["stance"] = "agree"
			method := http.MethodPost
			if tc.name == "patch" {
				method = http.MethodPatch
			}
			raw, _ := json.Marshal(tc.body)
			req := httptest.NewRequestWithContext(sharing.WithViewer(context.Background(), alice), method, tc.path, bytes.NewReader(raw))
			rr := httptest.NewRecorder()
			tc.handler.ServeHTTP(rr, req)
			var e ErrorEnvelope
			_ = json.Unmarshal(rr.Body.Bytes(), &e)
			if rr.Code != http.StatusForbidden || e.Error.Code != CodeOwnerOnlyField {
				t.Fatalf("got %d %q, want 403 %s: %s", rr.Code, e.Error.Code, CodeOwnerOnlyField, rr.Body.String())
			}
			if e.Error.Details["field"] != "stance" {
				t.Errorf("details = %v, want field stance", e.Error.Details)
			}
			jobs, _, err := ts.svc.ListJobs(ownerCtx(), storage.JobFilter{Limit: 10})
			if err != nil {
				t.Fatal(err)
			}
			objs, _, err := ts.svc.Store(ownerCtx()).Objects().List(ownerCtx(), storage.ObjectFilter{Status: "all"})
			if err != nil {
				t.Fatal(err)
			}
			if len(jobs) != 0 || len(objs) != 0 {
				t.Errorf("%d job(s), %d object(s) stored, want none", len(jobs), len(objs))
			}
		})
	}
}
