package grpc

import (
	"context"
	"encoding/json"
	"time"

	"hop.top/kit/go/runtime/bus"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/ideacrafterslabs/ctxt/internal/events"
	pb "github.com/ideacrafterslabs/ctxt/internal/server/grpc/pb"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

type jobHandler struct {
	pb.UnimplementedJobServiceServer
	svc *service.Service
}

func newJobHandler(svc *service.Service) *jobHandler {
	return &jobHandler{svc: svc}
}

func (h *jobHandler) GetJob(ctx context.Context, req *pb.GetJobRequest) (*pb.Job, error) {
	if req.Id == "" {
		return nil, status.Error(codes.InvalidArgument, "id is required")
	}

	j, err := h.svc.GetJob(ctx, req.Id)
	if err != nil {
		return nil, toStatus(ctx, "job", err)
	}
	if j == nil {
		return nil, notFound("job")
	}

	return jobToProto(j), nil
}

func (h *jobHandler) ListJobs(ctx context.Context, req *pb.ListJobsRequest) (*pb.ListJobsResponse, error) {
	filter := storage.JobFilter{
		Status: storage.JobStatus(req.Status),
		Limit:  int(req.Limit),
		Offset: int(req.Offset),
	}
	if filter.Limit <= 0 {
		filter.Limit = 50
	}

	jobs, total, err := h.svc.ListJobs(ctx, filter)
	if err != nil {
		return nil, toStatus(ctx, "jobs", err)
	}

	out := make([]*pb.Job, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, jobToProto(j))
	}

	return &pb.ListJobsResponse{Jobs: out, Total: clampInt32(total)}, nil
}

// WatchJob streams job status updates until the job reaches a terminal state
// or the client disconnects. Uses the event bus for real-time updates plus
// an initial poll to avoid missing state that occurred before subscription.
func (h *jobHandler) WatchJob(req *pb.WatchJobRequest, stream pb.JobService_WatchJobServer) error {
	if req.Id == "" {
		return status.Error(codes.InvalidArgument, "id is required")
	}

	ctx := stream.Context()

	// Send current state immediately.
	j, err := h.svc.GetJob(ctx, req.Id)
	if err != nil {
		return toStatus(ctx, "job", err)
	}
	if j == nil {
		return notFound("job")
	}

	if err := stream.Send(jobToStatusUpdate(j)); err != nil {
		return err
	}

	// Already terminal — nothing more to stream.
	if isTerminal(string(j.Status)) {
		return nil
	}

	// Subscribe to job events on the bus.
	updates := make(chan *pb.JobStatusUpdate, 16)

	// Both subscriptions end with the stream: a subscriber left on the
	// bus after the client goes away is a leak.
	unsubDone := h.svc.Bus.Subscribe(string(events.TopicJobCompleted), func(_ context.Context, e bus.Event) error {
		return forwardIfMatch(req.Id, e, updates)
	})
	defer unsubDone()
	unsubFailed := h.svc.Bus.Subscribe(string(events.TopicJobFailed), func(_ context.Context, e bus.Event) error {
		return forwardIfMatch(req.Id, e, updates)
	})
	defer unsubFailed()

	// Poll every 2 s as fallback (bus is best-effort / async).
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case upd := <-updates:
			if err := stream.Send(upd); err != nil {
				return err
			}
			if isTerminal(upd.Status) {
				return nil
			}
		case <-ticker.C:
			j, err := h.svc.GetJob(ctx, req.Id)
			if err != nil {
				return toStatus(ctx, "job", err)
			}
			if j == nil {
				return nil
			}
			if err := stream.Send(jobToStatusUpdate(j)); err != nil {
				return err
			}
			if isTerminal(string(j.Status)) {
				return nil
			}
		}
	}
}

// ─── helpers ─────────────────────────────────────────────────────────────────

func jobToProto(j *storage.Job) *pb.Job {
	p := &pb.Job{
		Id:         j.ID,
		Type:       j.Type,
		Status:     string(j.Status),
		Payload:    j.Payload,
		Pipeline:   j.Pipeline,
		Source:     j.Source,
		ResultId:   j.ResultID,
		Error:      j.Error,
		RetryCount: int32(j.RetryCount), // #nosec G115 -- retry counts are small bounded ints
		MaxRetries: int32(j.MaxRetries), // #nosec G115 -- retry counts are small bounded ints
		CreatedAt:  timestamppb.New(j.CreatedAt),
		UpdatedAt:  timestamppb.New(j.UpdatedAt),
	}
	if j.StartedAt != nil {
		p.StartedAt = timestamppb.New(*j.StartedAt)
	}
	if j.CompletedAt != nil {
		p.CompletedAt = timestamppb.New(*j.CompletedAt)
	}
	return p
}

func jobToStatusUpdate(j *storage.Job) *pb.JobStatusUpdate {
	u := &pb.JobStatusUpdate{
		JobId:     j.ID,
		Status:    string(j.Status),
		Error:     j.Error,
		ResultId:  j.ResultID,
		UpdatedAt: timestamppb.New(j.UpdatedAt),
	}
	return u
}

func isTerminal(status string) bool {
	return status == string(storage.JobCompleted) || status == string(storage.JobFailed)
}

// jobEventPayload is the part of events.JobCompletedPayload and
// events.JobFailedPayload that WatchJob reads.
type jobEventPayload struct {
	ID       string `json:"job_id"`
	ResultID string `json:"result_id,omitempty"`
	Error    string `json:"error,omitempty"`
}

func forwardIfMatch(jobID string, e bus.Event, ch chan<- *pb.JobStatusUpdate) error {
	// An event whose payload is not a jobEventPayload cannot belong to the
	// job we are streaming, so it is skipped exactly like a non-matching ID.
	// A sync handler's error vetoes the publish on kit's bus, so a stream
	// handler never returns one: it would fail the publisher for a
	// listener's problem.
	raw, err := events.PayloadJSON(e)
	if err != nil {
		return nil //nolint:nilerr // undecodable payload cannot match jobID; a handler error would veto the publish
	}
	var p jobEventPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil //nolint:nilerr // undecodable payload cannot match jobID; a handler error would veto the publish
	}
	if p.ID != jobID {
		return nil
	}
	upd := &pb.JobStatusUpdate{
		JobId:     jobID,
		Status:    eventTypeToStatus(string(e.Topic)),
		Error:     p.Error,
		ResultId:  p.ResultID,
		UpdatedAt: timestamppb.New(time.Now()),
	}
	select {
	case ch <- upd:
	default:
	}
	return nil
}

func eventTypeToStatus(eventType string) string {
	switch eventType {
	case string(events.TopicJobCompleted):
		return string(storage.JobCompleted)
	case string(events.TopicJobFailed):
		return string(storage.JobFailed)
	default:
		return string(storage.JobRunning)
	}
}

// GetJobStats reports the job queue and admission; the owner alone is
// answered (PermissionDenied otherwise).
func (h *jobHandler) GetJobStats(ctx context.Context, _ *pb.GetJobStatsRequest) (*pb.JobStats, error) {
	s, err := h.svc.JobStats(ctx)
	if err != nil {
		return nil, toStatus(ctx, "job stats", err)
	}
	return jobStatsToProto(s), nil
}

func jobStatsToProto(s service.JobStats) *pb.JobStats {
	q := s.Queue
	t := s.Thresholds
	out := &pb.JobStats{
		Live: s.Live,
		Jobs: &pb.JobStatsCounts{
			Total: int64(s.Jobs.Total), Pending: int64(s.Jobs.Pending), Running: int64(s.Jobs.Running),
			Completed: int64(s.Jobs.Completed), Failed: int64(s.Jobs.Failed), Replays: int64(s.Jobs.Replays),
		},
		Queue: &pb.JobStatsQueue{
			Pending: int64(q.Pending), MaxPending: int64(q.MaxPending), RetriesWaiting: int64(q.RetriesWaiting),
			Overloaded: q.Overloaded, DeferredAtStart: q.DeferredAtStart, DegradedRuns: q.DegradedRuns,
		},
		Thresholds: &pb.JobStatsThresholds{
			DedupWindowS: int64(t.DedupWindowS), LookupsPerMin: int64(t.LookupsPerMin),
			PrincipalPerMin: int64(t.PrincipalPerMin), InstancePerMin: int64(t.InstancePerMin),
			PrincipalMaxPending: int64(t.PrincipalMaxPending), MaxPending: int64(t.MaxPending),
			RecoverPending: int64(t.RecoverPending), PendingRetryAfterS: int64(t.PendingRetryAfterS),
		},
	}
	for _, p := range s.Providers {
		pp := &pb.JobStatsProvider{Name: p.Name, State: p.State, Trips: p.Trips}
		if p.OpenUntil != nil {
			pp.OpenUntil = timestamppb.New(*p.OpenUntil)
		}
		if p.LastTripAt != nil {
			pp.LastTripAt = timestamppb.New(*p.LastTripAt)
		}
		out.Providers = append(out.Providers, pp)
	}
	if w := s.Window1h; w != nil {
		out.Window_1H = &pb.JobStatsWindow{
			Submitted: w.Submitted, DedupHits: w.DedupHits, LookupLimited: w.LookupLimited,
			RateLimited: w.RateLimited, PrincipalPendingRefused: w.PrincipalPendingRefused,
			Overloaded: w.Overloaded, Replays: w.Replays, ReplaysDeferred: w.ReplaysDeferred,
			DegradedRuns: w.DegradedRuns, DedupUpdated: w.DedupUpdated, AmendmentsDropped: w.AmendmentsDropped,
		}
	}
	for _, p := range s.TopPrin1h {
		out.TopPrincipals_1H = append(out.TopPrincipals_1H, &pb.JobStatsPrincipal{Principal: p.Principal, Submitted: int64(p.Submitted)})
	}
	for _, h := range s.TopHost10m {
		out.TopHosts_10M = append(out.TopHosts_10M, &pb.JobStatsHost{Host: h.Host, Captures: int64(h.Captures)})
	}
	return out
}
