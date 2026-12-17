package http

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// feedbackFixture is a service over a driver the test can read
// suggestion feedback and jobs from.
type feedbackFixture struct {
	driver storage.StorageDriver
	svc    *service.Service
}

func newFeedbackFixture(t *testing.T, wrap func(storage.StorageDriver) storage.StorageDriver) feedbackFixture {
	t.Helper()
	base := storageutil.NewTestDriver(t)
	driver := base
	if wrap != nil {
		driver = wrap(base)
	}
	svc := service.New(driver, jobs.NewQueue(driver.Jobs()), builtins.Registry(), search.NewEngine(driver), "", nil)
	return feedbackFixture{driver: base, svc: svc}
}

// tallies is principal's stored feedback for kind and keys.
func (f feedbackFixture) tallies(t *testing.T, principal, kind string, keys ...string) map[string]storage.SuggestTally {
	t.Helper()
	p, ok := f.driver.(storage.SuggestFeedbackProvider)
	if !ok {
		t.Fatal("test driver keeps no suggestion feedback")
	}
	got, err := p.SuggestFeedback().Tallies(context.Background(), principal, kind, keys)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// jobCount is how many jobs the store holds.
func (f feedbackFixture) jobCount(t *testing.T) int {
	t.Helper()
	_, total, err := f.driver.Jobs().List(context.Background(), storage.JobFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return total
}

// captureBodies are one valid body per capture endpoint.
func captureBodies() []struct {
	name, path string
	handler    func(*service.Service) http.HandlerFunc
	body       map[string]any
} {
	return []struct {
		name, path string
		handler    func(*service.Service) http.HandlerFunc
		body       map[string]any
	}{
		{"page", "/api/v1/capture/page", CapturePage, map[string]any{
			"url": "https://example.com/p", "title": "P", "content": "page body",
		}},
		{"selection", "/api/v1/capture/selection", CaptureSelection, map[string]any{
			"url": "https://example.com/s", "selection": "selected text", "pipeline": "text.short",
		}},
		{"element", "/api/v1/capture/element", CaptureElement, map[string]any{
			"url": "https://example.com/e", "elements": []map[string]any{{"selector": "#main", "content": "element text"}}, "pipeline": "text.short",
		}},
	}
}

func sampleFeedback() []map[string]any {
	return []map[string]any{
		{"value": "research", "kind": "tag", "accepted": true},
		{"value": "@person.ada-lovelace", "kind": "mention", "accepted": false},
	}
}

// Every capture body carries suggestions_feedback; an accepted capture
// records it for the owner.
func TestCapture_RecordsSuggestionsFeedback(t *testing.T) {
	for _, tc := range captureBodies() {
		t.Run(tc.name, func(t *testing.T) {
			f := newFeedbackFixture(t, nil)
			tc.body["suggestions_feedback"] = sampleFeedback()
			rr := serveCaptureAs(t, sharing.Unrestricted, tc.handler(f.svc), tc.path, tc.body)
			if rr.Code != http.StatusAccepted {
				t.Fatalf("expected 202, got %d: %s", rr.Code, rr.Body.String())
			}
			if got := f.tallies(t, "", "tag", "research")["research"]; got.Accepted != 1 || got.Dismissed != 0 {
				t.Errorf("tag tally = %+v, want 1 accepted", got)
			}
			m := "@person.ada-lovelace"
			if got := f.tallies(t, "", "mention", m)[m]; got.Accepted != 0 || got.Dismissed != 1 {
				t.Errorf("mention tally = %+v, want 1 dismissed", got)
			}
		})
	}
}

// A capture that is not accepted records none of its feedback.
func TestCapture_FeedbackNotRecordedOnRefusedCapture(t *testing.T) {
	f := newFeedbackFixture(t, nil)
	for name, body := range map[string]map[string]any{
		"unknown pipeline": {"url": "https://example.com/x", "selection": "words", "pipeline": "no.such.pipeline"},
		"invalid hint":     {"url": "https://example.com/x", "selection": "words", "hints": []string{strings.Repeat("a", 300)}},
	} {
		body["suggestions_feedback"] = sampleFeedback()
		rr := serveCaptureAs(t, sharing.Unrestricted, CaptureSelection(f.svc), "/api/v1/capture/selection", body)
		if rr.Code == http.StatusAccepted {
			t.Fatalf("%s: capture accepted: %s", name, rr.Body.String())
		}
	}
	if got := f.tallies(t, "", "tag", "research"); len(got) != 0 {
		t.Errorf("refused captures recorded feedback: %+v", got)
	}
}

// Invalid feedback refuses the capture with 400 before any job exists,
// and records none of the valid items beside it.
func TestCapture_InvalidFeedbackIsBadRequest(t *testing.T) {
	for name, item := range map[string]map[string]any{
		"unknown kind": {"value": "go", "kind": "topic", "accepted": true},
		"bad mention":  {"value": "ada lovelace", "kind": "mention", "accepted": true},
		"bad tag":      {"value": "a,b", "kind": "tag", "accepted": true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFeedbackFixture(t, nil)
			rr := serveCaptureAs(t, sharing.Unrestricted, CapturePage(f.svc), "/api/v1/capture/page", map[string]any{
				"url": "https://example.com/p", "content": "page body",
				"suggestions_feedback": []map[string]any{{"value": "research", "kind": "tag", "accepted": true}, item},
			})
			if rr.Code != http.StatusBadRequest || errorCode(t, rr.Body.Bytes()) != "INVALID_REQUEST" {
				t.Fatalf("got %d %q, want 400 INVALID_REQUEST: %s", rr.Code, errorCode(t, rr.Body.Bytes()), rr.Body.String())
			}
			if n := f.jobCount(t); n != 0 {
				t.Errorf("%d jobs created", n)
			}
			if got := f.tallies(t, "", "tag", "research"); len(got) != 0 {
				t.Errorf("feedback recorded: %+v", got)
			}
		})
	}
	f := newFeedbackFixture(t, nil)
	tooMany := make([]map[string]any, service.SuggestFeedbackMax+1)
	for i := range tooMany {
		tooMany[i] = map[string]any{"value": "go", "kind": "tag", "accepted": true}
	}
	rr := serveCaptureAs(t, sharing.Unrestricted, CaptureElement(f.svc), "/api/v1/capture/element", map[string]any{
		"url": "https://example.com/e", "content": "text", "pipeline": "text.short", "suggestions_feedback": tooMany,
	})
	if rr.Code != http.StatusBadRequest || f.jobCount(t) != 0 {
		t.Errorf("over the item cap: got %d, %d jobs; want 400, none", rr.Code, f.jobCount(t))
	}
}

// Feedback is the owner's: a restricted caller sending any is refused
// 403 NOT_SHARED before a job exists; without feedback it captures.
func TestCapture_RestrictedFeedbackIsForbidden(t *testing.T) {
	for _, tc := range captureBodies() {
		t.Run(tc.name, func(t *testing.T) {
			f := newFeedbackFixture(t, nil)
			alice := principalViewer(t, "prn_alice")
			body := map[string]any{"suggestions_feedback": sampleFeedback()}
			for k, v := range tc.body {
				body[k] = v
			}
			rr := serveCaptureAs(t, alice, tc.handler(f.svc), tc.path, body)
			if rr.Code != http.StatusForbidden || errorCode(t, rr.Body.Bytes()) != CodeNotShared {
				t.Fatalf("got %d %q, want 403 %s: %s", rr.Code, errorCode(t, rr.Body.Bytes()), CodeNotShared, rr.Body.String())
			}
			if n := f.jobCount(t); n != 0 {
				t.Errorf("%d jobs created", n)
			}
			for _, p := range []string{"", "prn_alice"} {
				if got := f.tallies(t, p, "tag", "research"); len(got) != 0 {
					t.Errorf("principal %q: feedback recorded: %+v", p, got)
				}
			}
			if rr := serveCaptureAs(t, alice, tc.handler(f.svc), tc.path, tc.body); rr.Code != http.StatusAccepted {
				t.Errorf("without feedback: got %d, want 202: %s", rr.Code, rr.Body.String())
			}
		})
	}
}

// noFeedbackDriver is a driver that keeps no suggestion feedback, so
// recording it fails.
type noFeedbackDriver struct{ storage.StorageDriver }

// A capture accepted is answered 202 even when its feedback cannot be
// recorded.
func TestCapture_FeedbackRecordFailureKeepsAccepted(t *testing.T) {
	f := newFeedbackFixture(t, func(d storage.StorageDriver) storage.StorageDriver { return noFeedbackDriver{d} })
	rr := serveCaptureAs(t, sharing.Unrestricted, CapturePage(f.svc), "/api/v1/capture/page", map[string]any{
		"url": "https://example.com/p", "content": "page body", "suggestions_feedback": sampleFeedback(),
	})
	if rr.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d: %s", rr.Code, rr.Body.String())
	}
	if n := f.jobCount(t); n != 1 {
		t.Errorf("%d jobs, want 1", n)
	}
}

// A replayed capture (same idempotency_key) resolves to the first job
// and does not count its feedback again.
func TestCapture_ReplayDoesNotRecountFeedback(t *testing.T) {
	f := newFeedbackFixture(t, nil)
	body := map[string]any{
		"url": "https://example.com/p", "content": "page body", "idempotency_key": "replay-fb",
		"suggestions_feedback": sampleFeedback(),
	}
	for range 2 {
		if rr := serveCaptureAs(t, sharing.Unrestricted, CapturePage(f.svc), "/api/v1/capture/page", body); rr.Code != http.StatusAccepted {
			t.Fatalf("expected 202, got %d: %s", rr.Code, rr.Body.String())
		}
	}
	if got := f.tallies(t, "", "tag", "research")["research"]; got.Accepted != 1 {
		t.Errorf("tag tally after replay = %+v, want 1 accepted", got)
	}
}
