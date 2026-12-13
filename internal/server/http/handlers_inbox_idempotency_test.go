package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// inboxID returns the object id of a 201 inbox answer.
func inboxID(t *testing.T, rr *httptest.ResponseRecorder) string {
	t.Helper()
	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rr.Code, rr.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %s: %v", rr.Body.String(), err)
	}
	id, _ := out["id"].(string)
	if id == "" {
		t.Fatalf("no id in %s", rr.Body.String())
	}
	return id
}

// inboxTotal counts the inbox items the owner sees.
func inboxTotal(t *testing.T, ts *testServerBundle) int {
	t.Helper()
	_, total, err := ts.svc.ListInbox(ownerCtx(), service.InboxFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return total
}

// A replayed note carrying the same idempotency_key answers 201 with the
// note the first post stored, and stores nothing more.
func TestCaptureInbox_IdempotentReplay(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	h := CaptureInbox(ts.svc)
	body := map[string]any{"content": "remember this", "source": "ext", "idempotency_key": "note-1"}

	first := inboxID(t, serveCaptureAs(t, sharing.Unrestricted, h, "/api/v1/inbox", body))
	second := inboxID(t, serveCaptureAs(t, sharing.Unrestricted, h, "/api/v1/inbox", body))
	if first != second {
		t.Errorf("replay stored a second note: %q vs %q", first, second)
	}
	if n := inboxTotal(t, ts); n != 1 {
		t.Errorf("inbox holds %d items, want 1", n)
	}

	// A replay is answered from the record, not the body: a changed body
	// under the same key still answers the first note.
	body["content"] = "remember this, edited"
	if third := inboxID(t, serveCaptureAs(t, sharing.Unrestricted, h, "/api/v1/inbox", body)); third != first {
		t.Errorf("changed-body replay stored a new note %q", third)
	}
	if n := inboxTotal(t, ts); n != 1 {
		t.Errorf("inbox holds %d items, want 1", n)
	}
}

// Keys are scoped to the submitting principal: a restricted principal's
// replay resolves to its own note, which it cannot read while it is in
// the inbox (409, nothing stored again); another principal, or the
// owner, reusing the key gets a note of its own.
func TestCaptureInbox_IdempotencyKeyScopedToPrincipal(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	h := CaptureInbox(ts.svc)
	// Distinct content: identical content is one object whoever posts it.
	note := func(content string) map[string]any {
		return map[string]any{"content": content, "idempotency_key": "shared-key"}
	}

	alice, bob := principalViewer(t, "prn_alice"), principalViewer(t, "prn_bob")
	a1 := inboxID(t, serveCaptureAs(t, alice, h, "/api/v1/inbox", note("alice's note")))
	if rr := serveCaptureAs(t, alice, h, "/api/v1/inbox", note("alice's note")); rr.Code != http.StatusConflict {
		t.Errorf("restricted replay of an inbox note: expected 409, got %d: %s", rr.Code, rr.Body.String())
	}
	b1 := inboxID(t, serveCaptureAs(t, bob, h, "/api/v1/inbox", note("bob's note")))
	if b1 == a1 {
		t.Error("another principal's key reuse resolved to the first principal's note")
	}
	o1 := inboxID(t, serveCaptureAs(t, sharing.Unrestricted, h, "/api/v1/inbox", note("owner's note")))
	o2 := inboxID(t, serveCaptureAs(t, sharing.Unrestricted, h, "/api/v1/inbox", note("owner's note")))
	if o1 == a1 || o1 == b1 {
		t.Error("the owner's key reuse resolved to a restricted principal's note")
	}
	if o1 != o2 {
		t.Errorf("owner replay: ids differ: %q vs %q", o1, o2)
	}
	if n := inboxTotal(t, ts); n != 3 {
		t.Errorf("inbox holds %d items, want 3", n)
	}
}

// A key over the limit is the caller's to fix: 400, nothing stored. A
// key at the limit is accepted.
func TestCaptureInbox_IdempotencyKeyOverLimit(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	h := CaptureInbox(ts.svc)

	rr := serveCaptureAs(t, sharing.Unrestricted, h, "/api/v1/inbox", map[string]any{
		"content": "x", "idempotency_key": strings.Repeat("k", service.MaxAnalyzeKeyBytes+1),
	})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "idempotency_key") {
		t.Errorf("error does not name the field: %s", rr.Body.String())
	}
	if n := inboxTotal(t, ts); n != 0 {
		t.Errorf("refused post stored %d items", n)
	}
	inboxID(t, serveCaptureAs(t, sharing.Unrestricted, h, "/api/v1/inbox", map[string]any{
		"content": "x", "idempotency_key": strings.Repeat("k", service.MaxAnalyzeKeyBytes),
	}))
}

// A restricted caller whose principal is unresolved shares its recorded
// principal with every other such caller: its key is neither stored nor
// matched, so each post is a note of its own.
func TestCaptureInbox_UnresolvedPrincipalNotDeduped(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	h := CaptureInbox(ts.svc)
	// Distinct content: identical content is one object whoever posts it.
	a := inboxID(t, serveCaptureAs(t, sharing.Viewer{}, h, "/api/v1/inbox", map[string]any{"content": "first", "idempotency_key": "k"}))
	b := inboxID(t, serveCaptureAs(t, sharing.Viewer{}, h, "/api/v1/inbox", map[string]any{"content": "second", "idempotency_key": "k"}))
	if a == b {
		t.Errorf("unresolved callers deduped onto one note %q", a)
	}
	jobs, _, err := ts.svc.Store(ownerCtx()).Jobs().List(ownerCtx(), storage.JobFilter{})
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		if j.IdempotencyKey != "" {
			t.Errorf("unresolved caller's key stored on job %s", j.ID)
		}
	}
}

// A key the principal already spent on a capture names that submission,
// not a note: the inbox answers 409 and stores nothing.
func TestCaptureInbox_KeyOfAnotherSubmissionConflicts(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	code, _ := postCapture(t, ts, "/api/v1/capture/page", map[string]any{
		"url": "https://example.com/p", "content": "page", "idempotency_key": "spent",
	})
	if code != http.StatusAccepted {
		t.Fatalf("capture: %d", code)
	}
	rr := serveCaptureAs(t, sharing.Unrestricted, CaptureInbox(ts.svc), "/api/v1/inbox",
		map[string]any{"content": "note", "idempotency_key": "spent"})
	if rr.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d: %s", rr.Code, rr.Body.String())
	}
	if n := inboxTotal(t, ts); n != 0 {
		t.Errorf("conflicting post stored %d items", n)
	}
}

// replayStanceNote posts a keyed note as v without a stance, then replays
// it carrying stance; it answers the first note's id and the replay.
func replayStanceNote(t *testing.T, ts *testServerBundle, v sharing.Viewer, key string, stance any) (string, *httptest.ResponseRecorder) {
	t.Helper()
	h := CaptureInbox(ts.svc)
	body := map[string]any{"content": "a note to replay under " + key, "idempotency_key": key}
	first := inboxID(t, serveCaptureAs(t, v, h, "/api/v1/inbox", body))
	body["stance"] = stance
	return first, serveCaptureAs(t, v, h, "/api/v1/inbox", body)
}

// assertNoStance fails when the object id carries a stance or history, or
// the inbox holds other than one item.
func assertNoStance(t *testing.T, ts *testServerBundle, id string) {
	t.Helper()
	obj, err := ts.svc.GetObject(ownerCtx(), id)
	if err != nil {
		t.Fatal(err)
	}
	if obj.Stance != nil {
		t.Errorf("replay applied stance %q", *obj.Stance)
	}
	if len(obj.StanceHistory) != 0 {
		t.Errorf("replay appended stance history: %+v", obj.StanceHistory)
	}
	if n := inboxTotal(t, ts); n != 1 {
		t.Errorf("inbox holds %d items, want 1", n)
	}
}

// A replay carrying a valid stance is answered from the record like any
// other replay: the first note unchanged, no stance set, no history.
func TestCaptureInbox_ReplayWithStanceNotApplied(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	first, rr := replayStanceNote(t, ts, sharing.Unrestricted, "note-st", "agree")
	if again := inboxID(t, rr); again != first {
		t.Fatalf("replay stored a new note %q, want %q", again, first)
	}
	var resp map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if s, ok := resp["stance"]; ok && s != nil && s != "" {
		t.Errorf("replay answered stance %v, want the first note's (none)", s)
	}
	assertNoStance(t, ts, first)
}

// The stance on a replay is still validated: a value outside the set is a
// 400 naming it, and the note is untouched.
func TestCaptureInbox_ReplayWithInvalidStance(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	first, rr := replayStanceNote(t, ts, sharing.Unrestricted, "note-bad", "mostly")
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), storage.StanceNames()) {
		t.Errorf("error does not name the allowed set: %s", rr.Body.String())
	}
	assertNoStance(t, ts, first)
}

// A restricted caller's replay carrying a stance is a 403
// OWNER_ONLY_FIELD, not the 409 its stanceless replay answers.
func TestCaptureInbox_RestrictedReplayWithStance(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	first, rr := replayStanceNote(t, ts, principalViewer(t, "prn_alice"), "note-r", "agree")
	var e ErrorEnvelope
	_ = json.Unmarshal(rr.Body.Bytes(), &e)
	if rr.Code != http.StatusForbidden || e.Error.Code != CodeOwnerOnlyField {
		t.Fatalf("got %d %q, want 403 %s: %s", rr.Code, e.Error.Code, CodeOwnerOnlyField, rr.Body.String())
	}
	assertNoStance(t, ts, first)
}
