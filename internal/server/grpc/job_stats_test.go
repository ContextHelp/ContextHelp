package grpc

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/ideacrafterslabs/ctxt/internal/admission"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	pb "github.com/ideacrafterslabs/ctxt/internal/server/grpc/pb"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// A non-owner principal is refused GetJobStats PermissionDenied before
// the handler runs; a restricted viewer that reached the handler gets
// PermissionDenied and no stats.
func TestGRPCJobStatsRefusedNonOwner(t *testing.T) {
	unary := chainUnary(authUnaryInterceptor(capChain(), nil, nil, nil), visibilityUnaryInterceptor(visibilityConfig{}))
	ran := false
	_, err := unary(bearer(capPersonToken), nil, unaryInfo(pb.JobService_GetJobStats_FullMethodName),
		func(context.Context, any) (any, error) { ran = true; return "ok", nil })
	if st, _ := status.FromError(err); ran || st.Code() != codes.PermissionDenied {
		t.Errorf("person: ran=%v err=%v, want PermissionDenied before the handler", ran, err)
	}

	driver := storageutil.NewTestDriver(t)
	svc := service.New(driver, jobs.NewQueue(driver.Jobs()), builtins.Registry(), search.NewEngine(driver), "", nil)
	v, err := sharing.Compile(sharing.Input{PrincipalID: "prn_person"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := newJobHandler(svc).GetJobStats(sharing.WithViewer(context.Background(), v), &pb.GetJobStatsRequest{})
	if status.Code(err) != codes.PermissionDenied || got != nil {
		t.Errorf("restricted viewer: stats=%v err=%v, want PermissionDenied and none", got, err)
	}
}

// A replay refused for its provider is Unavailable, as an overload is.
func TestProviderUnavailableStatus(t *testing.T) {
	err := toStatus(context.Background(), "analyze", &admission.ProviderUnavailableError{Provider: "provider.llm", RetryAfter: 10 * time.Second})
	if status.Code(err) != codes.Unavailable {
		t.Fatalf("code %v (%v), want Unavailable", status.Code(err), err)
	}
}

// The hour's window carries the resubmit counters: of the dedup hits,
// those merged into the earlier capture, and the amendments dropped.
func TestJobStatsToProtoResubmitCounters(t *testing.T) {
	got := jobStatsToProto(service.JobStats{Window1h: &service.WindowStats{DedupHits: 5, DedupUpdated: 3, AmendmentsDropped: 2}})
	w := got.GetWindow_1H()
	if w.GetDedupHits() != 5 || w.GetDedupUpdated() != 3 || w.GetAmendmentsDropped() != 2 {
		t.Errorf("window = %+v, want dedup_hits 5, dedup_updated 3, amendments_dropped 2", w)
	}
}
