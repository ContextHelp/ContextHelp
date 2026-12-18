package http

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// resubmitRoute is one submission route and how its body carries the
// content, the note and the hints.
type resubmitRoute struct {
	name, path string
	body       func(content, note string, hints []string) map[string]any
}

func resubmitRoutes() []resubmitRoute {
	const page = "https://example.com/articles/otters"
	withNote := func(b map[string]any, note string, hints []string) map[string]any {
		if note != "" {
			b["note"] = note
		}
		if len(hints) > 0 {
			b["hints"] = hints
		}
		return b
	}
	return []resubmitRoute{
		{"analyze", "/api/v1/analyze", func(c, n string, h []string) map[string]any {
			return withNote(map[string]any{"content": c, "pipeline": "text.short"}, n, h)
		}},
		{"capture-page", "/api/v1/capture/page", func(c, n string, h []string) map[string]any {
			return withNote(map[string]any{"url": page, "title": "Otters", "content": c, "pipeline": "text.short"}, n, h)
		}},
		{"capture-selection", "/api/v1/capture/selection", func(c, n string, h []string) map[string]any {
			return withNote(map[string]any{"url": page, "title": "Otters", "selection": c, "pipeline": "text.short"}, n, h)
		}},
		{"capture-element", "/api/v1/capture/element", func(c, n string, h []string) map[string]any {
			return withNote(map[string]any{"url": page, "title": "Otters", "pipeline": "text.short",
				"elements": []map[string]any{{"selector": "#sleep", "content": c}}}, n, h)
		}},
		{"capture-item", "/api/v1/capture/item", func(c, n string, h []string) map[string]any {
			const link = "https://example.com/animals/otter"
			return withNote(map[string]any{"content": c, "source": link, "pipeline": "text.short",
				"fields": map[string]any{"title": "Otter", "link": link},
				"list":   map[string]any{"url": "https://example.com/search?q=otters", "query": "otters"}}, n, h)
		}},
	}
}

// TestEvaResubmitFixtures records, per submission route, the answer to
// an identical request (<route>-duplicate.json) and to the owner's
// resubmits merged into the earlier capture
// (resubmit-<route>-{wording,note,note-wording}.json; for analyze also
// -completed, merged into the object of the completed job). With
// EVA_RECORD=1 it writes them; otherwise it asserts the committed
// fixtures equal what the handlers answer now. Admission runs on a
// clock moved one minute before each request, so every age is fixed.
//
//	EVA_RECORD=1 go test -tags fts5 ./internal/server/http/ -run TestEvaResubmitFixtures
func TestEvaResubmitFixtures(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	_, ok := driver.(interface{ DB() *sql.DB })
	require.True(t, ok, "test driver exposes no DB()")
	svc := service.New(driver, jobs.NewQueue(driver.Jobs()), builtins.Registry(), search.NewEngine(driver), "", nil)
	now := evaClock
	svc.SetAdmissionClock(func() time.Time { return now })
	rec := &evaRecording{
		t:      t,
		router: NewRouterWithConfig(svc, RouterConfig{}),
		bodies: map[string][]byte{},
		ids:    map[string]string{},
	}
	post := func(path string, body map[string]any, want int) map[string]any {
		t.Helper()
		now = now.Add(time.Minute)
		code, raw := rec.do(http.MethodPost, path, body)
		require.Equal(t, want, code, "%s: %s", path, raw)
		var resp map[string]any
		require.NoError(t, json.Unmarshal(raw, &resp))
		resp["raw"] = raw
		return resp
	}
	keep := func(name string, resp map[string]any) {
		rec.keep(name, resp["raw"].([]byte))
	}

	const (
		wording  = "Otters hold hands while they sleep."
		reworded = "Otters HOLD hands while they sleep."
	)
	hints := []string{"otters"}
	jobCount := func() int {
		_, total, err := driver.Jobs().List(ownerCtx(), storage.JobFilter{})
		require.NoError(t, err)
		return total
	}
	for _, r := range resubmitRoutes() {
		before := jobCount()
		first := post(r.path, r.body(wording, "seen at the aquarium", hints), http.StatusAccepted)
		jobID := first["job_id"].(string)
		if r.name == "analyze" {
			keep("analyze-first.json", first)
		}
		dup := post(r.path, r.body(wording, "seen at the aquarium", hints), http.StatusOK)
		require.Equal(t, "content", dup["deduplicated"])
		keep(r.name+"-duplicate.json", dup)

		for _, step := range []struct {
			fixture, content, note string
			hints                  []string
			updated                []any
		}{
			{"wording", reworded, "seen at the aquarium", hints, []any{"raw_content"}},
			{"note", reworded, "they also keep a pet stone", hints, []any{"inbox_note"}},
			{"note-wording", wording, "and they groom for hours", []string{"otters", "grooming"}, []any{"inbox_note", "tags"}},
		} {
			got := post(r.path, r.body(step.content, step.note, step.hints), http.StatusOK)
			require.Equal(t, jobID, got["job_id"], "%s %s", r.name, step.fixture)
			require.Equal(t, "updated", got["resubmit"], "%s %s", r.name, step.fixture)
			require.Equal(t, step.updated, got["updated"], "%s %s", r.name, step.fixture)
			keep("resubmit-"+r.name+"-"+step.fixture+".json", got)
		}
		require.Equal(t, before+1, jobCount(), "%s: no second job", r.name)

		if r.name == "analyze" {
			done := runWorkerUntilDone(t, &testServerBundle{svc: svc}, jobID)
			require.Equal(t, storage.JobCompleted, done.Status, "job error: %s", done.Error)
			got := post(r.path, r.body(wording, "a raft of otters", nil), http.StatusOK)
			require.Equal(t, done.ResultID, got["object_id"])
			require.Equal(t, []any{"inbox_note"}, got["updated"])
			keep("resubmit-analyze-completed.json", got)
		}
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
