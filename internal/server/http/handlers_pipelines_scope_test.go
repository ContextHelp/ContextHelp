package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// Creating a pipeline that names an installed step answers 403
// INSUFFICIENT_SCOPE naming admin:steps to a caller that holds only
// admin:pipelines, and 201 once it holds both.
func TestCreatePipelineInstalledStepScope403(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	now := time.Now()
	if err := driver.Steps().Create(context.Background(), &storage.RegisteredStep{
		Name: "pii-mask", Source: "local", Path: t.TempDir(), InstalledAt: now, UpdatedAt: now,
		Metadata: &storage.StepMetadata{Name: "pii-mask", Execution: &storage.StepExecution{
			Type: "external", Executable: "pii-mask", ExecutableSHA256: strings.Repeat("0", 64),
		}},
	}); err != nil {
		t.Fatal(err)
	}
	svc := service.NewWithOptions(driver, jobs.NewQueue(driver.Jobs()), builtins.Registry(), search.NewEngine(driver), "", nil,
		[]service.Option{service.WithReservedStepNames(builtins.IsStepName)})

	post := func(name string, scopes ...authn.Scope) *httptest.ResponseRecorder {
		body := `{"name":"` + name + `","steps":"[{\"name\":\"noop\"},{\"name\":\"pii-mask\"}]"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/pipelines", strings.NewReader(body))
		ctx := authn.WithPrincipal(sharing.WithViewer(req.Context(), sharing.Unrestricted), &authn.Principal{ID: "prn_x", Kind: "person", Scopes: scopes})
		rec := httptest.NewRecorder()
		CreatePipeline(svc)(rec, req.WithContext(ctx))
		return rec
	}

	rec := post("my.denied", authn.ScopeAdminPipelines)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status %d, want 403: %s", rec.Code, rec.Body)
	}
	var env ErrorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env.Error.Code != CodeInsufficientScope || env.Error.Details["required_scope"] != string(authn.ScopeAdminSteps) {
		t.Fatalf("envelope %+v, want %s naming admin:steps", env, CodeInsufficientScope)
	}
	if !strings.Contains(rec.Header().Get("WWW-Authenticate"), "admin:steps") {
		t.Errorf("WWW-Authenticate %q", rec.Header().Get("WWW-Authenticate"))
	}

	if rec := post("my.allowed", authn.ScopeAdminPipelines, authn.ScopeAdminSteps); rec.Code != http.StatusCreated {
		t.Fatalf("status %d, want 201: %s", rec.Code, rec.Body)
	}
}
