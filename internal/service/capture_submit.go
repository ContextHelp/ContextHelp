package service

import (
	"context"
	"errors"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/pkg/taxonomy"
)

// Wire types of the capture routes (ADR-093 §3). Each holds exactly the
// fields its body accepts; any other field is ignored when decoded, so a
// field the server sets (AnalyzeRequest.SuppliedContent, PageSource,
// Anchor, listOf, and the analyze-only fields) is never taken from a
// body: SubmitCapture and CaptureItem set them from the kind. The same
// types are what ctxt sends.

// CaptureSubmissionWire is the optional submission every capture body
// shares; each field maps onto the AnalyzeRequest field of the same name.
type CaptureSubmissionWire struct {
	Hints []string `json:"hints,omitempty"`
	// Mentions are @namespace.slug or ctxt://entity/... strings, taken as
	// the inbox takes them (mentions.ParseSlice: an empty or unparseable
	// one is dropped, an entity not yet recorded becomes a thin one).
	Mentions       []string `json:"mentions,omitempty"`
	Note           string   `json:"note,omitempty"`
	Profile        string   `json:"profile,omitempty"`
	SourceKey      string   `json:"source_key,omitempty"`
	IdempotencyKey string   `json:"idempotency_key,omitempty"`
	AttachTo       string   `json:"attach_to,omitempty"`
	SittingID      string   `json:"sitting_id,omitempty"`
	// SuggestionsFeedback is the accept/dismiss decisions on suggested
	// tags and mentions made while drafting this capture; recorded only
	// once the capture is accepted.
	SuggestionsFeedback []SuggestionFeedback `json:"suggestions_feedback,omitempty"`
	Stance              string               `json:"stance,omitempty"`
}

// CaptureKeepWire is how a page, selection, element or item capture is
// routed and kept: the pipeline, the opaque auth state, expiry and
// encryption. Each reaches AnalyzeRequest unchanged.
type CaptureKeepWire struct {
	Pipeline     string     `json:"pipeline,omitempty"`
	AuthState    string     `json:"auth_state,omitempty"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
	ExpiryScope  string     `json:"expiry_scope,omitempty"`
	Encrypt      bool       `json:"encrypt,omitempty"`
	EncryptScope string     `json:"encrypt_scope,omitempty"`
}

// CapturePageWire is the body of POST /api/v1/capture/page. With
// content, the page text is ingested as supplied text under the URL;
// without, the server fetches the URL.
type CapturePageWire struct {
	URL     string `json:"url"`
	Title   string `json:"title"`
	Content string `json:"content"`
	CaptureKeepWire
	CaptureSubmissionWire
}

// CaptureSelectionWire is the body of POST /api/v1/capture/selection.
// Anchor is the selection's text-quote anchor, kept for repainting the
// highlight on revisit; sent, it must hold an anchor ({} is refused).
type CaptureSelectionWire struct {
	URL       string               `json:"url"`
	Title     string               `json:"title"`
	Selection string               `json:"selection"`
	Anchor    *storage.QuoteAnchor `json:"anchor,omitempty"`
	CaptureKeepWire
	CaptureSubmissionWire
}

// CaptureElementWire is the body of POST /api/v1/capture/element: the
// text content of one element of the page, linked as a selection is.
type CaptureElementWire struct {
	URL      string `json:"url"`
	Title    string `json:"title"`
	Selector string `json:"selector"`
	Content  string `json:"content"`
	CaptureKeepWire
	CaptureSubmissionWire
}

// CaptureItemWire is the body of POST /api/v1/capture/item: one item of
// a list or grid. Source is the item's normalized link; without one the
// item is keyed on the list URL and its content (ItemSource). source_key
// and attach_to are refused: an item's key is its source and it is
// linked to its list.
type CaptureItemWire struct {
	Content string     `json:"content"`
	Fields  ItemFields `json:"fields"`
	Source  string     `json:"source,omitempty"`
	List    *ItemList  `json:"list"`
	CaptureKeepWire
	CaptureSubmissionWire
}

// CapturePreviewWire is the body of POST /api/v1/capture/preview: a URL
// only. Content is never accepted; the route refuses unknown fields.
type CapturePreviewWire struct {
	URL      string `json:"url"`
	Pipeline string `json:"pipeline,omitempty"`
}

// Capture refusals, before anything is looked up or enqueued. Their text
// is the answer's message.
var (
	ErrCaptureMissingURL       = errors.New("url is required")
	ErrCaptureMissingSelection = errors.New("selection is required")
	ErrCaptureMissingContent   = errors.New("content is required")
	ErrCaptureMissingList      = errors.New("list.url is required")
)

// captureRefusal is a refused capture body whose text is msg and which
// matches is (ErrInvalidSubmission).
type captureRefusal struct {
	msg string
	is  error
}

func (e captureRefusal) Error() string { return e.msg }
func (e captureRefusal) Unwrap() error { return e.is }

// CaptureWire is a page, selection or element capture body.
type CaptureWire interface {
	// analyzeRequest checks the body and is the request it submits.
	analyzeRequest() (AnalyzeRequest, error)
	submission() CaptureSubmissionWire
}

// CaptureResult is a capture's answer: its job (202 {"job_id"}).
// FeedbackErr is a suggestions-feedback record that failed after the
// capture was accepted: the capture stands, the feedback is dropped,
// and the transport logs the failure's kind.
type CaptureResult struct {
	JobID       string `json:"job_id"`
	FeedbackErr error  `json:"-"`
}

// CaptureItemResult is an item capture's answer: a new item's job and
// its list (202 {"job_id", "list_id"}), or the item already stored and
// its list (200 {"list_id", "object_id"}). ListID is omitted as
// ItemResult says.
type CaptureItemResult struct {
	JobID       string `json:"job_id,omitempty"`
	ListID      string `json:"list_id,omitempty"`
	ObjectID    string `json:"object_id,omitempty"`
	FeedbackErr error  `json:"-"`
}

// Accepted reports that a job was enqueued (202), not an item already
// stored (200).
func (r CaptureItemResult) Accepted() bool { return r.JobID != "" }

// RecentCapturesResult is GET /api/v1/capture/recent's answer.
type RecentCapturesResult struct {
	Items []*storage.Job `json:"items"`
	Total int            `json:"total"`
}

// recentCapturesLimit is how many jobs RecentCaptures answers.
const recentCapturesLimit = 10

// keep fills req's routing and keeping fields from k.
func (k CaptureKeepWire) keep(req AnalyzeRequest) AnalyzeRequest {
	req.Pipeline = k.Pipeline
	req.AuthState = k.AuthState
	req.ExpiresAt = k.ExpiresAt
	req.ExpiryScope = k.ExpiryScope
	req.Encrypt = k.Encrypt
	req.EncryptScope = k.EncryptScope
	return req
}

// apply fills req's submission fields from c.
func (c CaptureSubmissionWire) apply(req AnalyzeRequest) AnalyzeRequest {
	req.Hints = c.Hints
	req.Mentions = c.Mentions
	req.Note = c.Note
	req.Profile = c.Profile
	req.SourceKey = c.SourceKey
	req.IdempotencyKey = c.IdempotencyKey
	req.AttachTo = c.AttachTo
	req.SittingID = c.SittingID
	req.Stance = c.Stance
	return req
}

// fragment is a selection or element taken from url: supplied text
// under url, part of the page object of url unless attached elsewhere.
func fragment(url, title, content string, anchor storage.QuoteAnchor, k CaptureKeepWire, c CaptureSubmissionWire) AnalyzeRequest {
	req := c.apply(k.keep(AnalyzeRequest{
		Anchor: anchor, Content: content, Type: "text", SuppliedContent: true, Source: url, SourceTitle: title,
	}))
	if c.AttachTo == "" {
		req.PageSource = url
	}
	return req
}

func (w CapturePageWire) submission() CaptureSubmissionWire { return w.CaptureSubmissionWire }

func (w CapturePageWire) analyzeRequest() (AnalyzeRequest, error) {
	if w.URL == "" {
		return AnalyzeRequest{}, ErrCaptureMissingURL
	}
	req := AnalyzeRequest{Content: w.Content, Type: "text", SuppliedContent: true, Source: w.URL, SourceTitle: w.Title}
	if w.Content == "" {
		req.Content, req.Type, req.SuppliedContent = w.URL, taxonomy.TypeURL, false
	}
	return w.apply(w.keep(req)), nil
}

func (w CaptureSelectionWire) submission() CaptureSubmissionWire { return w.CaptureSubmissionWire }

func (w CaptureSelectionWire) analyzeRequest() (AnalyzeRequest, error) {
	if w.Selection == "" {
		return AnalyzeRequest{}, ErrCaptureMissingSelection
	}
	var anchor storage.QuoteAnchor
	if w.Anchor != nil {
		if err := w.Anchor.Validate(); err != nil {
			return AnalyzeRequest{}, captureRefusal{msg: "anchor: " + err.Error(), is: ErrInvalidSubmission}
		}
		anchor = *w.Anchor
	}
	return fragment(w.URL, w.Title, w.Selection, anchor, w.CaptureKeepWire, w.CaptureSubmissionWire), nil
}

func (w CaptureElementWire) submission() CaptureSubmissionWire { return w.CaptureSubmissionWire }

func (w CaptureElementWire) analyzeRequest() (AnalyzeRequest, error) {
	if w.Content == "" {
		return AnalyzeRequest{}, ErrCaptureMissingContent
	}
	return fragment(w.URL, w.Title, w.Content, storage.QuoteAnchor{}, w.CaptureKeepWire, w.CaptureSubmissionWire), nil
}

// SubmitCapture enqueues a page, selection or element capture. The body
// is checked first (a missing field: its ErrCaptureMissing*; a bad
// anchor: ErrInvalidSubmission), then its suggestions feedback
// (CheckSuggestionsFeedback: invalid or not the owner's), all before
// anything is enqueued. A replayed idempotency key answers the first
// job. The feedback is recorded once the capture is accepted, not again
// on a replay; a failed record keeps the capture (CaptureResult
// FeedbackErr).
func (s *Service) SubmitCapture(ctx context.Context, w CaptureWire) (CaptureResult, error) {
	req, err := w.analyzeRequest()
	if err != nil {
		return CaptureResult{}, err
	}
	fb := w.submission().SuggestionsFeedback
	if err := CheckSuggestionsFeedback(ctx, fb); err != nil {
		return CaptureResult{}, err
	}
	res, err := s.AnalyzeSubmission(ctx, req)
	if err != nil {
		return CaptureResult{}, err
	}
	out := CaptureResult{JobID: res.ID()}
	if !res.Replayed {
		out.FeedbackErr = s.RecordSuggestionsFeedback(ctx, fb)
	}
	return out, nil
}

// CaptureItem captures one item of a list (captureItem). The body is
// checked first: content and list.url are required (ErrCaptureMissing*),
// source_key and attach_to are refused (ErrInvalidSubmission), then its
// suggestions feedback as SubmitCapture checks it. The item is sourced
// at its link, else at the list URL, and titled by its title field.
// Feedback is recorded unless the item replayed or was already stored.
func (s *Service) CaptureItem(ctx context.Context, w CaptureItemWire) (CaptureItemResult, error) {
	switch {
	case w.Content == "":
		return CaptureItemResult{}, ErrCaptureMissingContent
	case w.List == nil || w.List.URL == "":
		return CaptureItemResult{}, ErrCaptureMissingList
	case w.SourceKey != "":
		return CaptureItemResult{}, captureRefusal{msg: "source_key is not accepted on an item: send source", is: ErrInvalidSubmission}
	case w.AttachTo != "":
		return CaptureItemResult{}, captureRefusal{msg: "attach_to is not accepted on an item: it is linked to its list", is: ErrInvalidSubmission}
	}
	if err := CheckSuggestionsFeedback(ctx, w.SuggestionsFeedback); err != nil {
		return CaptureItemResult{}, err
	}
	source := w.Fields.Link
	if source == "" {
		source = w.List.URL
	}
	req := w.apply(w.keep(AnalyzeRequest{
		Content: w.Content, Type: "text", SuppliedContent: true, Source: source, SourceTitle: w.Fields.Title,
	}))
	res, err := s.captureItem(ctx, req, ItemCapture{Source: w.Source, Fields: w.Fields, List: *w.List})
	if err != nil {
		return CaptureItemResult{}, err
	}
	out := CaptureItemResult{ListID: res.ListID}
	if res.JobID == "" {
		out.ObjectID = res.ObjectID
	} else {
		out.JobID = res.JobID
	}
	if !res.Replayed && !res.Existing {
		out.FeedbackErr = s.RecordSuggestionsFeedback(ctx, w.SuggestionsFeedback)
	}
	return out, nil
}

// RecentCaptures is the last 10 URL-sourced jobs (source starting with
// "http"): page captures with or without content, selections and
// elements. Jobs are owner-only: a restricted caller's read is refused
// (storage.ErrRestrictedViewer).
func (s *Service) RecentCaptures(ctx context.Context) (RecentCapturesResult, error) {
	jobs, _, err := s.ListJobs(ctx, storage.JobFilter{SourcePrefix: "http", Limit: recentCapturesLimit})
	if err != nil {
		return RecentCapturesResult{}, err
	}
	if jobs == nil {
		jobs = []*storage.Job{}
	}
	return RecentCapturesResult{Items: jobs, Total: len(jobs)}, nil
}
