package service

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/safefetch"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/pkg/taxonomy"
)

// Capture preview errors. Match them with errors.Is.
var (
	// ErrInvalidURL marks a preview URL that is not an absolute http or
	// https URL with a host.
	ErrInvalidURL = errors.New("url must be an absolute http or https URL")
	// ErrPipelineNotPreviewable marks a preview of a pipeline with no
	// preview-safe fetch step before its first step a preview may not run
	// (see pipeline.FetchStage): a browser fetch, a model call, an
	// installed step, or a pipeline that fetches nothing.
	ErrPipelineNotPreviewable = errors.New("pipeline has no previewable fetch step")
	// ErrFetchBlocked marks a preview whose fetch the fetch policy
	// refused (a private-network address or a non-http redirect).
	ErrFetchBlocked = errors.New("fetch refused by the fetch policy")
	// ErrFetchTooLarge marks a preview whose fetched body exceeds
	// fetch.max_response_bytes.
	ErrFetchTooLarge = errors.New("fetched body exceeds fetch.max_response_bytes")
	// ErrFetchFailed marks a preview whose fetch or extraction failed.
	ErrFetchFailed = errors.New("fetch failed")
)

// CapturePreview is what a URL capture would fetch and keep: the
// pipeline routing picks, the step that fetches, the extracted result
// and its size.
type CapturePreview struct {
	Pipeline string `json:"pipeline"`
	// Strategy is the step that fetches the source, e.g. url_fetcher or
	// github_repo_fetcher.
	Strategy string         `json:"strategy"`
	Fetched  CaptureFetched `json:"fetched"`
	// WordEstimate counts the words of the extracted content; 0 when it
	// is binary.
	WordEstimate int `json:"word_estimate"`
}

// CaptureFetched describes the extracted result a capture would keep.
type CaptureFetched struct {
	// Source is the object's source after extraction: the URL as posted,
	// or the canonical URL a step settled on.
	Source      string `json:"source"`
	Title       string `json:"title,omitempty"`
	Type        string `json:"type,omitempty"`
	Subtype     string `json:"subtype,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	// Steps are the steps the preview ran: the leading preview-safe
	// steps (pipeline.FetchStage).
	Steps []string `json:"steps"`
	// Metadata is the metadata those steps produced.
	Metadata map[string]any `json:"metadata,omitempty"`
}

// PreviewCapture dry-runs a server-fetched capture of w.URL (required:
// ErrCaptureMissingURL): it routes the URL as a capture without content
// would be routed (w.Pipeline, when set, overrides routing), then runs that pipeline's fetch stage
// (pipeline.FetchStage): only steps marked preview-safe, whose fetches go
// through the fetch guard and size cap (fetch.*) as on a capture.
// Nothing is stored: no job, no object, no model call, no embedding. The
// user has not chosen to keep the page yet, so the steps run under
// safefetch.WithHostOnlyLogs: logs and errors name the host only.
func (s *Service) PreviewCapture(ctx context.Context, w CapturePreviewWire) (CapturePreview, error) {
	if w.URL == "" {
		return CapturePreview{}, ErrCaptureMissingURL
	}
	rawURL, pipelineName := strings.TrimSpace(w.URL), w.Pipeline
	if u, err := url.Parse(rawURL); err != nil || (u.Scheme != schemeHTTP && u.Scheme != schemeHTTPS) || u.Host == "" {
		return CapturePreview{}, fmt.Errorf("preview: %w", ErrInvalidURL)
	}
	name, err := s.resolveAnalyzePipeline(ctx, AnalyzeRequest{
		Content: rawURL, Type: taxonomy.TypeURL, Pipeline: pipelineName, Source: rawURL,
	}, rawURL)
	if err != nil {
		return CapturePreview{}, fmt.Errorf("preview: %w", err)
	}
	pipe, err := s.Pipes.Get(name)
	if err != nil {
		return CapturePreview{}, fmt.Errorf("preview: %w: pipeline=%q", ErrPipelineNotFound, name)
	}
	stage, fetchStep := pipeline.FetchStage(pipe)
	if stage == nil {
		return CapturePreview{}, fmt.Errorf("preview: %w: pipeline=%q", ErrPipelineNotPreviewable, name)
	}

	draft := &storage.KnowledgeObject{
		ID:         uuid.New().String(),
		Type:       taxonomy.TypeURL,
		RawContent: rawURL,
		Pipeline:   name,
		Source:     rawURL,
		CreatedAt:  time.Now(),
	}
	draft, err = pipeline.RunSteps(safefetch.WithHostOnlyLogs(ctx), stage, draft)
	if err != nil {
		if safefetch.IsBlocked(err) {
			return CapturePreview{}, fmt.Errorf("preview: %w: %w", ErrFetchBlocked, err)
		}
		if errors.Is(err, safefetch.ErrTooLarge) {
			return CapturePreview{}, fmt.Errorf("preview: %w: %w", ErrFetchTooLarge, err)
		}
		return CapturePreview{}, fmt.Errorf("preview: %w: %w", ErrFetchFailed, err)
	}
	return capturePreviewOf(name, fetchStep, stage, draft), nil
}

func capturePreviewOf(name, fetchStep string, stage *pipeline.Pipeline, draft *storage.KnowledgeObject) CapturePreview {
	steps := make([]string, len(stage.Steps))
	for i, st := range stage.Steps {
		steps[i] = st.Name()
	}
	title, _ := draft.Metadata["title"].(string)
	words := 0
	if !pipeline.HoldsBinary(draft) {
		words = len(strings.Fields(pipeline.ContentBytes(draft)))
	}
	return CapturePreview{
		Pipeline: name,
		Strategy: fetchStep,
		Fetched: CaptureFetched{
			Source:      draft.Source,
			Title:       strings.TrimSpace(title),
			Type:        draft.Type,
			Subtype:     draft.Subtype,
			ContentType: draft.ContentType,
			Steps:       steps,
			Metadata:    draft.Metadata,
		},
		WordEstimate: words,
	}
}
