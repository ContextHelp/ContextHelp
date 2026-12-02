package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/jobs/podexec"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/podrun"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// podScript plays the pod CLI: it keeps the request the host uploaded and
// answers exec the way `dpkms worker run-draft` does.
type podScript struct {
	mu  sync.Mutex
	req jobs.DraftJobRequest
}

func (p *podScript) Run(ctx context.Context, argv []string, _ podrun.RunOpts) (podrun.Result, error) {
	switch argv[1] {
	case "capabilities":
		return podrun.Result{Stdout: []byte(`{"tool":"pod","schema_version":"1.0","leaves":[{"path":"pod create"},{"path":"pod upload"},{"path":"pod exec"},{"path":"pod destroy"}]}`)}, nil
	case "create":
		return podrun.Result{Stdout: []byte(`{"name":"` + argv[2] + `","provider":"docker","status":"running"}`)}, nil
	case "upload":
		b, err := os.ReadFile(argv[3])
		if err != nil {
			return podrun.Result{ExitCode: 1}, err
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		return podrun.Result{}, json.Unmarshal(b, &p.req)
	case "exec":
		p.mu.Lock()
		req := p.req
		p.mu.Unlock()
		b, _ := json.Marshal(podexec.RunRequest(ctx, req))
		return podrun.Result{Stdout: b}, nil
	}
	return podrun.Result{}, nil
}

func (p *podScript) Start(context.Context, []string, podrun.RunOpts) (podrun.Proc, error) {
	return nil, errors.New("not used")
}

// serve wires the pod executor with the stored-definition lookup: a job
// for a stored pipeline that goes to a pod carries its definition.
func TestServeJobExecutorCarriesStoredDefinition(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	now := time.Now().Truncate(time.Second)
	if err := driver.Pipelines().Create(context.Background(), &storage.Pipeline{
		ID: "id-pod", Name: "my.pod", Steps: []storage.StepRef{{Name: "noop"}}, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	base := builtins.Registry()
	reg := builtins.WithStored(base, builtins.StoreSource(driver.Pipelines()), builtins.BuildOpts{})

	script := &podScript{}
	c := &config.Config{Jobs: config.JobsConfig{Executor: config.JobExecutorPod, MaxHops: 5}}
	install, err := prepareJobExecutor(c, jobExecDeps{
		detect:      func() (string, error) { return "/bin/pod", nil },
		runner:      script,
		projectSets: func(string, string, []string, string) (string, bool, error) { return "", false, nil },
	})
	if err != nil || install == nil {
		t.Fatalf("prepareJobExecutor: %v (install nil: %v)", err, install == nil)
	}

	q := jobs.NewQueue(driver.Jobs())
	pool := jobs.NewWorkerPool(q, reg, driver, 1, nil, config.JobsConfig{PollInterval: 20 * time.Millisecond, StaleTimeout: 5 * time.Minute, MaxRetries: 1, MaxHops: 5})
	install(pool, reg)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := q.Enqueue(ctx, &storage.Job{ID: "j-pod", Type: "ingest:document", Pipeline: "my.pod", Payload: "some text", Source: "t", MaxRetries: 1, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = pool.Start(ctx); close(done) }()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if j, err := q.Get(ctx, "j-pod"); err == nil && (j.Status == storage.JobCompleted || j.Status == storage.JobFailed) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	<-done

	j, err := q.Get(context.Background(), "j-pod")
	if err != nil || j.Status != storage.JobCompleted {
		t.Fatalf("job %+v err %v: want completed", j, err)
	}
	script.mu.Lock()
	defer script.mu.Unlock()
	if len(script.req.Pipelines) != 1 || script.req.Pipelines[0].Name != "my.pod" {
		t.Fatalf("pod request pipelines = %+v, want my.pod", script.req.Pipelines)
	}
}
