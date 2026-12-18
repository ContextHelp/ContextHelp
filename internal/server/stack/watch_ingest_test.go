package stack

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/watcher"
)

// The watcher ingester submits as the system caller "watcher": its jobs
// are admitted under system:watcher, a share of their own.
func TestWatcherIngesterIsSystemCaller(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	svc := service.New(driver, jobs.NewQueue(driver.Jobs()), builtins.Registry(), search.NewEngine(driver), "", nil)
	id, err := ServiceIngester(svc).Analyze(context.Background(), watcher.Request{Content: "watched", Type: "text", Source: "file:///w"})
	if err != nil {
		t.Fatal(err)
	}
	job, err := driver.Jobs().Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if job.AdmissionScope != "system:"+WatcherCaller {
		t.Errorf("admission scope %q, want system:%s", job.AdmissionScope, WatcherCaller)
	}
}
