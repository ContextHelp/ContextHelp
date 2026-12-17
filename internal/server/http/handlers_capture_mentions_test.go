package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// mentionCaptures are the three browser capture bodies, each handler with
// a minimal body it accepts.
func mentionCaptures(svc *service.Service) []struct {
	name    string
	handler http.HandlerFunc
	path    string
	body    map[string]any
} {
	return []struct {
		name    string
		handler http.HandlerFunc
		path    string
		body    map[string]any
	}{
		{"page", CapturePage(svc), "/api/v1/capture/page", map[string]any{
			"url": "https://example.com/m/page", "title": "P", "content": "page body about joinery",
		}},
		{"selection", CaptureSelection(svc), "/api/v1/capture/selection", map[string]any{
			"url": "https://example.com/m/sel", "title": "S", "selection": "selected joinery text", "pipeline": "text.short",
		}},
		{"element", CaptureElement(svc), "/api/v1/capture/element", map[string]any{
			"url": "https://example.com/m/el", "title": "E", "elements": []map[string]any{{"selector": "#main", "content": "element joinery text"}}, "pipeline": "text.short",
		}},
	}
}

// newCaptureService is a service over the store newDriver opens, no
// listener.
func newCaptureService(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) *service.Service {
	t.Helper()
	driver := newDriver(t)
	return service.New(driver, jobs.NewQueue(driver.Jobs()), builtins.Registry(), search.NewEngine(driver), "", nil)
}

// acceptedJob decodes a capture's 202 and returns its job.
func acceptedJob(t *testing.T, svc *service.Service, rr *httptest.ResponseRecorder) *storage.Job {
	t.Helper()
	require.Equal(t, http.StatusAccepted, rr.Code, "%s", rr.Body.String())
	var out map[string]string
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &out))
	job, err := svc.Store(ownerCtx()).Jobs().Get(ownerCtx(), out["job_id"])
	require.NoError(t, err)
	require.NotNil(t, job, "job %q", out["job_id"])
	return job
}

// Every capture body takes mentions as the inbox does: the job carries
// them, and the stored object holds each as an entity URI with a mention
// edge to it. A mention of an entity nobody has recorded yet (unknown)
// becomes a thin entity, as on every mention writer; an empty mention is
// dropped, as the inbox drops it.
func TestCapture_MentionsPersistOnObject(t *testing.T) {
	captureMentionsPersistOnObject(t, storageutil.NewTestDriver)
}

func captureMentionsPersistOnObject(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	svc := newCaptureService(t, newDriver)
	for _, tc := range mentionCaptures(svc) {
		t.Run(tc.name, func(t *testing.T) {
			tc.body["mentions"] = []string{"@client.acme", "", "ctxt://entity/project/" + tc.name}
			job := acceptedJob(t, svc, serveCaptureAs(t, sharing.Unrestricted, tc.handler, tc.path, tc.body))
			assert.Equal(t, []string{"@client.acme", "", "ctxt://entity/project/" + tc.name}, job.UserMentions)

			done := runWorkerUntilDone(t, &testServerBundle{svc: svc}, job.ID)
			require.Equal(t, storage.JobCompleted, done.Status, "job error: %s", done.Error)
			obj, err := svc.Store(ownerCtx()).Objects().Get(ownerCtx(), done.ResultID)
			require.NoError(t, err)
			got := make([]string, 0, len(obj.Mentions))
			for _, m := range obj.Mentions {
				got = append(got, m.String())
			}
			assert.ElementsMatch(t, []string{"ctxt://entity/client/acme", "ctxt://entity/project/" + tc.name}, got)

			ent, err := svc.Store(ownerCtx()).Entities().Get(ownerCtx(), "project/"+tc.name)
			require.NoError(t, err)
			require.NotNil(t, ent, "unknown mention: no thin entity")
			assert.Equal(t, storage.ContentStatusThin, ent.ContentStatus)

			edges, err := svc.Store(ownerCtx()).Edges().ListFrom(ownerCtx(), storage.EdgeEndpointObject, obj.ID)
			require.NoError(t, err)
			targets := map[string]bool{}
			for _, e := range edges {
				if e.EdgeType == storage.EdgeTypeMentions && e.ToType == storage.EdgeEndpointEntity {
					targets[e.ToID] = true
				}
			}
			assert.True(t, targets["ctxt://entity/client/acme"], "edges %v", targets)
			assert.True(t, targets["ctxt://entity/project/"+tc.name], "edges %v", targets)
		})
	}
}

// A restricted principal's mentions are taken as the inbox takes them:
// accepted (no owner-only refusal, unlike stance), carried on its job.
func TestCapture_RestrictedMentionsAccepted(t *testing.T) {
	captureRestrictedMentionsAccepted(t, storageutil.NewTestDriver)
}

func captureRestrictedMentionsAccepted(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	svc := newCaptureService(t, newDriver)
	alice := principalViewer(t, "prn_alice")
	for _, tc := range mentionCaptures(svc) {
		t.Run(tc.name, func(t *testing.T) {
			tc.body["mentions"] = []string{"@client.acme"}
			job := acceptedJob(t, svc, serveCaptureAs(t, alice, tc.handler, tc.path, tc.body))
			assert.Equal(t, []string{"@client.acme"}, job.UserMentions)
			assert.Equal(t, "prn_alice", job.UserPrincipal)

			done := runWorkerUntilDone(t, &testServerBundle{svc: svc}, job.ID)
			require.Equal(t, storage.JobCompleted, done.Status, "job error: %s", done.Error)
			obj, err := svc.Store(ownerCtx()).Objects().Get(ownerCtx(), done.ResultID)
			require.NoError(t, err)
			require.Len(t, obj.Mentions, 1)
			assert.Equal(t, "ctxt://entity/client/acme", obj.Mentions[0].String())
		})
	}
	rr := serveCaptureAs(t, alice, CaptureInbox(svc), "/api/v1/inbox", map[string]any{
		"content": "inbox body", "mentions": []string{"@client.acme"},
	})
	require.Equal(t, http.StatusCreated, rr.Code, "inbox: %s", rr.Body.String())
}
