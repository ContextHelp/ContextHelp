package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// gLimitBody sets a protected instance's analyze limit and returns a
// body over it.
func gLimitBody(e *gEnv) string {
	e.svc.Cfg.Server.Access = config.AccessProtected
	e.svc.Cfg.Server.MaxAnalyzeBytes = 1 << 20
	return `{"content":"` + strings.Repeat("a", 5<<20) + `","type":"text"}`
}

// gRawObject stores body raw under key through POST /analyze and returns
// the object ID.
func gRawObject(t *testing.T, e *gEnv, key, body string) string {
	t.Helper()
	rr := e.do(http.MethodPost, "/api/v1/analyze", map[string]any{"content": body, "raw": true, "source_key": key, "source": "test"})
	if rr.Code != http.StatusAccepted {
		t.Fatalf("raw store: %d %s", rr.Code, rr.Body.String())
	}
	var res struct {
		ObjectID string `json:"object_id"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil || res.ObjectID == "" {
		t.Fatalf("raw store: no object id: %s", rr.Body.String())
	}
	return res.ObjectID
}

func gRawReplace(e *gEnv, key string, extra map[string]any) *httptest.ResponseRecorder {
	body := map[string]any{"content": "replacement body two", "raw": true, "source_key": key, "source": "test"}
	for k, v := range extra {
		body[k] = v
	}
	return e.do(http.MethodPost, "/api/v1/analyze", body)
}

func goldenIngestRows() []gRow {
	post := http.MethodPost
	alice := func(t *testing.T) sharing.Viewer { return principalViewer(t, "prn_alice") }
	return []gRow{
		// POST /inbox
		{"N1", 400, "INVALID_REQUEST", gReq(post, "/api/v1/inbox", `{"content": `)},
		{"N2", 400, "INVALID_REQUEST", gReq(post, "/api/v1/inbox", `{}`)},
		{"N3", 403, CodeOwnerOnlyField, func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gAs(alice(t), CaptureInbox(e.svc), post, "/api/v1/inbox", map[string]any{"content": "inbox body", "stance": "agree"})
		}},
		{"N4", 400, "INVALID_REQUEST", gReq(post, "/api/v1/inbox", map[string]any{"content": "inbox body", "stance": "maybe"})},
		{"N5", 409, "CONFLICT", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			// The key is spent on a capture: a note reusing it conflicts.
			if rr := gPage.post(e, gPage.body(map[string]any{"idempotency_key": "golden-key"})); rr.Code != http.StatusAccepted {
				t.Fatalf("capture: %d %s", rr.Code, rr.Body.String())
			}
			return e.do(post, "/api/v1/inbox", map[string]any{"content": "note", "idempotency_key": "golden-key"})
		}},
		{"N6", 500, "INTERNAL_ERROR", gFail(errGoldenInternal, []string{"Objects.Create"}, post, "/api/v1/inbox", map[string]any{"content": "inbox body"})},

		// POST /analyze
		{"A1", 413, "PAYLOAD_TOO_LARGE", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return e.do(post, "/api/v1/analyze", gLimitBody(e))
		}},
		{"A2", 400, "INVALID_REQUEST", gReq(post, "/api/v1/analyze", `{"content": `)},
		{"A3", 400, "INVALID_REQUEST", gReq(post, "/api/v1/analyze", `{"type":"text"}`)},
		{"A4", 400, "INVALID_REQUEST", gReq(post, "/api/v1/analyze", map[string]any{"content": "abc", "content_encoding": "rot13", "type": "text", "raw": true})},
		{"A5", 422, "PIPELINE_NOT_FOUND", gReq(post, "/api/v1/analyze", map[string]any{"content": "body", "pipeline": "no.such.pipeline"})},
		{"A6", 409, "CONFLICT", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			seedArchivedPipeline(t, e)
			return e.do(post, "/api/v1/analyze", map[string]any{"content": "body", "pipeline": "user.archived"})
		}},
		{"A7", 409, "OBJECT_HELD", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			id := gRawObject(t, e, "k:held", "original body one")
			if _, err := e.svc.Store(ownerCtx()).Holds().Place(ownerCtx(), &storage.ObjectHold{
				ObjectID: id, HoldID: "h1", Source: "bos", Reason: "litigation", PlacedBy: "bos", PlacedAt: time.Now(),
			}); err != nil {
				t.Fatal(err)
			}
			return gRawReplace(e, "k:held", nil)
		}},
		{"A8", 409, "CONFLICT", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			gRawObject(t, e, "k:enc", "original body one")
			return gRawReplace(e, "k:enc", map[string]any{"encrypt": true})
		}},
		// The replacement racing another write is stubbed: the store
		// reports the object changed under it.
		{"A9", 409, "CONFLICT", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			gRawObject(t, e, "k:race", "original body one")
			e.drv.fail(storage.ErrObjectChanged, "Objects.Update", "Objects.UpdateUnchanged")
			return gRawReplace(e, "k:race", nil)
		}},
		{"A10", 403, CodeOwnerOnlyField, func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gAs(alice(t), Analyze(e.svc), post, "/api/v1/analyze", map[string]any{"content": "analyze body", "type": "text", "stance": "agree"})
		}},
		{"A11", 400, "INVALID_REQUEST", gReq(post, "/api/v1/analyze", map[string]any{"content": "body", "source": "test", "llm_timeout": "soon"})},
		{"A12", 500, "INTERNAL_ERROR", gFail(errGoldenInternal, []string{"Jobs.Create"}, post, "/api/v1/analyze", map[string]any{"content": "analyze body"})},

		// POST /pipelines/enqueue
		{"EQ1", 413, "PAYLOAD_TOO_LARGE", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return e.do(post, "/api/v1/pipelines/enqueue", gLimitBody(e))
		}},
		{"EQ2", 400, "INVALID_REQUEST", gReq(post, "/api/v1/pipelines/enqueue", `{"content": `)},
		{"EQ3", 400, "INVALID_REQUEST", gReq(post, "/api/v1/pipelines/enqueue", `{"pipeline":"text.short"}`)},
		{"EQ4", 403, CodeOwnerOnlyField, func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gAs(alice(t), Enqueue(e.svc), post, "/api/v1/pipelines/enqueue",
				map[string]any{"content": "enqueue body", "type": "text", "pipeline": "text.short", "stance": "agree"})
		}},
		{"EQ5", 400, "INVALID_REQUEST", gReq(post, "/api/v1/pipelines/enqueue", map[string]any{"content": "abc", "content_encoding": "rot13", "type": "text", "raw": true})},
		{"EQ6", 400, "INVALID_REQUEST", gReq(post, "/api/v1/pipelines/enqueue", map[string]any{"content": "body", "pipeline": "no.such.pipeline"})},
		{"EQ7", 400, "INVALID_REQUEST", gReq(post, "/api/v1/pipelines/enqueue", map[string]any{"content": "body", "pipeline": "text.short", "stance": "maybe"})},
		{"EQ8", 409, "CONFLICT", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			seedArchivedPipeline(t, e)
			return e.do(post, "/api/v1/pipelines/enqueue", map[string]any{"content": "body", "pipeline": "user.archived"})
		}},
		{"EQ9", 500, "INTERNAL_ERROR", gFail(errGoldenInternal, []string{"Jobs.Create"}, post, "/api/v1/pipelines/enqueue", map[string]any{"content": "body", "pipeline": "text.short"})},
	}
}
