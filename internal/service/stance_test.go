package service

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const stOwner = "prn_stance_owner"

// stEnv is a store holding one note under source key doc:st, no stance.
func stEnv(t *testing.T) (*Service, storage.StorageDriver) {
	t.Helper()
	svc, driver := rbService(t, []pipeline.PipelineStep{rbTagger()})
	require.NoError(t, driver.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
		ID: "st-obj", Type: "note", RawContent: rbBodyV1, TextContent: rbBodyV1, Pipeline: "regr@v0", SourceKey: "doc:st",
		Status: storage.ObjectStatusActive, CreatedAt: regrNow, UpdatedAt: regrNow, ReinforcementCount: 1,
		ContentHash: storageutil.DraftContentHash(rbBodyV1, "st-obj", nil),
	}))
	return svc, driver
}

func stHistory(t *testing.T, driver storage.StorageDriver, id string) []storage.StanceChange {
	t.Helper()
	h, err := driver.Objects().StanceHistory(ownerCtx(), id)
	require.NoError(t, err)
	return h
}

func stAs(principal string) context.Context {
	return authn.WithPrincipal(ownerCtx(), &authn.Principal{ID: principal})
}

func stancePtr(s storage.Stance) *storage.Stance { return &s }

// A capture's stance lands on the object the worker creates.
func TestStance_CaptureCreatesWithStance(t *testing.T) {
	svc, driver := stEnv(t)
	got := jpRun(t, svc, driver, &storage.Job{ID: "j-new", Payload: rbBodyV2, UserStance: storage.StanceLeanAgree}, false)
	require.Equal(t, storage.JobCompleted, got.Status, "job error: %s", got.Error)
	obj := regrGet(t, driver, got.ResultID)
	require.NotNil(t, obj.Stance)
	assert.Equal(t, storage.StanceLeanAgree, *obj.Stance)
}

// The same passage re-captured under its source key with a new stance
// updates the stored object and appends history, whichever worker path
// settles it: the same body (kept), a new body (replaced), or the
// pipeline path without a body replacement. No duplicate is created.
func TestStance_RecaptureUpdatesStanceAndAppendsHistory(t *testing.T) {
	for _, c := range []struct {
		name    string
		body    string
		replace bool
	}{
		{"same body", rbBodyV1, true},
		{"new body", rbBodyV2, true},
		{"pipeline path", rbBodyV1, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			svc, driver := stEnv(t)
			for i, s := range []storage.Stance{storage.StanceAgree, storage.StanceDisagree} {
				got := jpRun(t, svc, driver, &storage.Job{ID: "j-re-" + string(s), Payload: c.body, UserSourceKey: "doc:st", UserStance: s}, c.replace)
				require.Equal(t, storage.JobCompleted, got.Status, "job %d error: %s", i, got.Error)
				require.Equal(t, "st-obj", got.ResultID, "re-capture answered another object")
			}
			obj := regrGet(t, driver, "st-obj")
			require.NotNil(t, obj.Stance)
			assert.Equal(t, storage.StanceDisagree, *obj.Stance)
			h := stHistory(t, driver, "st-obj")
			require.Len(t, h, 2)
			assert.Nil(t, h[0].Previous)
			assert.Equal(t, storage.StanceAgree, *h[0].Next)
			assert.Equal(t, storage.StanceAgree, *h[1].Previous)
			assert.Equal(t, storage.StanceDisagree, *h[1].Next)

			all, total, err := driver.Objects().List(ownerCtx(), storage.ObjectFilter{})
			require.NoError(t, err)
			assert.Equal(t, 1, total, "duplicate created: %d objects", len(all))
		})
	}
}

// A re-capture without a stance leaves the stored one alone.
func TestStance_RecaptureWithoutStanceKeepsIt(t *testing.T) {
	svc, driver := stEnv(t)
	_, err := driver.Objects().SetStance(ownerCtx(), "st-obj", storage.StanceUpdate{Next: stancePtr(storage.StanceNeutral), At: regrNow})
	require.NoError(t, err)
	got := jpRun(t, svc, driver, &storage.Job{ID: "j-plain", Payload: rbBodyV1, UserSourceKey: "doc:st", UserNote: "n"}, true)
	require.Equal(t, storage.JobCompleted, got.Status, "job error: %s", got.Error)
	obj := regrGet(t, driver, "st-obj")
	require.NotNil(t, obj.Stance)
	assert.Equal(t, storage.StanceNeutral, *obj.Stance)
	assert.Len(t, stHistory(t, driver, "st-obj"), 1)
}

// The same content captured again without a source key reinforces the
// stored object; its stance is applied there too.
func TestStance_ReinforceAppliesStance(t *testing.T) {
	svc, driver := stEnv(t)
	first := jpRun(t, svc, driver, &storage.Job{ID: "j-r1", Payload: rbBodyV2}, false)
	require.Equal(t, storage.JobCompleted, first.Status, "job error: %s", first.Error)
	again := jpRun(t, svc, driver, &storage.Job{ID: "j-r2", Payload: rbBodyV2, UserStance: storage.StanceAgree}, false)
	require.Equal(t, storage.JobCompleted, again.Status, "job error: %s", again.Error)
	require.Equal(t, first.ResultID, again.ResultID)
	obj := regrGet(t, driver, first.ResultID)
	require.NotNil(t, obj.Stance)
	assert.Equal(t, storage.StanceAgree, *obj.Stance)
	assert.Len(t, stHistory(t, driver, first.ResultID), 1)
}

// A stance outside the set is the caller's to fix, on analyze and inbox.
func TestStance_InvalidValueRefused(t *testing.T) {
	svc, _ := stEnv(t)
	_, err := svc.AnalyzeSubmission(ownerCtx(), AnalyzeRequest{Content: "x", Type: "text", Pipeline: "regr", Stance: "strongly-agree"})
	require.ErrorIs(t, err, ErrInvalidSubmission)
	assert.Contains(t, err.Error(), storage.StanceNames())

	_, err = svc.CaptureToInbox(ownerCtx(), InboxCaptureRequest{Content: "x", Stance: "Agree"})
	require.ErrorIs(t, err, ErrInvalidSubmission)
	assert.Contains(t, err.Error(), storage.StanceNames())
}

// Analyze puts the stance on the job; the raw path on the object.
func TestStance_AnalyzeCarriesStance(t *testing.T) {
	svc, driver := stEnv(t)
	res, err := svc.AnalyzeSubmission(ownerCtx(), AnalyzeRequest{Content: "queued body", Type: "text", Pipeline: "regr", Stance: "neutral"})
	require.NoError(t, err)
	job, err := svc.Queue.Get(context.Background(), res.JobID)
	require.NoError(t, err)
	assert.Equal(t, storage.StanceNeutral, job.UserStance)

	res, err = svc.AnalyzeSubmission(ownerCtx(), AnalyzeRequest{Content: "raw body", Type: "text", Raw: true, Stance: "agree"})
	require.NoError(t, err)
	obj := regrGet(t, driver, res.ObjectID)
	require.NotNil(t, obj.Stance)
	assert.Equal(t, storage.StanceAgree, *obj.Stance)

	// A raw re-submission under the stored key updates the stance.
	res, err = svc.AnalyzeSubmission(ownerCtx(), AnalyzeRequest{Content: rbBodyV1, Type: "text", Raw: true, SourceKey: "doc:st", Stance: "disagree"})
	require.NoError(t, err)
	require.Equal(t, "st-obj", res.ObjectID)
	assert.Equal(t, storage.StanceDisagree, *regrGet(t, driver, "st-obj").Stance)
	assert.Len(t, stHistory(t, driver, "st-obj"), 1)
}

// The inbox stores the stance on the item it creates.
func TestStance_InboxCapture(t *testing.T) {
	svc, _ := stEnv(t)
	obj, err := svc.CaptureToInbox(ownerCtx(), InboxCaptureRequest{Content: "inbox body", Stance: "lean-disagree"})
	require.NoError(t, err)
	got, err := svc.GetObject(ownerCtx(), obj.ID)
	require.NoError(t, err)
	require.NotNil(t, got.Stance)
	assert.Equal(t, storage.StanceLeanDisagree, *got.Stance)
}

// PATCH sets and clears the stance, appends history by the caller, bumps
// the version and answers both on the object.
func TestStance_PatchSetsClearsAndRecords(t *testing.T) {
	svc, _ := stEnv(t)
	ctx := stAs(stOwner)
	before, err := svc.GetObject(ctx, "st-obj")
	require.NoError(t, err)

	got, err := svc.PatchObject(ctx, "st-obj", ObjectPatch{Stance: storage.OptionalStance{Set: true, Value: stancePtr(storage.StanceAgree)}})
	require.NoError(t, err)
	require.NotNil(t, got.Stance)
	assert.Equal(t, storage.StanceAgree, *got.Stance)
	assert.Equal(t, before.Version+1, got.Version)
	require.Len(t, got.StanceHistory, 1)
	assert.Equal(t, stOwner, got.StanceHistory[0].Principal)

	got, err = svc.PatchObject(ctx, "st-obj", ObjectPatch{Stance: storage.OptionalStance{Set: true}, IfVersion: got.Version})
	require.NoError(t, err)
	assert.Nil(t, got.Stance)
	require.Len(t, got.StanceHistory, 2)
	assert.Equal(t, storage.StanceAgree, *got.StanceHistory[1].Previous)
	assert.Nil(t, got.StanceHistory[1].Next)

	read, err := svc.GetObject(ctx, "st-obj")
	require.NoError(t, err)
	assert.Len(t, read.StanceHistory, 2, "GET returns the history")
	assert.Equal(t, got.Version, read.Version)
}

// PATCH with a stale version refuses with the current one and writes
// nothing, whether it patches the stance or other fields.
func TestStance_PatchIfVersionMismatch(t *testing.T) {
	for _, c := range []struct {
		name  string
		patch ObjectPatch
	}{
		{"stance", ObjectPatch{Stance: storage.OptionalStance{Set: true, Value: stancePtr(storage.StanceAgree)}}},
		{"title", ObjectPatch{Title: strPtr("new title")}},
		{"both", ObjectPatch{Title: strPtr("new title"), Stance: storage.OptionalStance{Set: true, Value: stancePtr(storage.StanceAgree)}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			svc, driver := stEnv(t)
			cur := regrGet(t, driver, "st-obj")
			c.patch.IfVersion = cur.Version + 5
			_, err := svc.PatchObject(stAs(stOwner), "st-obj", c.patch)
			var vm *VersionMismatchError
			require.True(t, errors.As(err, &vm), "err = %v", err)
			assert.Equal(t, cur.Version, vm.Current)
			after := regrGet(t, driver, "st-obj")
			assert.Equal(t, cur.Version, after.Version, "a refused patch wrote")
			assert.Nil(t, after.Stance)
			assert.Empty(t, stHistory(t, driver, "st-obj"))
		})
	}
}

func strPtr(s string) *string { return &s }

// Enqueue (POST /pipelines/enqueue) carries the stance onto the job and
// refuses one outside the set.
func TestStance_EnqueueCarriesStance(t *testing.T) {
	svc, _ := stEnv(t)
	id, err := svc.Enqueue(ownerCtx(), AnalyzeRequest{Content: "enqueued body", Type: "text", Pipeline: "regr", Stance: "agree"})
	require.NoError(t, err)
	job, err := svc.Queue.Get(context.Background(), id)
	require.NoError(t, err)
	assert.Equal(t, storage.StanceAgree, job.UserStance)

	_, err = svc.Enqueue(ownerCtx(), AnalyzeRequest{Content: "x", Type: "text", Pipeline: "regr", Stance: "nope"})
	require.ErrorIs(t, err, ErrInvalidSubmission)
}

// The stance is owner-private: a restricted principal sending one is
// refused with ErrOwnerOnlyField before anything is stored, on analyze
// (queued and raw), enqueue, the inbox, PATCH and a body replacement. Without a stance the
// same submissions are accepted.
func TestStance_RestrictedSubmitterStanceRefused(t *testing.T) {
	svc, driver := jpEnv(t)
	writer, err := sharing.CompileFor(context.Background(), driver.Sharing(), jpWriter, "", time.Now())
	require.NoError(t, err)
	ctx := sharing.WithViewer(context.Background(), writer)
	stored := func() (int, int) {
		t.Helper()
		js, _, err := driver.Jobs().List(ownerCtx(), storage.JobFilter{Limit: 100})
		require.NoError(t, err)
		os, _, err := driver.Objects().List(ownerCtx(), storage.ObjectFilter{Status: "all"})
		require.NoError(t, err)
		return len(js), len(os)
	}
	require.NoError(t, driver.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
		ID: "w-obj", Type: "note", RawContent: "b", ContentHash: "sha256:w-obj", Summaries: []string{"kept"},
		Status: storage.ObjectStatusActive, CreatedAt: regrNow, UpdatedAt: regrNow,
	}))
	jobs0, objs0 := stored()

	for name, call := range map[string]func() error{
		"analyze": func() error {
			_, err := svc.AnalyzeSubmission(ctx, AnalyzeRequest{Content: "writer body", Type: "text", Pipeline: "regr", Stance: "agree"})
			return err
		},
		"analyze raw": func() error {
			_, err := svc.AnalyzeSubmission(ctx, AnalyzeRequest{Content: "writer raw", Type: "text", Raw: true, Stance: "agree"})
			return err
		},
		"enqueue": func() error {
			_, err := svc.Enqueue(ctx, AnalyzeRequest{Content: "writer enqueued", Type: "text", Pipeline: "regr", Stance: "agree"})
			return err
		},
		"inbox": func() error {
			_, err := svc.CaptureToInbox(ctx, InboxCaptureRequest{Content: "writer inbox", Type: "note", Stance: "agree"})
			return err
		},
		"patch stance": func() error {
			_, err := svc.PatchObject(ctx, "w-obj", ObjectPatch{Stance: storage.OptionalStance{Set: true, Value: stancePtr(storage.StanceAgree)}})
			return err
		},
		"patch clear": func() error {
			_, err := svc.PatchObject(ctx, "w-obj", ObjectPatch{Stance: storage.OptionalStance{Set: true}})
			return err
		},
		"replace body": func() error {
			_, err := svc.ReplaceBody(ctx, "w-obj", storageutil.BodyReplacement{
				Content: "a replaced body", Raw: true, Submission: storageutil.Submission{Stance: stancePtr(storage.StanceAgree)},
			})
			return err
		},
		"patch title and stance": func() error {
			_, err := svc.PatchObject(ctx, "w-obj", ObjectPatch{Title: strPtr("changed"), Stance: storage.OptionalStance{Set: true, Value: stancePtr(storage.StanceAgree)}})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			require.ErrorIs(t, call(), ErrOwnerOnlyField)
			jobs, objs := stored()
			assert.Equal(t, jobs0, jobs, "a job was enqueued")
			assert.Equal(t, objs0, objs, "an object was stored")
			got := regrGet(t, driver, "w-obj")
			assert.Equal(t, []string{"kept"}, got.Summaries, "a refused patch wrote")
			assert.Nil(t, got.Stance)
			assert.Empty(t, stHistory(t, driver, "w-obj"))
		})
	}

	// Without a stance the restricted principal's capture goes through.
	_, err = svc.AnalyzeSubmission(ctx, AnalyzeRequest{Content: "writer body", Type: "text", Pipeline: "regr"})
	require.NoError(t, err)
	_, err = svc.CaptureToInbox(ctx, InboxCaptureRequest{Content: "writer inbox", Type: "note"})
	require.NoError(t, err)

	// A value outside the set is still the caller's 400 to fix.
	_, err = svc.AnalyzeSubmission(ctx, AnalyzeRequest{Content: "x", Type: "text", Pipeline: "regr", Stance: "nope"})
	require.ErrorIs(t, err, ErrInvalidSubmission)
}

// Erasure leaves the stance nowhere: an object captured raw with a
// stance (the raw_stored event announces the object), one captured
// through the worker, both changed by PATCH, then erased. No row of any
// table holds a stance value or a "stance" key in an event payload.
func TestStance_ErasureLeavesNoStanceInAnyTable(t *testing.T) {
	svc, driver := stEnv(t)
	ctx := ownerCtx()

	raw, err := svc.AnalyzeSubmission(ctx, AnalyzeRequest{
		Content: "a raw passage to forget", Type: "text", Source: "test", Raw: true, Stance: string(storage.StanceLeanDisagree),
	})
	require.NoError(t, err)
	require.NotEmpty(t, raw.ObjectID)
	job := jpRun(t, svc, driver, &storage.Job{ID: "j-erase", Payload: rbBodyV2, UserStance: storage.StanceLeanAgree}, false)
	require.Equal(t, storage.JobCompleted, job.Status, "job error: %s", job.Error)

	for _, id := range []string{raw.ObjectID, job.ResultID} {
		_, err := svc.PatchObject(ctx, id, ObjectPatch{Stance: storage.OptionalStance{Set: true, Value: stancePtr(storage.StanceDisagree)}})
		require.NoError(t, err)
		_, err = svc.PatchObject(ctx, id, ObjectPatch{Stance: storage.OptionalStance{Set: true, Value: stancePtr(storage.StanceLeanDisagree)}})
		require.NoError(t, err)
	}
	// Before erasure the scan sees the stance: it reads the rows the
	// stance lives in.
	require.NotEmpty(t, stanceRows(t, driver), "the scan finds no stance before erasure")

	for _, id := range []string{raw.ObjectID, job.ResultID} {
		_, err := svc.EraseObject(ctx, id, "test erasure")
		require.NoError(t, err)
	}
	assert.Empty(t, stanceRows(t, driver), "a stance survived erasure")
}

// stanceRows names every row (table and column) of driver's SQLite
// database that holds a stance value or a "stance" key (the field name an
// update event lists is neither), the schema
// itself aside.
func stanceRows(t *testing.T, driver storage.StorageDriver) []string {
	t.Helper()
	db := driver.(interface{ DB() *sql.DB }).DB()
	var hits []string
	for _, table := range sqliteTables(t, db) {
		hits = append(hits, stanceHits(t, db, table)...)
	}
	return hits
}

// sqliteTables names the tables of db, SQLite's own aside.
func sqliteTables(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var names []string
	for rows.Next() {
		var n string
		require.NoError(t, rows.Scan(&n))
		names = append(names, n)
	}
	require.NoError(t, rows.Err())
	return names
}

// stanceHits lists the text cells of table holding a stance value, as
// "table.column: value"; a virtual table whose module this build lacks
// has none.
func stanceHits(t *testing.T, db *sql.DB, table string) []string {
	t.Helper()
	rows, err := db.Query(`SELECT * FROM "` + table + `"`)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	require.NoError(t, err)
	needles := []string{`"stance":`, string(storage.StanceLeanAgree), string(storage.StanceLeanDisagree), string(storage.StanceDisagree)}
	var hits []string
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		require.NoError(t, rows.Scan(ptrs...))
		for i, v := range vals {
			var s string
			switch x := v.(type) {
			case string:
				s = x
			case []byte:
				s = string(x)
			default:
				continue
			}
			for _, n := range needles {
				if strings.Contains(s, n) {
					hits = append(hits, table+"."+cols[i]+": "+n)
				}
			}
		}
	}
	require.NoError(t, rows.Err())
	return hits
}
