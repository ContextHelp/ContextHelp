package http

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/service"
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
