package http

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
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

// Every capture body threads hints, note, profile, source_key and
// idempotency_key onto the enqueued job.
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
			"url": "https://example.com/e", "title": "E", "selector": "#main", "content": "element text",
			"pipeline": "text.short",
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := newTestServerBundle(t)
			defer ts.Close()
			tc.body["hints"] = []string{"research", "later"}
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
