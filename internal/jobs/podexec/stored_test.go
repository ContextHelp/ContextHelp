package podexec

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/podrun"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// podRunner plays the pod: it decodes the uploaded request and answers
// exec the way `dpkms worker run-draft` does, through RunRequest. The
// request it received is kept for assertions.
func podRunner(got *jobs.DraftJobRequest) *scriptRunner {
	return &scriptRunner{run: func(ctx context.Context, argv []string, _ podrun.RunOpts) (podrun.Result, error) {
		switch argv[1] {
		case "capabilities":
			return podrun.Result{Stdout: []byte(fullJobCapsJSON)}, nil
		case "create":
			return podrun.Result{Stdout: []byte(`{"name":"` + argv[2] + `","provider":"docker","status":"running"}`)}, nil
		case "upload":
			b, err := os.ReadFile(argv[3])
			if err != nil {
				return podrun.Result{ExitCode: 1}, err
			}
			return podrun.Result{}, json.Unmarshal(b, got)
		case "exec":
			b, _ := json.Marshal(RunRequest(ctx, *got))
			return podrun.Result{Stdout: b}, nil
		}
		return podrun.Result{}, nil
	}}
}

func storedFor(t *testing.T, steps ...string) (pipeline.Registry, *storage.Pipeline) {
	t.Helper()
	refs := make([]storage.StepRef, len(steps))
	for i, s := range steps {
		refs[i] = storage.StepRef{Name: s}
	}
	now := time.Now().Truncate(time.Second)
	def := storage.Pipeline{Name: "my.pod", Steps: refs, CreatedAt: now, UpdatedAt: now}
	// The host's registry knows installed steps; the pod's does not.
	reg := builtins.WithStored(builtins.Registry(), builtins.DefinitionSource([]storage.Pipeline{def}), builtins.BuildOpts{})
	return reg, &def
}

func TestExecutorCarriesStoredPipelineToPod(t *testing.T) {
	reg, _ := storedFor(t, "textcleaner", "noop")
	var got jobs.DraftJobRequest
	exec := NewExecutor(podrun.NewClient("/bin/pod", podRunner(&got), podrun.DefaultTimeouts()),
		Options{Provider: "docker", Image: "img", MaxPodDuration: 30 * time.Second})
	exec.SetDefinitions(func(name string) (*storage.Pipeline, bool) { return builtins.StoredDefinition(reg, name) })

	job := &storage.Job{ID: "j1", Type: "ingest:code", Pipeline: "my.pod", Payload: "hello  world", Source: "t"}
	draft, err := exec.Execute(context.Background(), job)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if len(got.Pipelines) != 1 || got.Pipelines[0].Name != "my.pod" {
		t.Fatalf("envelope pipelines = %+v, want my.pod", got.Pipelines)
	}
	// The host stamps the signature from its own registry (not on the wire).
	if draft.Pipeline != "my.pod" {
		t.Fatalf("draft pipeline=%q, want my.pod", draft.Pipeline)
	}

	// A built-in job carries nothing.
	got = jobs.DraftJobRequest{}
	if _, err := exec.Execute(context.Background(), &storage.Job{ID: "j2", Type: "ingest:code", Pipeline: "text.short", Payload: "plain note", Source: "t"}); err != nil {
		t.Fatalf("builtin execute: %v", err)
	}
	if len(got.Pipelines) != 0 {
		t.Fatalf("built-in job carried %d definitions", len(got.Pipelines))
	}
}

func TestPodFailsNamingMissingInstalledStep(t *testing.T) {
	_, def := storedFor(t, "noop", "pii-mask")
	res := RunRequest(context.Background(), jobs.DraftJobRequest{
		Job:       storage.Job{ID: "j", Type: "ingest:code", Pipeline: "my.pod", Payload: "x", Source: "t"},
		Pipelines: []storage.Pipeline{*def},
	})
	if !res.Permanent || !strings.Contains(res.Error, "pii-mask") {
		t.Fatalf("result = %+v, want permanent error naming pii-mask", res)
	}
}

func TestPodWithoutDefinitionDoesNotResolveStoredName(t *testing.T) {
	res := RunRequest(context.Background(), jobs.DraftJobRequest{
		Job: storage.Job{ID: "j", Type: "ingest:code", Pipeline: "my.pod", Payload: "x", Source: "t"},
	})
	if res.Error == "" {
		t.Fatal("a stored name with no carried definition must not resolve in the pod")
	}
}
