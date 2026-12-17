package http

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// evaFixturesDir is the eva fixture tree, relative to this package.
var evaFixturesDir = filepath.Join("..", "..", "..", "test", "integration", "testdata", "eva-fixtures")

// evaClock is the fixed instant the recorded jobs are dated from: job i
// (in creation order) is created at evaClock + i minutes, and a job a
// worker ran started and completed one second after its creation.
var evaClock = time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)

var cursorRE = regexp.MustCompile(`"next_cursor": "[^"]+"`)

var uuidRE = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// evaRecording is one pass over the capture and profiles routes, served
// in-process (no listener: every request's host is example.com) by the
// router dpkms serve builds.
type evaRecording struct {
	t        *testing.T
	router   http.Handler
	order    []string          // fixture names in recording order
	bodies   map[string][]byte // fixture name -> raw response body
	jobOrder []string          // job IDs in creation order
	ids      map[string]string // real UUID -> fixed UUID
}

func (r *evaRecording) do(method, path string, body any) (int, []byte) {
	r.t.Helper()
	var rdr *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		require.NoError(r.t, err)
		rdr = bytes.NewReader(raw)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rdr)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	r.router.ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

// keep records body as fixture name.
func (r *evaRecording) keep(name string, body []byte) {
	r.order = append(r.order, name)
	r.bodies[name] = body
}

// capture posts a capture and keeps its 202 body as fixture (unless
// fixture is ""); returns job_id.
func (r *evaRecording) capture(fixture, path string, body map[string]any) string {
	r.t.Helper()
	code, raw := r.do(http.MethodPost, path, body)
	require.Equal(r.t, http.StatusAccepted, code, "%s: %s", path, raw)
	var resp map[string]string
	require.NoError(r.t, json.Unmarshal(raw, &resp))
	if fixture != "" {
		r.keep(fixture, raw)
	}
	return resp["job_id"]
}

// normalise renders body as the committed fixture: keys sorted, two-space
// indent, trailing newline, every UUID replaced by a fixed one numbered
// in order of first appearance over the whole recording (jobs first, see
// TestEvaCaptureFixtures).
func (r *evaRecording) normalise(body []byte) []byte {
	r.t.Helper()
	var v any
	require.NoError(r.t, json.Unmarshal(body, &v))
	out, err := json.MarshalIndent(v, "", "  ")
	require.NoError(r.t, err)
	out = uuidRE.ReplaceAllFunc(out, func(id []byte) []byte {
		fixed, ok := r.ids[string(id)]
		if !ok {
			fixed = fmt.Sprintf("00000000-0000-4000-8000-%012d", len(r.ids)+1)
			r.ids[string(id)] = fixed
		}
		return []byte(fixed)
	})
	// A list cursor is opaque and carries an ID and a time: one fixed value.
	out = cursorRE.ReplaceAll(out, []byte(`"next_cursor": "CURSOR"`))
	return append(out, '\n')
}

// pinClock dates the recorded jobs from evaClock (see there), so the
// listing's newest-first order and its timestamps do not depend on when
// the recording ran.
func pinClock(t *testing.T, db *sql.DB, jobIDs []string) {
	t.Helper()
	for i, id := range jobIDs {
		created := evaClock.Add(time.Duration(i) * time.Minute)
		ran := created.Add(time.Second).Format(time.RFC3339)
		_, err := db.ExecContext(ownerCtx(), `UPDATE jobs SET created_at = ?, updated_at = CASE WHEN completed_at IS NULL THEN ? ELSE ? END,
			started_at = CASE WHEN started_at IS NULL THEN NULL ELSE ? END,
			completed_at = CASE WHEN completed_at IS NULL THEN NULL ELSE ? END WHERE id = ?`,
			created.Format(time.RFC3339), created.Format(time.RFC3339), ran, ran, ran, id)
		require.NoError(t, err)
	}
}

// TestEvaCaptureFixtures records the capture-* and profiles-* eva
// fixtures from the handlers through the router. With EVA_RECORD=1 it
// writes them; otherwise it asserts the committed fixtures equal what the
// handlers answer now. Normalisation: jobs dated from a fixed UTC clock,
// UUIDs replaced by fixed ones, requests served in-process on host
// example.com. Re-record after changing a capture or profiles response:
//
//	EVA_RECORD=1 go test ./internal/server/http/ -run TestEvaCaptureFixtures
func TestEvaCaptureFixtures(t *testing.T) {
	t.Setenv("TZ", "UTC")
	driver := storageutil.NewTestDriver(t)
	sqlDB, ok := driver.(interface{ DB() *sql.DB })
	require.True(t, ok, "test driver exposes no DB()")
	svc := service.New(driver, jobs.NewQueue(driver.Jobs()), builtins.Registry(), search.NewEngine(driver), "", nil)

	// One profile setting every field, one setting none: the fixture
	// shows the additive keys with values and with their unset spellings.
	svc.Cfg.Profile = config.ProfileConfig{
		Default: "work",
		Profiles: map[string]config.FocusProfile{
			"work": {
				Description:       "Day job",
				Tags:              []string{"job", "team"},
				MentionNamespaces: []string{"person", "org"},
				RerankBoosts:      map[string]float64{"decision": 1.5},
				SearchStrategy: config.ProfileSearchStrategy{
					Mode:          "hybrid",
					RRF:           config.RRFConfig{K: 7, FTSWeight: 0.3, VectorWeight: 0.7},
					CandidatePool: config.CandidatePoolConfig{FTS: 20, Vector: 30},
					MinScore:      -1,
				},
				Schema: config.ProfileSchema{
					Version:             2,
					EntityTypes:         []string{"decision"},
					TopicVocabulary:     []string{"security"},
					ClassificationRules: []config.ClassificationRule{{Pattern: "(?i)deploy", Type: "task"}},
				},
			},
			"personal": {Description: "Home and family"},
		},
	}
	rec := &evaRecording{
		t:      t,
		router: NewRouterWithConfig(svc, RouterConfig{}),
		bodies: map[string][]byte{},
		ids:    map[string]string{},
	}

	code, raw := rec.do(http.MethodGet, "/api/v1/profiles", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	rec.keep("profiles-configured.json", raw)
	svc.Cfg.Profile = config.ProfileConfig{}
	code, raw = rec.do(http.MethodGet, "/api/v1/profiles", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	rec.keep("profiles-empty.json", raw)

	code, raw = rec.do(http.MethodGet, "/api/v1/capture/recent", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	rec.keep("capture-recent-empty.json", raw)

	// A keyed page capture, run to completion, then posted again
	// unchanged: the repeat answers the stored object's ID, no job.
	const guide = "https://example.com/guides/joinery"
	keyed := map[string]any{
		"url": guide, "source_key": guide, "title": "Joinery guide",
		"content":  "Dovetails resist pulling apart; mortise and tenon resists racking.",
		"pipeline": "text.short", "sitting_id": "sitting-1",
	}
	keyedJob := rec.capture("", "/api/v1/capture/page", keyed)
	rec.jobOrder = append(rec.jobOrder, keyedJob)
	done := runWorkerUntilDone(t, &testServerBundle{svc: svc}, keyedJob)
	require.Equal(t, storage.JobCompleted, done.Status, "job error: %s", done.Error)
	// Past the content dedup window, so the repeat reaches the duplicate
	// policy instead of being answered with the earlier job.
	svc.SetAdmissionClock(func() time.Time { return time.Now().Add(service.DedupWindow + time.Second) })
	objectID := rec.capture("capture-page-repeat.json", "/api/v1/capture/page", keyed)
	require.Equal(t, done.ResultID, objectID, "a keyed repeat answers the stored object")

	const notes = "https://example.com/articles/field-notes"
	rec.jobOrder = append(rec.jobOrder,
		rec.capture("capture-page-url.json", "/api/v1/capture/page", map[string]any{"url": notes}),
		rec.capture("capture-page-content.json", "/api/v1/capture/page", map[string]any{
			"url": "https://example.com/articles/reading-list", "title": "Reading list",
			"content": "Three books on distributed systems worth reading this winter.",
			"hints":   []string{"reading"}, "note": "from the newsletter", "profile": "work",
			"mentions": []string{"@topic.distributed-systems"},
		}))
	retry := map[string]any{
		"url": "https://example.com/articles/retry", "title": "Retry",
		"content":         "A capture whose response was lost and is posted again.",
		"idempotency_key": "capture-retry-1",
	}
	first := rec.capture("", "/api/v1/capture/page", retry)
	rec.jobOrder = append(rec.jobOrder, first)
	require.Equal(t, first, rec.capture("capture-page-replay.json", "/api/v1/capture/page", retry))
	rec.jobOrder = append(rec.jobOrder,
		rec.capture("capture-selection.json", "/api/v1/capture/selection", map[string]any{
			"url": notes, "title": "Field notes", "selection": "Measure twice, cut once.",
			"source_key": "example:field-notes#quote", "sitting_id": "sitting-2",
		}),
		rec.capture("capture-element.json", "/api/v1/capture/element", map[string]any{
			"url": notes, "title": "Field notes", "elements": []map[string]any{
				{"selector": "table.tools", "content": "Tool | Use\nSaw | Cut\nPlane | Smooth", "heading": "Tools"},
				{"selector": "#safety", "content": "Wear eye protection."},
			}, "attach_to": objectID, "sitting_id": "sitting-2",
		}))

	pinClock(t, sqlDB.DB(), rec.jobOrder)
	code, raw = rec.do(http.MethodGet, "/api/v1/capture/recent", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	rec.keep("capture-recent.json", raw)

	// Item captures, after the listing above so it stays as recorded: the
	// first item of a list, run to completion; the same item again (the
	// stored object, no job); a second item; then the list's items, the
	// items dated from evaClock so their order does not depend on the run.
	const results = "https://example.com/search?q=joinery"
	item := func(link, content string) map[string]any {
		return map[string]any{
			"content": content, "source": link, "pipeline": "text.short",
			"fields": map[string]any{"title": "Joint: " + link, "link": link},
			"list":   map[string]any{"url": results, "query": "joinery", "pages": []string{results}},
		}
	}
	const dovetail, tenon = "https://example.com/joints/dovetail", "https://example.com/joints/tenon"
	runItem := func(fixture string, body map[string]any) (resultID, listID string) {
		code, raw := rec.do(http.MethodPost, "/api/v1/capture/item", body)
		require.Equal(t, http.StatusAccepted, code, "%s", raw)
		if fixture != "" {
			rec.keep(fixture, raw)
		}
		var resp map[string]string
		require.NoError(t, json.Unmarshal(raw, &resp))
		job := runWorkerUntilDone(t, &testServerBundle{svc: svc}, resp["job_id"])
		require.Equal(t, storage.JobCompleted, job.Status, "job error: %s", job.Error)
		return job.ResultID, resp["list_id"]
	}
	first, listID := runItem("capture-item-new.json", item(dovetail, "Dovetails resist pulling apart."))
	code, raw = rec.do(http.MethodPost, "/api/v1/capture/item", item(dovetail, "Dovetails resist pulling apart."))
	require.Equal(t, http.StatusOK, code, "%s", raw)
	rec.keep("capture-item-existing.json", raw)
	second, _ := runItem("", item(tenon, "Mortise and tenon resists racking."))
	for i, id := range []string{first, second} {
		at := evaClock.Add(time.Hour + time.Duration(i)*time.Minute).Format(time.RFC3339)
		_, err := sqlDB.DB().ExecContext(ownerCtx(), `UPDATE objects SET created_at = ? WHERE id = ?`, at, id)
		require.NoError(t, err)
	}
	for _, f := range []struct{ name, query string }{
		{"list-items-all.json", "limit=1"},
		{"list-items-source.json", "source=" + url.QueryEscape(tenon)},
		{"list-items-miss.json", "source=" + url.QueryEscape("https://example.com/joints/biscuit")},
	} {
		code, raw = rec.do(http.MethodGet, "/api/v1/lists/"+listID+"/items?"+f.query, nil)
		require.Equal(t, http.StatusOK, code, "%s", raw)
		rec.keep(f.name, raw)
	}

	// A keyed capture whose job failed, posted again with the same key:
	// the replay re-runs that job and answers its ID. Recorded last and
	// left out of jobOrder, so its ID numbers after every other fixture's.
	failing := map[string]any{
		"url": "https://example.com/articles/failed", "title": "Failed",
		"content":         "A capture whose job failed on the server and is retried.",
		"idempotency_key": "capture-failed-1",
	}
	failedJob := rec.capture("", "/api/v1/capture/page", failing)
	require.NoError(t, driver.Jobs().Fail(ownerCtx(), failedJob, "boom"))
	require.Equal(t, failedJob, rec.capture("capture-page-replay-failed.json", "/api/v1/capture/page", failing))
	rerun, err := svc.GetJob(ownerCtx(), failedJob)
	require.NoError(t, err)
	require.Equal(t, storage.JobPending, rerun.Status, "the replay re-runs the failed job")

	// Jobs take the first fixed IDs, in creation order; objects follow.
	for i, id := range rec.jobOrder {
		rec.ids[id] = fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1)
	}
	record := os.Getenv("EVA_RECORD") == "1"
	for _, name := range rec.order {
		got := rec.normalise(rec.bodies[name])
		path := filepath.Join(evaFixturesDir, name)
		if record {
			require.NoError(t, os.WriteFile(path, got, 0o600))
			continue
		}
		want, err := os.ReadFile(path)
		require.NoError(t, err, "missing fixture; record with EVA_RECORD=1")
		assert.Equal(t, string(want), string(got), "%s is stale; re-record with EVA_RECORD=1", name)
	}
}
