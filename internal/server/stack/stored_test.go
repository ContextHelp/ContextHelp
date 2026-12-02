package stack

import (
	"context"
	"strings"
	"testing"
	"time"

	kitbus "hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

func seedStoredPipeline(t *testing.T, driver storage.StorageDriver, name string, steps ...string) {
	t.Helper()
	now := time.Now().Truncate(time.Second)
	refs := make([]storage.StepRef, len(steps))
	for i, s := range steps {
		refs[i] = storage.StepRef{Name: s}
	}
	if err := driver.Pipelines().Create(context.Background(), &storage.Pipeline{
		ID: "id-" + name, Name: name, Steps: refs, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
}

func installStep(t *testing.T, driver storage.StorageDriver, name string) {
	t.Helper()
	now := time.Now()
	if err := driver.Steps().Create(context.Background(), &storage.RegisteredStep{
		Name: name, Source: "local", Path: t.TempDir(), InstalledAt: now, UpdatedAt: now,
		Metadata: &storage.StepMetadata{Name: name, Execution: &storage.StepExecution{
			Type: "external", Executable: name, ExecutableSHA256: strings.Repeat("0", 64),
		}},
	}); err != nil {
		t.Fatal(err)
	}
}

// A stored pipeline resolves in the daemon's registry, built from built-in
// and installed steps, and the queue accepts a job that names it: the
// bug was a 400 at enqueue for every pipeline `dpkms pipeline create` made.
func TestBuildLoadsStoredPipelines(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	installStep(t, driver, "pii-mask")
	seedStoredPipeline(t, driver, "my.masked", "textcleaner", "pii-mask")
	st, err := buildWithDriver(&config.Config{}, driver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer st.Close()

	p, err := st.Pipelines.Get("my.masked")
	if err != nil {
		t.Fatalf("stored pipeline does not resolve: %v", err)
	}
	var names []string
	for _, s := range p.Steps {
		names = append(names, s.Name())
	}
	if len(names) != 2 || names[1] != "pii-mask" || p.Signature == "" {
		t.Fatalf("steps %v sig %q: want text_cleaner, pii-mask and a signature", names, p.Signature)
	}

	job := &storage.Job{ID: "j1", Type: "ingest:text", Pipeline: "my.masked", Payload: "x", Source: "t", MaxRetries: 1}
	if err := st.Queue.Enqueue(context.Background(), job); err != nil {
		t.Fatalf("enqueue by stored name: %v", err)
	}
	if err := st.Queue.Enqueue(context.Background(), &storage.Job{ID: "j2", Type: "ingest:text", Pipeline: "my.nope", Payload: "x", Source: "t"}); err == nil {
		t.Fatal("enqueue of an unknown pipeline must still fail")
	}
}

// Stored detectors load at start: a url_pattern detector routes to a
// stored pipeline, and one aimed at a pipeline that does not resolve is
// skipped without stopping the start.
func TestBuildLoadsStoredDetectors(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	seedStoredPipeline(t, driver, "my.gh", "noop")
	now := time.Now()
	for _, d := range []storage.DetectorRecord{
		{ID: "d1", Kind: storage.DetectorKindURLPattern, Name: "gh", PipelineName: "my.gh", Pattern: `github\.com/acme/`, Priority: 10, Enabled: true},
		{ID: "d2", Kind: storage.DetectorKindExtension, Name: "off", PipelineName: "my.gh", Pattern: ".zzz", Priority: 10, Enabled: false},
		{ID: "d3", Kind: storage.DetectorKindExtension, Name: "dead", PipelineName: "my.missing", Pattern: ".qqq", Priority: 10, Enabled: true},
	} {
		d.CreatedAt, d.UpdatedAt = now, now
		if err := driver.Detectors().Create(context.Background(), &d); err != nil {
			t.Fatal(err)
		}
	}
	var warn strings.Builder
	cfg := stubProviders(&config.Config{})
	st, err := Build(Inputs{Config: cfg, Driver: driver, PolicyBus: kitbus.New(), Warnings: &warn})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer st.Close()

	if got := st.Pipelines.Detect(pipeline.DetectInput{Source: "https://github.com/acme/x"}); got != "my.gh" {
		t.Errorf("url detector routed to %q, want my.gh", got)
	}
	if got := st.Pipelines.Detect(pipeline.DetectInput{Source: "a.zzz"}); got == "my.gh" {
		t.Error("a disabled detector routed")
	}
	if got := st.Pipelines.Detect(pipeline.DetectInput{Source: "a.qqq"}); got == "my.missing" {
		t.Error("a detector for an unresolvable pipeline routed")
	}
	if !strings.Contains(warn.String(), "d3") {
		t.Errorf("warnings %q: want the skipped detector named", warn.String())
	}
}

// A stored pipeline a built-in's name hides does not run, and the start
// says so.
func TestBuildReportsShadowedStoredPipeline(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	seedStoredPipeline(t, driver, "text.short", "noop")
	var warn strings.Builder
	cfg := stubProviders(&config.Config{})
	st, err := Build(Inputs{Config: cfg, Driver: driver, PolicyBus: kitbus.New(), Warnings: &warn})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer st.Close()
	if !strings.Contains(warn.String(), `"text.short" is shadowed`) {
		t.Errorf("warnings %q: want the shadowed pipeline named", warn.String())
	}
	p, err := st.Pipelines.Get("text.short")
	if err != nil || len(p.Steps) < 2 {
		t.Errorf("the built-in must run, got %v err %v", p, err)
	}
}
