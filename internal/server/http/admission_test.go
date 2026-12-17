package http

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/admission"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// fixedAdmissionClock pins the service's admission clock, so a drained
// bucket stays drained for the test.
func fixedAdmissionClock(svc *service.Service) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	svc.SetAdmissionClock(func() time.Time { return at })
}

// Every admitted route answers an admission refusal alike: 429
// RATE_LIMITED with Retry-After and details naming the rule, and no job.
func TestAdmissionRefusalAnswer(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	fixedAdmissionClock(ts.svc)
	// The test router serves every request as the owner: drain the
	// owner's lookups through one route.
	for i := 0; i < service.LookupsPerMinute; i++ {
		resp := post(t, ts.URL+"/api/v1/importers/slack/run", `{"export_dir":"/x","dry_run":true}`)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("dry run %d: status %d", i, resp.StatusCode)
		}
	}
	routes := map[string]string{
		"/api/v1/analyze":               `{"content":"x","type":"text"}`,
		"/api/v1/pipelines/enqueue":     `{"content":"x","type":"text"}`,
		"/api/v1/capture/page":          `{"url":"https://example.com/p","content":"x"}`,
		"/api/v1/inbox":                 `{"content":"x"}`,
		"/api/v1/import":                `{"content":"{\"content\":\"x\",\"type\":\"text\"}","format":"jsonl"}`,
		"/api/v1/feeds/sync":            `{}`,
		"/api/v1/importers/slack/run":   `{"export_dir":"/x"}`,
		"/api/v1/importers/dropbox/run": `{"access_token":"t"}`,
		"/api/v1/importers/discord/run": `{"export_file":"/x.json"}`,
	}
	for route, body := range routes {
		resp := post(t, ts.URL+route, body)
		var env ErrorEnvelope
		_ = json.NewDecoder(resp.Body).Decode(&env)
		resp.Body.Close()
		if resp.StatusCode != http.StatusTooManyRequests {
			t.Errorf("%s: status %d, want 429", route, resp.StatusCode)
			continue
		}
		if secs, err := strconv.Atoi(resp.Header.Get("Retry-After")); err != nil || secs < 1 {
			t.Errorf("%s: Retry-After %q", route, resp.Header.Get("Retry-After"))
		}
		if env.Error.Code != CodeRateLimited || env.Error.Details["scope"] != "principal_lookup" ||
			env.Error.Details["limit"] != float64(service.LookupsPerMinute) || env.Error.Details["window_s"] != float64(60) {
			t.Errorf("%s: body %+v", route, env.Error)
		}
	}
}

func post(t *testing.T, url, body string) *http.Response {
	t.Helper()
	resp, err := http.Post(url, "application/json", bytes.NewBufferString(body))
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// An identical submission inside the dedup window is answered 200 with
// the earlier job, its age and deduplicated "content"; the first is 202.
func TestAdmissionDedupAnswer(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	for route, body := range map[string]string{
		"/api/v1/analyze":           `{"content":"same text","type":"text"}`,
		"/api/v1/pipelines/enqueue": `{"content":"same text","type":"text"}`,
		"/api/v1/capture/page":      `{"url":"https://example.com/p","content":"same page"}`,
	} {
		var first, second map[string]any
		resp := post(t, ts.URL+route, body)
		_ = json.NewDecoder(resp.Body).Decode(&first)
		resp.Body.Close()
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("%s first: status %d", route, resp.StatusCode)
		}
		resp = post(t, ts.URL+route, body)
		_ = json.NewDecoder(resp.Body).Decode(&second)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s second: status %d, want 200", route, resp.StatusCode)
		}
		if second["job_id"] != first["job_id"] || second["deduplicated"] != "content" {
			t.Errorf("%s second: body %v, first %v", route, second, first)
		}
		if _, ok := first["deduplicated"]; ok {
			t.Errorf("%s first: deduplicated set: %v", route, first)
		}
	}
}

// At its pending share the caller gets 429 principal_pending with its
// own count and Retry-After 60; the instance refusal is a 503 OVERLOADED
// whose body carries no instance counts.
func TestAdmissionPendingAnswers(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	now := time.Now().UTC()
	for i := 0; i < service.PrincipalMaxPending; i++ {
		if err := ts.svc.Store(ownerCtx()).Jobs().Create(ownerCtx(), &storage.Job{
			ID: "seed-" + strconv.Itoa(i), Type: "ingest:text", Status: storage.JobPending, Payload: "p",
			Pipeline: "text.short", MaxRetries: 3, CreatedAt: now, UpdatedAt: now, AdmissionScope: "owner",
		}); err != nil {
			t.Fatal(err)
		}
	}
	resp := post(t, ts.URL+"/api/v1/pipelines/enqueue", `{"content":"x","type":"text"}`)
	var env ErrorEnvelope
	_ = json.NewDecoder(resp.Body).Decode(&env)
	resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") != "60" {
		t.Fatalf("status %d, Retry-After %q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	d := env.Error.Details
	if env.Error.Code != CodeRateLimited || d["scope"] != "principal_pending" ||
		d["pending"] != float64(service.PrincipalMaxPending) || d["limit"] != float64(service.PrincipalMaxPending) {
		t.Errorf("body %+v", env.Error)
	}

	rec := httptest.NewRecorder()
	writeAdmissionRefusal(rec, &admission.OverloadedError{Pending: 512, MaxPending: 500, RetryAfter: 60 * time.Second})
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "60" {
		t.Fatalf("overload: status %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	env = ErrorEnvelope{}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if env.Error.Code != CodeOverloaded || len(env.Error.Details) != 1 || env.Error.Details["retry_after_s"] != float64(60) {
		t.Errorf("overload body %+v", env.Error)
	}
	if strings.Contains(rec.Body.String(), "512") || strings.Contains(rec.Body.String(), "pending") {
		t.Errorf("overload body names instance counts: %s", rec.Body.String())
	}
}

// postBurst posts n bodies at one instant and counts 202s and 429s
// (each 429 with Retry-After ≥ 1 and scope principal).
func postBurst(t *testing.T, url string, n int, body func(i int) string) (accepted, limited int) {
	t.Helper()
	for i := 0; i < n; i++ {
		resp := post(t, url, body(i))
		var env ErrorEnvelope
		_ = json.NewDecoder(resp.Body).Decode(&env)
		resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusAccepted:
			accepted++
		case http.StatusTooManyRequests:
			if secs, err := strconv.Atoi(resp.Header.Get("Retry-After")); err != nil || secs < 1 {
				t.Errorf("%s: Retry-After %q", url, resp.Header.Get("Retry-After"))
			}
			if env.Error.Details["scope"] != "principal" {
				t.Errorf("%s: details %v", url, env.Error.Details)
			}
			limited++
		default:
			t.Fatalf("%s %d: status %d", url, i, resp.StatusCode)
		}
	}
	return accepted, limited
}

// Loops over HTTP, as the owner the test router serves: 200 distinct
// enqueues or importer runs in one second → 120 × 202, 80 × 429.
func TestAdmissionLoopOverHTTP(t *testing.T) {
	for route, body := range map[string]func(i int) string{
		"/api/v1/pipelines/enqueue":   func(i int) string { return `{"content":"item ` + strconv.Itoa(i) + `","type":"text"}` },
		"/api/v1/importers/slack/run": func(int) string { return `{"export_dir":"/exports/slack"}` },
	} {
		t.Run(route, func(t *testing.T) {
			ts := newTestServerBundle(t)
			defer ts.Close()
			fixedAdmissionClock(ts.svc)
			ok, no := postBurst(t, ts.URL+route, 200, body)
			if ok != service.PerScopePerMinute || no != 80 {
				t.Errorf("accepted %d, limited %d; want 120, 80", ok, no)
			}
		})
	}
}

// Sync all feeds with 130 active feeds: 202 with the 120 admitted jobs,
// not_admitted 10 and Retry-After; with the bucket empty, 429 and no job.
func TestAdmissionSyncAllFeedsOverHTTP(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	fixedAdmissionClock(ts.svc)
	for i := 0; i < 130; i++ {
		if _, err := ts.svc.CreateFeed(ownerCtx(), "https://example.com/feed/"+strconv.Itoa(i)+".xml", "rss"); err != nil {
			t.Fatal(err)
		}
	}
	resp := post(t, ts.URL+"/api/v1/feeds/sync", `{}`)
	var body struct {
		JobIDs      []string `json:"job_ids"`
		NotAdmitted int      `json:"not_admitted"`
		RetryAfterS int      `json:"retry_after_s"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("status %d, Retry-After %q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	if len(body.JobIDs) != service.PerScopePerMinute || body.NotAdmitted != 10 || body.RetryAfterS < 1 {
		t.Errorf("body: %d jobs, not admitted %d, retry after %d", len(body.JobIDs), body.NotAdmitted, body.RetryAfterS)
	}
	resp = post(t, ts.URL+"/api/v1/feeds/sync", `{}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Errorf("empty bucket: status %d, want 429", resp.StatusCode)
	}
}

// A batch admission stops answers 202 with where to resume, the code and
// Retry-After.
func TestAdmissionBatchImportOverHTTP(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	fixedAdmissionClock(ts.svc)
	ts.svc.Pipes.Upsert("batch.import", &pipeline.Pipeline{PipelineName: "batch.import"})
	var b strings.Builder
	for i := 0; i < 150; i++ {
		b.WriteString(`{"content":"record ` + strconv.Itoa(i) + `","type":"text"}` + "\n")
	}
	raw, _ := json.Marshal(map[string]string{"content": b.String(), "format": "jsonl"})
	resp := post(t, ts.URL+"/api/v1/import", string(raw))
	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("status %d, Retry-After %q, body %v", resp.StatusCode, resp.Header.Get("Retry-After"), body)
	}
	if body["not_admitted_from"] != float64(service.PerScopePerMinute) || body["not_admitted_code"] != CodeRateLimited ||
		body["status"] != "partial" || body["completed"] != float64(service.PerScopePerMinute) {
		t.Errorf("body %v", body)
	}
	if s, ok := body["retry_after_s"].(float64); !ok || s < 1 {
		t.Errorf("retry_after_s %v", body["retry_after_s"])
	}
}
