package federation

import (
	"bytes"
	"context"
	"database/sql"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// captureLogs routes the default logger, at debug level, into a buffer
// for the test's duration.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

// rawExec runs stmt on the SQLite database at path.
func rawExec(t *testing.T, path, stmt string) {
	t.Helper()
	raw, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(stmt); err != nil {
		t.Fatalf("%s: %v", stmt, err)
	}
}

// rawStrings returns the single text column query selects from the
// SQLite database at path, sorted.
func rawStrings(t *testing.T, path, query string) []string {
	t.Helper()
	raw, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	rows, err := raw.Query(query)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

func seqObject(id, hash string, seq int64) storage.KnowledgeObject {
	o := makeObject(id, hash)
	o.ChangeSeq = seq
	return o
}

func watermarkOf(t *testing.T, p *LocalPusher) int64 {
	t.Helper()
	wm, err := p.Watermark(context.Background())
	if err != nil {
		t.Fatalf("Watermark: %v", err)
	}
	return wm
}

// An entity without a slug is not pushed; the rest of the batch is.
func TestLocalPusher_EntityWithoutSlugSkipped(t *testing.T) {
	_, path := newTestDB(t)
	p := NewLocalPusher("fed", path, nil, storageutil.NewTestBlobStore(t))
	ents := []storage.Entity{{Slug: "", Title: "nameless"}, {Slug: "person/ada", Title: "Ada"}}
	if err := p.Push(context.Background(), []storage.KnowledgeObject{seqObject("o-1", "h-1", 3)}, nil, ents); err != nil {
		t.Fatalf("Push: %v", err)
	}
	if got := rawStrings(t, path, `SELECT slug FROM entities`); !slices.Equal(got, []string{"person/ada"}) {
		t.Errorf("target entities = %q, want only person/ada", got)
	}
	if wm := watermarkOf(t, p); wm != 3 {
		t.Errorf("watermark = %d, want 3", wm)
	}
}

// An entity the target refuses fails the push before any object is
// written; the watermark stays.
func TestLocalPusher_EntityWriteFailureStopsBatch(t *testing.T) {
	_, path := newTestDB(t)
	rawExec(t, path, `CREATE TRIGGER refuse_entities BEFORE INSERT ON entities BEGIN SELECT RAISE(ABORT, 'entity refused'); END`)
	p := NewLocalPusher("fed", path, nil, storageutil.NewTestBlobStore(t))
	err := p.Push(context.Background(), []storage.KnowledgeObject{seqObject("o-1", "h-1", 3)}, nil,
		[]storage.Entity{{Slug: "person/ada", Title: "Ada"}})
	if err == nil || !strings.Contains(err.Error(), `upsert entity "person/ada"`) {
		t.Fatalf("Push error = %v, want the entity upsert failure", err)
	}
	if got := rawStrings(t, path, `SELECT id FROM objects`); len(got) != 0 {
		t.Errorf("objects written after the entity failure: %q", got)
	}
	if wm := watermarkOf(t, p); wm != 0 {
		t.Errorf("watermark = %d, want 0", wm)
	}
}

// An object whose content the target already holds, under another id,
// is skipped by its content hash, without reaching the insert.
func TestLocalPusher_SameContentUnderAnotherIDSkipped(t *testing.T) {
	_, path := newTestDB(t)
	p := NewLocalPusher("fed", path, nil, storageutil.NewTestBlobStore(t))
	if err := p.Push(context.Background(), []storage.KnowledgeObject{seqObject("o-a", "h-same", 1)}, nil, nil); err != nil {
		t.Fatalf("seed Push: %v", err)
	}
	logs := captureLogs(t)
	if err := p.Push(context.Background(), []storage.KnowledgeObject{seqObject("o-b", "h-same", 2)}, nil, nil); err != nil {
		t.Fatalf("Push: %v", err)
	}
	if got := rawStrings(t, path, `SELECT id FROM objects`); !slices.Equal(got, []string{"o-a"}) {
		t.Errorf("target objects = %q, want only o-a", got)
	}
	if strings.Contains(logs.String(), "UNIQUE collision") {
		t.Errorf("the skip reached the insert:\n%s", logs)
	}
	if wm := watermarkOf(t, p); wm != 2 {
		t.Errorf("watermark = %d, want 2", wm)
	}
}

// An object with no content hash whose id the target already holds is
// skipped by the id check, without reaching the insert.
func TestLocalPusher_PreExistingIDWithoutHashSkipped(t *testing.T) {
	_, path := newTestDB(t)
	p := NewLocalPusher("fed", path, nil, storageutil.NewTestBlobStore(t))
	if err := p.Push(context.Background(), []storage.KnowledgeObject{seqObject("o-x", "", 1)}, nil, nil); err != nil {
		t.Fatalf("seed Push: %v", err)
	}
	logs := captureLogs(t)
	if err := p.Push(context.Background(), []storage.KnowledgeObject{seqObject("o-x", "", 2)}, nil, nil); err != nil {
		t.Fatalf("Push: %v", err)
	}
	out := logs.String()
	if !strings.Contains(out, "skipping pre-existing object id") || strings.Contains(out, "UNIQUE collision") {
		t.Errorf("want the id-check skip and no insert collision:\n%s", out)
	}
	if wm := watermarkOf(t, p); wm != 2 {
		t.Errorf("watermark = %d, want 2", wm)
	}
}

// An object whose id the target holds under other content collides on
// insert; the collision is skipped and the rest of the batch and the
// watermark still land.
func TestLocalPusher_IDCollisionOnInsertSkipped(t *testing.T) {
	_, path := newTestDB(t)
	p := NewLocalPusher("fed", path, nil, storageutil.NewTestBlobStore(t))
	if err := p.Push(context.Background(), []storage.KnowledgeObject{seqObject("o-1", "h-old", 1)}, nil, nil); err != nil {
		t.Fatalf("seed Push: %v", err)
	}
	logs := captureLogs(t)
	batch := []storage.KnowledgeObject{seqObject("o-1", "h-new", 4), seqObject("o-2", "h-2", 5)}
	if err := p.Push(context.Background(), batch, nil, nil); err != nil {
		t.Fatalf("Push: %v", err)
	}
	if got := rawStrings(t, path, `SELECT id FROM objects`); !slices.Equal(got, []string{"o-1", "o-2"}) {
		t.Errorf("target objects = %q, want o-1 and o-2", got)
	}
	if !strings.Contains(logs.String(), "UNIQUE collision, skipping row") {
		t.Errorf("want the insert collision skipped:\n%s", logs)
	}
	if wm := watermarkOf(t, p); wm != 5 {
		t.Errorf("watermark = %d, want 5", wm)
	}
}

// Edges travel with the objects this push writes, and only those: an
// edge of a skipped object, or of no object in the batch, stays behind.
// An edge between two written objects is created once.
func TestLocalPusher_EdgesOnlyForWrittenObjects(t *testing.T) {
	_, path := newTestDB(t)
	p := NewLocalPusher("fed", path, nil, storageutil.NewTestBlobStore(t))
	if err := p.Push(context.Background(), []storage.KnowledgeObject{seqObject("o-1", "h-1", 1)}, nil, nil); err != nil {
		t.Fatalf("seed Push: %v", err)
	}
	logs := captureLogs(t)
	batch := []storage.KnowledgeObject{seqObject("o-1", "h-1", 2), seqObject("o-2", "h-2", 3), seqObject("o-3", "h-3", 4)}
	edges := []storage.Edge{
		makeEdge("e-skipped", "o-1", "o-9"),
		makeEdge("e-written", "o-2", "o-1"),
		makeEdge("e-between", "o-2", "o-3"),
		makeEdge("e-elsewhere", "o-8", "o-9"),
	}
	if err := p.Push(context.Background(), batch, edges, nil); err != nil {
		t.Fatalf("Push: %v", err)
	}
	if got := rawStrings(t, path, `SELECT id FROM edges`); !slices.Equal(got, []string{"e-between", "e-written"}) {
		t.Errorf("target edges = %q, want e-between and e-written", got)
	}
	if strings.Contains(logs.String(), "UNIQUE collision on edge") {
		t.Errorf("an edge was inserted twice:\n%s", logs)
	}
}

// An edge the target already holds is skipped; the push and its
// watermark still land.
func TestLocalPusher_EdgeAlreadyAtTargetSkipped(t *testing.T) {
	target, path := newTestDB(t)
	e := makeEdge("e-1", "o-3", "o-1")
	if err := target.Edges().Create(context.Background(), &e); err != nil {
		t.Fatalf("seed edge: %v", err)
	}
	logs := captureLogs(t)
	p := NewLocalPusher("fed", path, nil, storageutil.NewTestBlobStore(t))
	if err := p.Push(context.Background(), []storage.KnowledgeObject{seqObject("o-3", "h-3", 6)}, []storage.Edge{e}, nil); err != nil {
		t.Fatalf("Push: %v", err)
	}
	if !strings.Contains(logs.String(), "UNIQUE collision on edge") {
		t.Errorf("want the edge collision skipped:\n%s", logs)
	}
	if wm := watermarkOf(t, p); wm != 6 {
		t.Errorf("watermark = %d, want 6", wm)
	}
}

// An edge the target refuses for any other reason fails the push; the
// watermark stays.
func TestLocalPusher_EdgeWriteFailureStopsBatch(t *testing.T) {
	_, path := newTestDB(t)
	rawExec(t, path, `CREATE TRIGGER refuse_edges BEFORE INSERT ON edges BEGIN SELECT RAISE(ABORT, 'edge refused'); END`)
	p := NewLocalPusher("fed", path, nil, storageutil.NewTestBlobStore(t))
	err := p.Push(context.Background(), []storage.KnowledgeObject{seqObject("o-1", "h-1", 3)},
		[]storage.Edge{makeEdge("e-1", "o-1", "o-2")}, nil)
	if err == nil || !strings.Contains(err.Error(), `create edge "e-1"`) {
		t.Fatalf("Push error = %v, want the edge create failure", err)
	}
	if wm := watermarkOf(t, p); wm != 0 {
		t.Errorf("watermark = %d, want 0", wm)
	}
}
