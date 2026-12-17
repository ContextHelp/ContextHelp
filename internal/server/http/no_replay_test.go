package http

import (
	"encoding/json"
	"net/http"
	"testing"
)

// A resend marked no_replay whose key names a failed job is answered 200
// with the job, status "failed" and replayed false; the job stays
// failed. On every keyed submission route.
func TestNoReplayAnswer(t *testing.T) {
	for _, tc := range []struct{ route, first, resend string }{
		{"/api/v1/analyze", `{"content":"nr analyze","type":"text","idempotency_key":"nr-1"}`,
			`{"content":"nr analyze","type":"text","idempotency_key":"nr-1","no_replay":true}`},
		{"/api/v1/capture/page", `{"url":"https://example.com/nr","content":"nr page","idempotency_key":"nr-2"}`,
			`{"url":"https://example.com/nr","content":"nr page","idempotency_key":"nr-2","no_replay":true}`},
		{"/api/v1/pipelines/enqueue", `{"content":"nr enqueue","type":"text","idempotency_key":"nr-3"}`,
			`{"content":"nr enqueue","type":"text","idempotency_key":"nr-3","no_replay":true}`},
	} {
		t.Run(tc.route, func(t *testing.T) {
			ts := newTestServerBundle(t)
			defer ts.Close()
			resp := post(t, ts.URL+tc.route, tc.first)
			var first map[string]any
			_ = json.NewDecoder(resp.Body).Decode(&first)
			resp.Body.Close()
			if resp.StatusCode != http.StatusAccepted {
				t.Fatalf("first: %d %v", resp.StatusCode, first)
			}
			id, _ := first["job_id"].(string)
			if err := ts.svc.Store(ownerCtx()).Jobs().Fail(ownerCtx(), id, "provider down"); err != nil {
				t.Fatal(err)
			}

			resp = post(t, ts.URL+tc.route, tc.resend)
			var got map[string]any
			_ = json.NewDecoder(resp.Body).Decode(&got)
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK || got["job_id"] != id || got["status"] != "failed" || got["replayed"] != false {
				t.Errorf("resend: %d %v", resp.StatusCode, got)
			}
			job, err := ts.svc.Store(ownerCtx()).Jobs().Get(ownerCtx(), id)
			if err != nil || job.Status != "failed" || job.ReplayCount != 0 {
				t.Errorf("job after resend: %+v %v", job, err)
			}
		})
	}
}
