package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
)

// gCaptureRoute is one capture submission route and a body it accepts.
type gCaptureRoute struct {
	path    string
	handler func(*service.Service) http.HandlerFunc
	base    func() map[string]any
}

func (c gCaptureRoute) body(extra map[string]any) map[string]any {
	b := c.base()
	for k, v := range extra {
		if v == nil {
			delete(b, k)
			continue
		}
		b[k] = v
	}
	return b
}

var (
	gPage = gCaptureRoute{"/api/v1/capture/page", CapturePage, func() map[string]any {
		return map[string]any{"url": "https://example.com/p", "content": "page body"}
	}}
	gSelection = gCaptureRoute{"/api/v1/capture/selection", CaptureSelection, func() map[string]any {
		return map[string]any{"url": "https://example.com/s", "selection": "selected words"}
	}}
	gElement = gCaptureRoute{"/api/v1/capture/element", CaptureElement, func() map[string]any {
		return map[string]any{"url": "https://example.com/e", "elements": []map[string]any{{"selector": "#x", "content": "element text"}}}
	}}
	gItem = gCaptureRoute{"/api/v1/capture/item", CaptureItem, func() map[string]any {
		return itemBody("https://papers.example.com/p/1", "otters")
	}}
)

// post posts body to the route through the router as the owner.
func (c gCaptureRoute) post(e *gEnv, body any) *httptest.ResponseRecorder {
	return e.do(http.MethodPost, c.path, body)
}

// postAs posts body to the route's handler as viewer v.
func (c gCaptureRoute) postAs(e *gEnv, v sharing.Viewer, body any) *httptest.ResponseRecorder {
	return gAs(v, c.handler(e.svc), http.MethodPost, c.path, body)
}

// postNoViewer posts body to the route's handler with no viewer at all.
func (c gCaptureRoute) postNoViewer(e *gEnv, body any) *httptest.ResponseRecorder {
	return gServe(context.Background(), c.handler(e.svc), http.MethodPost, c.path, body)
}

var gBadFeedback = []map[string]any{{"value": "go", "kind": "topic", "accepted": true}}

// gSubmissionRows are the rows every capture submission shares, from the
// feedback check on: ids name the error-path rows in order (invalid feedback,
// restricted feedback, feedback check failure, restricted stance,
// unknown pipeline, content conflict, archived pipeline, invalid
// submission).
func gSubmissionRows(c gCaptureRoute, ids [8]string) []gRow {
	return []gRow{
		{ids[0], 400, "INVALID_REQUEST", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return c.post(e, c.body(map[string]any{"suggestions_feedback": gBadFeedback}))
		}},
		{ids[1], 403, CodeNotShared, func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return c.postAs(e, principalViewer(t, "prn_alice"), c.body(map[string]any{"suggestions_feedback": sampleFeedback()}))
		}},
		{ids[2], 500, "ANALYZE_FAILED", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return c.postNoViewer(e, c.body(map[string]any{"suggestions_feedback": sampleFeedback()}))
		}},
		{ids[3], 403, CodeOwnerOnlyField, func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return c.postAs(e, principalViewer(t, "prn_alice"), c.body(map[string]any{"stance": "agree"}))
		}},
		{ids[4], 422, "PIPELINE_NOT_FOUND", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return c.post(e, c.body(map[string]any{"pipeline": "no.such.pipeline"}))
		}},
		{ids[5], 422, CodePipelineContentConflict, func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return c.post(e, c.body(map[string]any{"pipeline": "url.generic"}))
		}},
		{ids[6], 409, "CONFLICT", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			seedArchivedPipeline(t, e)
			return c.post(e, c.body(map[string]any{"pipeline": "user.archived"}))
		}},
		{ids[7], 400, "INVALID_REQUEST", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return c.post(e, c.body(map[string]any{"stance": "maybe"}))
		}},
	}
}

// gServerFailureRows: the store refuses an owner-only read (403) or fails
// (500) while the submission is accepted.
func gServerFailureRows(c gCaptureRoute, restrictedID, failedID string) []gRow {
	return []gRow{
		{restrictedID, 403, CodeNotShared, func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			e.drv.fail(errGoldenRestricted, "Jobs.Create")
			return c.post(e, c.body(nil))
		}},
		{failedID, 500, "ANALYZE_FAILED", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			e.drv.fail(errGoldenInternal, "Jobs.Create")
			return c.post(e, c.body(nil))
		}},
	}
}

func gAttachMissing(c gCaptureRoute, id string) gRow {
	return gRow{id, 404, CodeNotFound, func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
		return c.post(e, c.body(map[string]any{"pipeline": "text.short", "attach_to": "no-such-object"}))
	}}
}

func gMalformed(c gCaptureRoute, id string) gRow {
	return gRow{id, 400, "BAD_REQUEST", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
		return c.post(e, `{"url": `)
	}}
}

func goldenCaptureRows() []gRow {
	var rows []gRow
	// POST /capture/page
	rows = append(rows, gMalformed(gPage, "P1"),
		gRow{"P2", 400, "MISSING_URL", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gPage.post(e, gPage.body(map[string]any{"url": nil}))
		}})
	rows = append(rows, gSubmissionRows(gPage, [8]string{"P3", "P4", "P5", "P6", "P7", "P8", "P9", "P10"})...)
	rows = append(rows, gAttachMissing(gPage, "P11"))
	rows = append(rows, gServerFailureRows(gPage, "P12", "P13")...)

	// POST /capture/selection
	rows = append(rows, gMalformed(gSelection, "S1"),
		gRow{"S2", 400, "MISSING_SELECTION", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gSelection.post(e, gSelection.body(map[string]any{"selection": nil}))
		}},
		gRow{"S3", 400, "INVALID_REQUEST", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gSelection.post(e, gSelection.body(map[string]any{"anchor": map[string]any{}}))
		}})
	rows = append(rows, gSubmissionRows(gSelection, [8]string{"S4", "S5", "S6", "S7", "S8", "S9", "S10", "S11"})...)
	rows = append(rows, gAttachMissing(gSelection, "S12"))
	rows = append(rows, gServerFailureRows(gSelection, "S13", "S14")...)

	// POST /capture/element
	rows = append(rows, gMalformed(gElement, "E1"),
		gRow{"E2", 400, "MISSING_ELEMENTS", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gElement.post(e, gElement.body(map[string]any{"elements": nil}))
		}})
	rows = append(rows, gSubmissionRows(gElement, [8]string{"E3", "E4", "E5", "E6", "E7", "E8", "E9", "E10"})...)
	rows = append(rows, gAttachMissing(gElement, "E11"))
	rows = append(rows, gServerFailureRows(gElement, "E12", "E13")...)
	rows = append(rows,
		gRow{"E14", 400, "MISSING_SELECTOR", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gElement.post(e, gElement.body(map[string]any{"elements": []map[string]any{{"content": "element text"}}}))
		}},
		gRow{"E15", 400, "MISSING_CONTENT", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gElement.post(e, gElement.body(map[string]any{"elements": []map[string]any{{"selector": "#x", "content": " \n"}}}))
		}},
		gRow{"E16", 400, "INVALID_REQUEST", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gElement.post(e, gElement.body(map[string]any{"elements": []map[string]any{{"selector": "#x", "content": strings.Repeat("a", service.MaxCaptureElementBytes+1)}}}))
		}},
		gRow{"E17", 400, "INVALID_REQUEST", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gElement.post(e, gElement.body(map[string]any{"elements": []map[string]any{{"selector": "#x", "content": "a"}, {"selector": "#x", "content": "b"}}}))
		}})

	// POST /capture/item
	rows = append(rows,
		gRow{"I1", 413, "PAYLOAD_TOO_LARGE", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			e.svc.Cfg.Server.Access = config.AccessProtected
			e.svc.Cfg.Server.MaxAnalyzeBytes = 1 << 20
			return gItem.postAs(e, sharing.Unrestricted, gItem.body(map[string]any{"content": strings.Repeat("a", 5<<20)}))
		}},
		gRow{"I2", 400, "BAD_REQUEST", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gItem.post(e, gItem.body(map[string]any{"fields": map[string]any{"authors": []string{"a"}}}))
		}},
		gRow{"I3", 400, "MISSING_CONTENT", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gItem.post(e, gItem.body(map[string]any{"content": nil}))
		}},
		gRow{"I4", 400, "MISSING_LIST", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gItem.post(e, gItem.body(map[string]any{"list": map[string]any{"query": "q"}}))
		}},
		gRow{"I5", 400, "INVALID_REQUEST", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gItem.post(e, gItem.body(map[string]any{"source_key": "k"}))
		}},
		gRow{"I6", 400, "INVALID_REQUEST", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gItem.post(e, gItem.body(map[string]any{"attach_to": "obj"}))
		}},
	)
	rows = append(rows, gSubmissionRows(gItem, [8]string{"I7", "I8", "I9", "I10", "I11", "I12", "I13", "I14"})...)
	rows = append(rows,
		gRow{"I15", 403, CodePrincipalRequired, func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gItem.postAs(e, sharing.Viewer{}, gItem.body(nil))
		}})
	rows = append(rows, gServerFailureRows(gItem, "I16", "I17")...)

	rows = append(rows, goldenPreviewRows()...)

	// GET /capture/recent
	rows = append(rows,
		gRow{"R1", 403, CodeNotShared, func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gAs(principalViewer(t, "prn_alice"), ListRecentCaptures(e.svc), http.MethodGet, "/api/v1/capture/recent", nil)
		}},
		gRow{"R2", 500, "LIST_FAILED", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			e.drv.fail(errGoldenInternal, "Jobs.List")
			return e.do(http.MethodGet, "/api/v1/capture/recent", nil)
		}},
	)
	return rows
}
