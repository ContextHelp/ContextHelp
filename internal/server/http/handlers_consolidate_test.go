package http

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// POST /consolidate answers a knowledge set even over an empty instance,
// says what its seed search could not run, and refuses a malformed
// request as 400 INVALID_REQUEST.
func TestConsolidate_Handler(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	resp, err := http.Post(ts.URL+"/api/v1/consolidate", "application/json", strings.NewReader(`{"query":"anything","language":"fr"}`))
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Query      string            `json:"query"`
		Language   string            `json:"language"`
		Statements []json.RawMessage `json:"statements"`
		Coverage   struct {
			Basis        string `json:"basis"`
			LinkCoverage string `json:"link_coverage"`
		} `json:"coverage"`
		Semantic struct {
			Status string `json:"status"`
		} `json:"semantic"`
	}
	err = json.NewDecoder(resp.Body).Decode(&body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d, decode %v", resp.StatusCode, err)
	}
	if body.Language != "fr" || body.Statements == nil || body.Coverage.LinkCoverage != "none" || body.Semantic.Status != "no_default_model" {
		t.Fatalf("body = %+v", body)
	}

	for payload, why := range map[string]string{
		`{"query":""}`:                  "empty query",
		`{"query":"x","language":"xx"}`: "unsupported language",
		`{"query":"x","cursor":"zz"}`:   "bad cursor",
		`{"query":"x","bogus":true}`:    "unknown field",
	} {
		resp, err := http.Post(ts.URL+"/api/v1/consolidate", "application/json", strings.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		var env ErrorEnvelope
		derr := json.NewDecoder(resp.Body).Decode(&env)
		resp.Body.Close()
		if derr != nil || resp.StatusCode != http.StatusBadRequest || env.Error.Code != "INVALID_REQUEST" {
			t.Errorf("%s: status %d, envelope %+v, decode %v", why, resp.StatusCode, env, derr)
		}
	}
}
