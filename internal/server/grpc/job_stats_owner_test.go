package grpc_test

import (
	"context"
	"testing"

	pb "github.com/ideacrafterslabs/ctxt/internal/server/grpc/pb"
	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// GetJobStats over the wire answers the owner with populated stats;
// without a running server's sources they are not live.
// TestGRPCJobStatsRefusedNonOwner covers every other caller.
func TestGRPCJobStatsOwnerOnly(t *testing.T) {
	_, conn := newTestServer(t)
	stats, err := pb.NewJobServiceClient(conn).GetJobStats(context.Background(), &pb.GetJobStatsRequest{})
	if err != nil {
		t.Fatalf("owner: %v", err)
	}
	if stats.GetThresholds().GetMaxPending() != service.MaxPending || stats.GetQueue().GetMaxPending() != service.MaxPending ||
		stats.GetThresholds().GetPrincipalPerMin() != service.PerScopePerMinute || stats.GetJobs() == nil {
		t.Errorf("owner stats %+v", stats)
	}
	if stats.GetLive() || stats.GetWindow_1H() != nil || stats.GetQueue().Overloaded != nil {
		t.Errorf("no running server's sources: stats are live: %+v", stats)
	}
}
