package grpc

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "github.com/ideacrafterslabs/ctxt/internal/server/grpc/pb"
	"github.com/ideacrafterslabs/ctxt/internal/service"
)

type analyzeHandler struct {
	pb.UnimplementedAnalyzeServiceServer
	svc *service.Service
}

func newAnalyzeHandler(svc *service.Service) *analyzeHandler {
	return &analyzeHandler{svc: svc}
}

func (h *analyzeHandler) Analyze(ctx context.Context, req *pb.AnalyzeRequest) (*pb.AnalyzeResponse, error) {
	if req.Content == "" {
		return nil, status.Error(codes.InvalidArgument, "content is required")
	}

	res, err := h.svc.SubmitAnalyze(ctx, service.AnalyzeRequest{
		Content:     req.Content,
		Type:        req.Type,
		Pipeline:    req.Pipeline,
		Source:      req.Source,
		SourceTitle: req.SourceTitle,
		Raw:         req.Raw,
	})
	if err != nil {
		return nil, toStatus(ctx, "analyze", err)
	}

	return &pb.AnalyzeResponse{
		JobId:         res.ID(),
		Deduplicated:  res.Deduplicated,
		DuplicateAgeS: int32(res.DuplicateAgeS), // #nosec G115 -- at most the dedup window in seconds
		Status:        res.Status,
		Resubmit:      res.Resubmit,
		Updated:       res.Updated,
	}, nil
}
