package http

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// TestCaptureInbox_PersistsProfileAndNote is a regression guard:
// the /api/v1/inbox endpoint must accept "profile" + "inbox_note" JSON
// fields and persist them onto the resulting KnowledgeObject as
// ProfileID + InboxNote. Previously "profile" was silently dropped
// at the JSON-decode boundary because the inline request struct had
// no field for it.
func TestCaptureInbox_PersistsProfileAndNote(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	handler := CaptureInbox(ts.svc)

	body, _ := json.Marshal(map[string]any{
		"content":    "raw inbox content",
		"type":       "text",
		"source":     "test",
		"inbox_note": "client kickoff 2026-Q2",
		"profile":    "founder",
		"hints":      []string{"research"},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/inbox", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rr.Code, rr.Body.String())
	}
	var resp map[string]any
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	id, _ := resp["id"].(string)
	if id == "" {
		t.Fatal("expected non-empty object id in response")
	}

	// Round-trip via the storage layer to confirm the values landed
	// where Service.CaptureToInbox is supposed to write them.
	obj, err := ts.svc.Store(ownerCtx()).Objects().Get(ownerCtx(), id)
	if err != nil {
		t.Fatalf("get persisted object: %v", err)
	}
	if obj.ProfileID != "founder" {
		t.Errorf("ProfileID = %q, want %q", obj.ProfileID, "founder")
	}
	if obj.InboxNote != "client kickoff 2026-Q2" {
		t.Errorf("InboxNote = %q, want %q", obj.InboxNote, "client kickoff 2026-Q2")
	}
	if obj.Status != "inbox" {
		t.Errorf("Status = %q, want %q", obj.Status, "inbox")
	}
}

// TestCaptureInbox_MissingContent is a sanity check that the handler
// rejects empty content with 400. Covers the InboxCaptureRequest happy
// path's pre-condition rather than the profile/note fields specifically.
func TestCaptureInbox_MissingContent(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	handler := CaptureInbox(ts.svc)

	body, _ := json.Marshal(map[string]any{"type": "text"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/inbox", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rr.Code)
	}
}

// POST /inbox stores the stance on the item and answers it; a value
// outside the set is a 400 naming the allowed values.
func TestCaptureInbox_Stance(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	post := func(stance any) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"content": "inbox body with stance", "stance": stance})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/inbox", bytes.NewReader(body)).WithContext(ownerCtx())
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		CaptureInbox(ts.svc).ServeHTTP(rr, req)
		return rr
	}

	rr := post("agree")
	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		ID     string `json:"id"`
		Stance string `json:"stance"`
	}
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp.Stance != "agree" {
		t.Errorf("response stance = %q", resp.Stance)
	}
	obj, err := ts.svc.Store(ownerCtx()).Objects().Get(ownerCtx(), resp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if obj.Stance == nil || *obj.Stance != storage.StanceAgree {
		t.Errorf("stored stance = %v", obj.Stance)
	}

	rr = post("mostly")
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), storage.StanceNames()) {
		t.Errorf("error does not name the allowed set: %s", rr.Body.String())
	}
}
