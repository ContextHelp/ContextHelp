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

// The error golden pins (status, code) for every error case of the
// routes the CLI migration touches, row by row as the error-code audit
// lists them, before any handler is refactored. A row id is the audit's
// (P1, EQ6, ...); per-kind rows run once per kind. The message is not
// pinned: the code is the contract.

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

func TestErrorGoldenTrackRoutes(t *testing.T) {
	var rows []gRow
	for _, group := range [][]gRow{
		goldenCaptureRows(),
		goldenListRows(),
		goldenSuggestRows(),
		goldenRelatedStanceRows(),
		goldenIngestRows(),
		goldenObjectRows(),
		goldenSearchRows(),
		goldenRestrictedRows(),
	} {
		rows = append(rows, group...)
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
