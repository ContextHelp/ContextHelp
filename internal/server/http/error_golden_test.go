package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// The error golden pins (status, code) for every error path of the
// routes the CLI migration touches, one row per error path of each
// route, before any handler is refactored. A row id names the route
// group and the path within it (P1, EQ6, ...); per-kind rows run once
// per kind. The message is not pinned: the code is the contract.

// errGoldenInternal is a store failure carrying internal driver text.
var errGoldenInternal = errors.New("UNIQUE constraint failed: objects.golden_internal_column")

// errGoldenRestricted is a scoped store's refusal of an owner-only read.
var errGoldenRestricted = fmt.Errorf("golden read: %w", storage.ErrRestrictedViewer)

// errGoldenNoViewer is shaped as a scoped store's refusal when no viewer
// is attached: it wraps both sentinels, as refuseRead does.
var errGoldenNoViewer = fmt.Errorf("golden read: %w: %w", storage.ErrNoViewer, storage.ErrRestrictedViewer)

// gEnv is one service over a fault-injecting driver, served by the full
// router (private instance: every request is the owner's).
type gEnv struct {
	drv    *faultDriver
	svc    *service.Service
	router http.Handler
}

func newGEnv(t *testing.T) *gEnv {
	t.Helper()
	drv := newFaultDriver(storageutil.NewTestDriver(t))
	svc := service.New(drv, jobs.NewQueue(drv.Jobs()), builtins.Registry(), search.NewEngine(drv), "", nil)
	return &gEnv{drv: drv, svc: svc, router: NewRouter(svc, false, nil)}
}

// gBody turns a body into a reader: a string is sent as is, nil as no
// body, anything else as JSON.
func gBody(body any) io.Reader {
	switch b := body.(type) {
	case nil:
		return nil
	case string:
		return strings.NewReader(b)
	case []byte:
		return bytes.NewReader(b)
	default:
		raw, _ := json.Marshal(b)
		return bytes.NewReader(raw)
	}
}

// do serves one request through the router as the owner.
func (e *gEnv) do(method, path string, body any, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, gBody(body))
	req.Host = "127.0.0.1"
	req.RemoteAddr = "127.0.0.1:40000"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rr := httptest.NewRecorder()
	e.router.ServeHTTP(rr, req)
	return rr
}

// as serves one request to h directly under ctx (a viewer, or none).
func gServe(ctx context.Context, h http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(ctx, method, path, gBody(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

// gAs serves one request to h as viewer v.
func gAs(v sharing.Viewer, h http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	return gServe(sharing.WithViewer(context.Background(), v), h, method, path, body)
}

// gRow is one golden row: run serves the request, the answer must be
// status and code.
type gRow struct {
	id     string
	status int
	code   string
	run    func(t *testing.T, e *gEnv) *httptest.ResponseRecorder
}

func gCode(t *testing.T, rr *httptest.ResponseRecorder) string {
	t.Helper()
	var env ErrorEnvelope
	if err := json.Unmarshal(rr.Body.Bytes(), &env); err != nil {
		return ""
	}
	return env.Error.Code
}

// goldenErrorPathIDs are the ids of the per-route error-path rows, all
// 175: the golden runs each once (G and D once per kind), so a dropped
// row fails here.
var goldenErrorPathIDs = strings.Fields(
	"P1 P2 P3 P4 P5 P6 P7 P8 P9 P10 P11 P12 P13 S1 S2 S3 S4 S5 S6 S7 S8 S9 S10 S11 S12 S13 S14 E1 E2 E3 " +
		"E4 E5 E6 E7 E8 E9 E10 E11 E12 E13 E14 E15 E16 E17 I1 I2 I3 I4 I5 I6 I7 I8 I9 I10 I11 I12 I13 I14 I15 I16 I17 V1 V2 " +
		"V3 V4 V5 V6 V7 V8 V9 V10 R1 R2 C1 C2 C3 C4 C5 C6 C7 L1 L2 L3 L4 L5 L6 G1 G2 G3 G4 G5 D1 D2 D3 D4 D5 " +
		"Q1 Q2 Q3 Q4 Q5 Q6 T1 T2 T3 T4 N1 N2 N3 N4 N5 N6 A1 A2 A3 A4 A5 A6 A7 A8 A9 A10 A11 A12 EQ1 EQ2 EQ3 " +
		"EQ4 EQ5 EQ6 EQ7 EQ8 EQ9 O1 O2 PA1 PA2 PA3 PA4 PA5 PA6 PA7 PA8 PA9 PA10 PA11 LO1 LO2 LO3 LO4 LO5 LO6 " +
		"LO7 F1 F2 F3 F4 F5 SE1 SE2 SE3 FI1 FI2 FI3 FI4 FI5 FI6 FI7 TG1 TG2 TG3 EV1 EV2 EV3 EV4 SH1 SH2 SD1 " +
		"SD2")

// goldenRowCount is every row the golden runs: the 179 error-path rows, 10 more
// for G and D running for tags and mentions, a restricted and a
// no-viewer row on each of the 25 routes whose 500 echoed the error,
// and the 6 of GET /objects/{id}/related.
const goldenRowCount = 179 + 10 + 2*25 + 6

func goldenErrorPathRows() []gRow {
	var rows []gRow
	for _, group := range [][]gRow{
		goldenCaptureRows(),
		goldenListRows(),
		goldenSuggestRows(),
		goldenRelatedStanceRows(),
		goldenIngestRows(),
		goldenObjectRows(),
		goldenSearchRows(),
	} {
		rows = append(rows, group...)
	}
	return rows
}

// The error-path rows are exactly goldenErrorPathIDs, the rest exactly the 25
// routes' restricted and no-viewer pairs and the related rows.
func TestErrorGoldenRowSet(t *testing.T) {
	paths := map[string]bool{}
	for _, row := range goldenErrorPathRows() {
		base, _, _ := strings.Cut(row.id, "/")
		paths[base] = true
	}
	want := map[string]bool{}
	for _, id := range goldenErrorPathIDs {
		want[id] = true
		if !paths[id] {
			t.Errorf("error-path row %s has no golden row", id)
		}
	}
	if len(want) != 179 {
		t.Errorf("%d error-path ids, want 179", len(want))
	}
	for id := range paths {
		if !want[id] {
			t.Errorf("golden row %s is not an error-path row", id)
		}
	}
	restricted := map[string]bool{}
	for _, row := range goldenRestrictedRows() {
		restricted[row.id] = true
	}
	for _, d := range d9Routes {
		if !restricted[d.Key+"/restricted"] || !restricted[d.Key+"/noviewer"] {
			t.Errorf("%s: restricted or no-viewer row missing", d.Key)
		}
	}
	if n := len(goldenTrackRows()); n != goldenRowCount {
		t.Errorf("%d golden rows, want %d", n, goldenRowCount)
	}
}

func goldenTrackRows() []gRow {
	rows := goldenErrorPathRows()
	rows = append(rows, goldenRestrictedRows()...)
	return append(rows, goldenObjectRelatedRows()...)
}

func TestErrorGoldenTrackRoutes(t *testing.T) {
	rows := goldenTrackRows()
	if len(rows) != goldenRowCount {
		t.Fatalf("%d golden rows, want %d", len(rows), goldenRowCount)
	}
	seen := map[string]bool{}
	for _, row := range rows {
		if seen[row.id] {
			t.Fatalf("duplicate golden row %s", row.id)
		}
		seen[row.id] = true
		t.Run(row.id, func(t *testing.T) {
			e := newGEnv(t)
			rr := row.run(t, e)
			if rr.Code != row.status || gCode(t, rr) != row.code {
				t.Errorf("got %d %q, want %d %q: %s", rr.Code, gCode(t, rr), row.status, row.code, rr.Body.String())
			}
		})
	}
}

// seedGoldenObject stores one active owner note and returns its ID.
func seedGoldenObject(t *testing.T, e *gEnv, id string) string {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	if err := e.drv.StorageDriver.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
		ID: id, Type: "note", Status: storage.ObjectStatusActive,
		RawContent: "golden body", ContentHash: "sha256:" + id, Source: "golden:" + id, SourceKey: "golden:" + id,
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

// seedArchivedPipeline stores an archived pipeline named user.archived.
func seedArchivedPipeline(t *testing.T, e *gEnv) {
	t.Helper()
	now := time.Now().Truncate(time.Second)
	if err := e.svc.Store(ownerCtx()).Pipelines().Create(ownerCtx(), &storage.Pipeline{
		ID: "p-arch", Name: "user.archived", Archived: true, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
}

// gRouted mounts h at pattern on a bare chi router, so URL parameters
// and the route pattern resolve as they do behind the full router.
func gRouted(h http.Handler, pattern string) http.Handler {
	r := chi.NewRouter()
	r.Handle(pattern, h)
	return r
}
