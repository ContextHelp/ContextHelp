package grpc_test

import (
	"context"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"

	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	grpcserver "github.com/ideacrafterslabs/ctxt/internal/server/grpc"
	pb "github.com/ideacrafterslabs/ctxt/internal/server/grpc/pb"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// newTestServer creates a gRPC server on a random port, returns the address and
// a cancel func that stops the server.
func newTestServer(t *testing.T) (addr string, conn *grpc.ClientConn) {
	t.Helper()
	addr, conn, _ = newTestServerOver(t)
	return addr, conn
}

// newTestServerOver is newTestServer that also returns the driver the
// server reads, for tests that seed it.
func newTestServerOver(t *testing.T) (addr string, conn *grpc.ClientConn, driver storage.StorageDriver) {
	t.Helper()

	driver = storageutil.NewTestDriver(t)
	q := jobs.NewQueue(driver.Jobs())
	pipes := builtins.Registry()
	engine := search.NewEngine(driver)
	svc := service.New(driver, q, pipes, engine, "", nil)

	// Pick an OS-assigned port.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr = ln.Addr().String()
	ln.Close() // release so the server can rebind

	srv := grpcserver.New(addr, svc)
	ctx, cancel := context.WithCancel(context.Background())

	go func() {
		if err := srv.Start(ctx); err != nil && ctx.Err() == nil {
			t.Logf("grpc server error: %v", err)
		}
	}()
	t.Cleanup(cancel)

	// Dial. grpc.NewClient is lazy: it returns before a connection exists, so
	// on its own it proves nothing about the server being up.
	conn, err = grpc.NewClient(addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { conn.Close() })

	waitForServing(t, conn)

	return addr, conn, driver
}

// waitForServing blocks until the server answers a health check, so a test
// never races the listener.
//
// srv.Start binds inside a goroutine, and the address was obtained by binding
// a probe listener and closing it again, so nothing guarantees the server has
// rebound by the time a test issues its first RPC. Without this the first RPC
// intermittently fails with "connection refused" — a flake that surfaces in
// whichever test happens to run first, not in a consistent one.
func waitForServing(t *testing.T, conn *grpc.ClientConn) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	hc := grpc_health_v1.NewHealthClient(conn)
	for {
		resp, err := hc.Check(ctx, &grpc_health_v1.HealthCheckRequest{})
		if err == nil && resp.Status == grpc_health_v1.HealthCheckResponse_SERVING {
			return
		}
		if ctx.Err() != nil {
			t.Fatalf("grpc server not serving within timeout: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestHealthCheck(t *testing.T) {
	_, conn := newTestServer(t)

	hc := grpc_health_v1.NewHealthClient(conn)
	resp, err := hc.Check(context.Background(), &grpc_health_v1.HealthCheckRequest{})
	if err != nil {
		t.Fatalf("health check: %v", err)
	}
	if resp.Status != grpc_health_v1.HealthCheckResponse_SERVING {
		t.Errorf("status: got %s, want SERVING", resp.Status)
	}
}

func TestAnalyze_EmptyContent(t *testing.T) {
	_, conn := newTestServer(t)

	c := pb.NewAnalyzeServiceClient(conn)
	_, err := c.Analyze(context.Background(), &pb.AnalyzeRequest{Content: ""})
	if err == nil {
		t.Error("expected error for empty content")
	}
}

func TestAnalyze_Success(t *testing.T) {
	_, conn := newTestServer(t)

	c := pb.NewAnalyzeServiceClient(conn)
	resp, err := c.Analyze(context.Background(), &pb.AnalyzeRequest{
		Content: "hello world",
		Type:    "text",
	})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if resp.JobId == "" {
		t.Error("expected non-empty job_id")
	}
}

func TestListJobs_Empty(t *testing.T) {
	_, conn := newTestServer(t)

	c := pb.NewJobServiceClient(conn)
	resp, err := c.ListJobs(context.Background(), &pb.ListJobsRequest{})
	if err != nil {
		t.Fatalf("list jobs: %v", err)
	}
	if resp == nil {
		t.Fatal("nil response")
	}
}

func TestGetJob_NotFound(t *testing.T) {
	_, conn := newTestServer(t)

	c := pb.NewJobServiceClient(conn)
	_, err := c.GetJob(context.Background(), &pb.GetJobRequest{Id: "nonexistent"})
	if code := status.Code(err); code != codes.NotFound {
		t.Errorf("code = %v, want NotFound (err: %v)", code, err)
	}
}

func TestListEntities_Empty(t *testing.T) {
	_, conn := newTestServer(t)

	c := pb.NewEntityServiceClient(conn)
	resp, err := c.ListEntities(context.Background(), &pb.ListEntitiesRequest{})
	if err != nil {
		t.Fatalf("list entities: %v", err)
	}
	if resp == nil {
		t.Fatal("nil response")
	}
}

func TestSearch_MissingQuery(t *testing.T) {
	_, conn := newTestServer(t)

	c := pb.NewQueryServiceClient(conn)
	_, err := c.Search(context.Background(), &pb.SearchRequest{Query: ""})
	if err == nil {
		t.Error("expected error for empty query")
	}
}

func TestListObjects_Empty(t *testing.T) {
	_, conn := newTestServer(t)

	c := pb.NewQueryServiceClient(conn)
	resp, err := c.ListObjects(context.Background(), &pb.ListObjectsRequest{})
	if err != nil {
		t.Fatalf("list objects: %v", err)
	}
	if resp == nil {
		t.Fatal("nil response")
	}
}

// Search and NodeAwareSearch with a profile_id answer every profile's
// objects: the profile is a lens, never a filter.
func TestSearch_ProfileIsALens(t *testing.T) {
	_, conn, driver := newTestServerOver(t)
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	now := time.Now().Truncate(time.Second)
	for id, profile := range map[string]string{"g-alpha": "alpha", "g-beta": "beta", "g-none": ""} {
		if err := driver.Objects().Create(ctx, &storage.KnowledgeObject{ID: id, Type: "note", ProfileID: profile, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	c := pb.NewQueryServiceClient(conn)
	for _, profile := range []string{"", "alpha", "nobody"} {
		resp, err := c.Search(context.Background(), &pb.SearchRequest{Query: "type==note", ProfileId: profile})
		if err != nil {
			t.Fatalf("search %q: %v", profile, err)
		}
		if resp.Total != 3 {
			t.Errorf("Search profile %q: total %d, want 3", profile, resp.Total)
		}
		na, err := c.NodeAwareSearch(context.Background(), &pb.NodeAwareSearchRequest{Query: "type==note", ProfileId: profile})
		if err != nil {
			t.Fatalf("node-aware search %q: %v", profile, err)
		}
		if len(na.Results) != 3 {
			t.Errorf("NodeAwareSearch profile %q: %d results, want 3", profile, len(na.Results))
		}
	}
}

// An identical Analyze within the dedup window answers with the first
// job and says so; once that job failed, the answer carries its status
// and nothing re-runs.
func TestAnalyze_Dedup(t *testing.T) {
	_, conn, driver := newTestServerOver(t)
	c := pb.NewAnalyzeServiceClient(conn)
	req := &pb.AnalyzeRequest{Content: "the same words", Type: "text"}
	first, err := c.Analyze(context.Background(), req)
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if first.Deduplicated != "" || first.Status != "" {
		t.Fatalf("first answer = %+v", first)
	}
	again, err := c.Analyze(context.Background(), req)
	if err != nil {
		t.Fatalf("analyze again: %v", err)
	}
	if again.JobId != first.JobId || again.Deduplicated != service.DeduplicatedContent || again.Status != "" {
		t.Fatalf("dedup answer = %+v, want job %s deduplicated", again, first.JobId)
	}
	if err := driver.Jobs().Fail(context.Background(), first.JobId, "boom"); err != nil {
		t.Fatal(err)
	}
	failed, err := c.Analyze(context.Background(), req)
	if err != nil {
		t.Fatalf("analyze after failure: %v", err)
	}
	if failed.JobId != first.JobId || failed.Deduplicated != service.DeduplicatedContent || failed.Status != string(storage.JobFailed) {
		t.Fatalf("answer on the failed job = %+v", failed)
	}
	job, err := driver.Jobs().Get(context.Background(), first.JobId)
	if err != nil || job.Status != storage.JobFailed || job.ReplayCount != 0 {
		t.Fatalf("job = %+v, %v; want failed, not re-run", job, err)
	}
}

// A new wording of a pending capture is merged into it: the answer
// names the capture's job, resubmit "updated" and the field it changed.
// An exact repeat of that wording is a duplicate again.
func TestAnalyze_Resubmit(t *testing.T) {
	_, conn, driver := newTestServerOver(t)
	c := pb.NewAnalyzeServiceClient(conn)
	first, err := c.Analyze(context.Background(), &pb.AnalyzeRequest{Content: "the same words", Type: "text"})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	reworded := &pb.AnalyzeRequest{Content: "The  SAME words", Type: "text"}
	got, err := c.Analyze(context.Background(), reworded)
	if err != nil {
		t.Fatalf("resubmit: %v", err)
	}
	if got.JobId != first.JobId || got.Resubmit != service.ResubmitUpdated || len(got.Updated) != 1 || got.Updated[0] != "raw_content" || got.Deduplicated != "" {
		t.Fatalf("resubmit answer = %+v, want job %s updated [raw_content]", got, first.JobId)
	}
	job, err := driver.Jobs().Get(context.Background(), first.JobId)
	if err != nil || job.Payload != reworded.Content {
		t.Fatalf("job payload = %q, %v; want the new wording", job.Payload, err)
	}
	again, err := c.Analyze(context.Background(), reworded)
	if err != nil {
		t.Fatalf("repeat: %v", err)
	}
	if again.Resubmit != "" || len(again.Updated) != 0 || again.Deduplicated != service.DeduplicatedContent {
		t.Fatalf("repeat answer = %+v, want a duplicate", again)
	}
}
