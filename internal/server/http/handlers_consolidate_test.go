package http

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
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

func TestConsolidate_HandlerScopeErrorsAndSingularAlias(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	epIn := &storage.KnowledgeObject{
		ID: "ep-in", Type: "note", RawContent: "Morning sunlight sets circadian rhythm.",
		TextContent: "Morning sunlight sets circadian rhythm.", CreatedAt: now, UpdatedAt: now,
	}
	epOut := &storage.KnowledgeObject{
		ID: "ep-out", Type: "note", RawContent: "Evening caffeine disrupts circadian rhythm.",
		TextContent: "Evening caffeine disrupts circadian rhythm.", CreatedAt: now, UpdatedAt: now,
	}
	for _, o := range []*storage.KnowledgeObject{epIn, epOut} {
		if err := ts.driver.Objects().Create(ctx, o); err != nil {
			t.Fatal(err)
		}
	}
	colA := &storage.Collection{ID: "col_a", Kind: storage.CollectionKindSelection, Name: "Huberman Lab", Medium: storage.MediumPodcast}
	colB := &storage.Collection{ID: "col_b", Kind: storage.CollectionKindSelection, Name: "Huberman Sleep", Medium: storage.MediumPodcast}
	for _, c := range []*storage.Collection{colA, colB} {
		if err := ts.driver.Collections().Create(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ts.driver.Collections().AddItem(ctx, &storage.CollectionItem{
		CollectionID: colA.ID, ObjectID: epIn.ID, ItemKey: epIn.ID, Home: true,
	}); err != nil {
		t.Fatal(err)
	}

	// Singular "collection" alias works and restricts to colA.
	resp, err := http.Post(ts.URL+"/api/v1/consolidate", "application/json",
		strings.NewReader(`{"query":"circadian rhythm","collection":"huberman-lab"}`))
	if err != nil {
		t.Fatal(err)
	}
	var okBody struct {
		Statements []struct {
			Evidence []struct {
				ObjectID string `json:"object_id"`
			} `json:"evidence"`
		} `json:"statements"`
	}
	err = json.NewDecoder(resp.Body).Decode(&okBody)
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || len(okBody.Statements) != 1 || okBody.Statements[0].Evidence[0].ObjectID != epIn.ID {
		t.Fatalf("scoped ok: status %d err %v body %+v", resp.StatusCode, err, okBody)
	}

	// Error status mapping: unknown collection -> 404, ambiguous -> 409, unknown object -> 404, out-of-collection object -> 400.
	cases := map[string]struct {
		status int
		code   string
	}{
		`{"query":"circadian","collection":"does-not-exist"}`:                    {http.StatusNotFound, CodeNotFound},
		`{"query":"circadian","collection":"huberman"}`:                          {http.StatusConflict, CodeAmbiguousCollection},
		`{"query":"circadian","object":"missing-id"}`:                            {http.StatusNotFound, CodeNotFound},
		`{"query":"circadian","collection":"huberman-lab","objects":["ep-out"]}`: {http.StatusBadRequest, "INVALID_REQUEST"},
	}
	for payload, want := range cases {
		resp, err := http.Post(ts.URL+"/api/v1/consolidate", "application/json", strings.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		var env ErrorEnvelope
		_ = json.NewDecoder(resp.Body).Decode(&env)
		resp.Body.Close()
		if resp.StatusCode != want.status || env.Error.Code != want.code {
			t.Errorf("%s: got %d/%s, want %d/%s", payload, resp.StatusCode, env.Error.Code, want.status, want.code)
		}
	}
}
