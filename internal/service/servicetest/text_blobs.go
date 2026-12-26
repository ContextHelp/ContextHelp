package servicetest

import (
	"context"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

const textBlobThreshold = 16

// RunTextBlobs saves externalized texts that differ only in case or
// whitespace on drv, by every order of two writers: each object keeps
// reading exactly what was saved to it, and a repeat of one that dedups
// onto a stored object leaves that object's content as it was.
func RunTextBlobs(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	pipes := pipeline.NewRegistry()
	if err := pipes.Register("test.externalize", &pipeline.Pipeline{
		PipelineName: "test.externalize",
		Steps:        []pipeline.PipelineStep{steps.NewExternalizer(drv.Blobs(), textBlobThreshold)},
	}); err != nil {
		t.Fatal(err)
	}
	q := jobs.NewQueue(drv.Jobs())
	cfg := config.Config{}
	cfg.Storage.Blob.Threshold = textBlobThreshold
	f := &binaryFixture{
		t: t, drv: drv,
		svc: service.New(drv, q, pipes, search.NewEngine(drv), "", nil, cfg),
		pool: jobs.NewWorkerPool(q, pipes, drv, 1, nil, config.JobsConfig{
			PollInterval: 50 * time.Millisecond, StaleTimeout: 30 * time.Minute, MaxRetries: 3, MaxHops: 5,
		}),
	}

	read := func(t *testing.T, id, want string) {
		t.Helper()
		obj, err := f.svc.GetObject(ctx, id)
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		if obj.RawContent != want {
			t.Errorf("object %s reads %q, want %q", id, obj.RawContent, want)
		}
	}
	save := func(t *testing.T, id, text string) {
		t.Helper()
		obj, err := f.svc.GetObject(ctx, id)
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		obj.RawContent, obj.TextContent = text, ""
		if err := f.svc.UpdateObject(ctx, obj); err != nil {
			t.Fatalf("update %s: %v", id, err)
		}
	}

	t.Run("two profiles", func(t *testing.T) {
		const first = "func main() {\n    Run()\n    Stop()\n}\n"
		const second = "func main() { run() stop() }"
		ids := map[string]string{}
		for _, profile := range []string{"txt-a", "txt-b"} {
			id, err := f.svc.Analyze(ctx, service.AnalyzeRequest{Content: "seed " + profile, Type: "text", Source: "txt-shared", Profile: profile, Raw: true})
			if err != nil {
				t.Fatalf("analyze: %v", err)
			}
			ids[profile] = id
		}
		a, b := ids["txt-a"], ids["txt-b"]
		save(t, a, first)
		save(t, b, second)
		read(t, a, first)
		read(t, b, second)
		// The first owner saves the same text again.
		save(t, a, first)
		read(t, a, first)
		read(t, b, second)
	})

	for name, pair := range map[string][2]string{
		"reinforce cosmetic after original": {"A Poem Of Two Lines\nand the Second One\n", "a poem of two lines and the second one"},
		"reinforce original after cosmetic": {"some other words on one line only", "Some Other Words\n  on ONE line only"},
	} {
		t.Run(name, func(t *testing.T) {
			capture := func(text string) string {
				t.Helper()
				jobID, err := f.svc.Analyze(ctx, service.AnalyzeRequest{Content: text, Type: "text", Source: name, Pipeline: "test.externalize", Force: true})
				if err != nil {
					t.Fatalf("analyze: %v", err)
				}
				return f.work(jobID).ResultID
			}
			id := capture(pair[0])
			read(t, id, pair[0])
			if again := capture(pair[1]); again != id {
				t.Fatalf("second capture made object %s, want the reinforced %s", again, id)
			}
			read(t, id, pair[0])
		})
	}
}
