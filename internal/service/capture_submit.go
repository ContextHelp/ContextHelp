package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/pkg/taxonomy"
)

// Wire types of the capture routes (ADR-093 §3). Each holds exactly the
// fields its body accepts; any other field is ignored when decoded (the
// element body is decoded strictly instead: DecodeCaptureElementWire), so a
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
	// NoReplay is AnalyzeRequest.NoReplay: set on a client's automatic
	// resend.
	NoReplay  bool   `json:"no_replay,omitempty"`
	AttachTo  string `json:"attach_to,omitempty"`
	SittingID string `json:"sitting_id,omitempty"`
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

// CaptureElementWire is the body of POST /api/v1/capture/element: one
// or more elements of the page, in the order given, captured as one
// object linked as a selection is. The object's content is the
// elements' contents joined by a blank line; their selectors and
// headings are kept as its metadata elements (not on an encrypted
// capture).
type CaptureElementWire struct {
	URL      string           `json:"url"`
	Title    string           `json:"title"`
	Elements []CaptureElement `json:"elements"`
	CaptureKeepWire
	CaptureSubmissionWire
}

// CaptureElement is one element of an element capture: the CSS selector
// that names it, its text, and optionally the nearest heading above it.
type CaptureElement struct {
	Selector string `json:"selector"`
	Content  string `json:"content"`
	Heading  string `json:"heading,omitempty"`
}

// Element capture limits. Each element's content is bounded on every
// instance, private ones included: a domain limit, not a transport cap.
const (
	MaxCaptureElements      = 50
	MaxCaptureElementBytes  = 512 << 10 // one element's content, UTF-8 bytes
	MaxCaptureElementsBytes = 512 << 10 // all elements' contents together, separators not counted
	MaxCaptureSelectorBytes = 4 << 10
	MaxCaptureHeadingRunes  = 1024
	// captureElementSeparator joins the elements' contents, so a
	// one-element capture's content is that element's content exactly.
	captureElementSeparator = "\n\n"
)

// MaxCaptureElementBodyBytes caps the bytes read of one element capture
// body, on every instance: the most MaxCaptureElements elements can
// carry within the per-element limits (content, selector, a heading of
// 4-byte runes) plus 64 KiB for keys, quoting and the other fields.
const MaxCaptureElementBodyBytes = MaxCaptureElements*(MaxCaptureElementBytes+MaxCaptureSelectorBytes+4*MaxCaptureHeadingRunes) + 64<<10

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
	ErrCaptureMissingElements  = errors.New("elements is required")
	ErrCaptureMissingSelector  = errors.New("selector is required")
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
	JobID string `json:"job_id"`
	// Deduplicated and DuplicateAgeS: as AnalyzeResult's (200).
	Deduplicated  string `json:"deduplicated,omitempty"`
	DuplicateAgeS int    `json:"duplicate_age_s,omitempty"`
	// Status and Rerun: as AnalyzeResult's (200, a no_replay resend of a
	// failed job).
	Status string `json:"status,omitempty"`
	Rerun  *bool  `json:"replayed,omitempty"`
	// Resubmit and Updated: as AnalyzeResult's (200, the capture merged
	// into the earlier one: JobID is that capture's job).
	Resubmit    string   `json:"resubmit,omitempty"`
	Updated     []string `json:"updated,omitempty"`
	FeedbackErr error    `json:"-"`
}

// CaptureItemResult is an item capture's answer: a new item's job and
// its list (202 {"job_id", "list_id"}), or the item already stored and
// its list (200 {"list_id", "object_id"}). ListID is omitted as
// ItemResult says.
type CaptureItemResult struct {
	JobID    string `json:"job_id,omitempty"`
	ListID   string `json:"list_id,omitempty"`
	ObjectID string `json:"object_id,omitempty"`
	// Deduplicated and DuplicateAgeS: as AnalyzeResult's (200).
	Deduplicated  string `json:"deduplicated,omitempty"`
	DuplicateAgeS int    `json:"duplicate_age_s,omitempty"`
	// Status and Rerun: as AnalyzeResult's (200).
	Status string `json:"status,omitempty"`
	Rerun  *bool  `json:"replayed,omitempty"`
	// Resubmit and Updated: as AnalyzeResult's (200, the item merged into
	// the earlier capture: JobID is that capture's job).
	Resubmit    string   `json:"resubmit,omitempty"`
	Updated     []string `json:"updated,omitempty"`
	FeedbackErr error    `json:"-"`
}

// Accepted reports that a job was enqueued (202), not an item already
// stored, an identical item answered, a resubmit merged or a failed job
// kept (200).
func (r CaptureItemResult) Accepted() bool {
	return r.JobID != "" && r.Deduplicated == "" && r.Status == "" && r.Resubmit == ""
}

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
	req.NoReplay = c.NoReplay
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
	if err := w.Validate(); err != nil {
		return AnalyzeRequest{}, err
	}
	contents := make([]string, len(w.Elements))
	var refs storage.ElementRefs
	if !w.encrypting() {
		refs = make(storage.ElementRefs, len(w.Elements))
	}
	for i, e := range w.Elements {
		contents[i] = e.Content
		if refs != nil {
			refs[i] = storage.ElementRef{Selector: strings.TrimSpace(e.Selector), Heading: e.Heading}
		}
	}
	req := fragment(w.URL, w.Title, strings.Join(contents, captureElementSeparator), storage.QuoteAnchor{}, w.CaptureKeepWire, w.CaptureSubmissionWire)
	req.Elements = refs
	return req, nil
}

// encrypting reports a capture that asks for encryption: it keeps no
// selectors or headings.
func (k CaptureKeepWire) encrypting() bool {
	return k.Encrypt || strings.TrimSpace(k.EncryptScope) != ""
}

// Validate checks an element capture body as the server does, before
// anything is looked up: elements present (ErrCaptureMissingElements)
// and at most MaxCaptureElements, their contents together at most
// MaxCaptureElementsBytes; each selector present
// (ErrCaptureMissingSelector), each content non-blank
// (ErrCaptureMissingContent); everything else ErrInvalidSubmission:
// sizes, valid UTF-8, refused characters, a selector repeated, a heading
// on an encrypted capture or on one whose auth_state is set and not
// "unknown", a heading of spaces only. Selectors are compared without the
// spaces around them (and kept so). Messages name the element's index and
// the limit, never the value; the error is an ElementRefusal. ctxt runs
// it before sending.
func (w CaptureElementWire) Validate() error {
	if len(w.Elements) == 0 {
		return refuseElement(-1, "elements", ErrCaptureMissingElements, "elements is required")
	}
	if n := len(w.Elements); n > MaxCaptureElements {
		return invalidElements(-1, "elements", "elements: %d items, the limit is %d", n, MaxCaptureElements)
	}
	seen := make(map[string]int, len(w.Elements))
	total := 0
	for i, e := range w.Elements {
		if err := validateCaptureElement(i, e); err != nil {
			return err
		}
		total += len(e.Content)
		sel := strings.TrimSpace(e.Selector)
		if j, dup := seen[sel]; dup {
			return invalidElements(i, "selector", "elements[%d].selector repeats elements[%d]", i, j)
		}
		seen[sel] = i
		if e.Heading != "" {
			if err := headingGate(i, w.Encrypt, w.EncryptScope, w.AuthState); err != nil {
				return err
			}
		}
	}
	if total > MaxCaptureElementsBytes {
		return invalidElements(-1, "elements", "elements total %d bytes, the limit is %d", total, MaxCaptureElementsBytes)
	}
	return nil
}

// ElementRefusal is a refused element capture body: the message, the
// index of the element refused (-1 when the refusal is of the list as a
// whole) and its field ("selector", "content", "heading", or "elements"
// for the list), so a client can point at the element without parsing
// the message. It wraps the refusal's sentinel (ErrInvalidSubmission, or
// a missing field's ErrCaptureMissing*).
type ElementRefusal struct {
	Index int
	Field string
	msg   string
	is    error
}

func (e ElementRefusal) Error() string { return e.msg }
func (e ElementRefusal) Unwrap() error { return e.is }

func refuseElement(i int, field string, is error, format string, args ...any) error {
	return ElementRefusal{Index: i, Field: field, msg: fmt.Sprintf(format, args...), is: is}
}

func invalidElements(i int, field, format string, args ...any) error {
	return refuseElement(i, field, ErrInvalidSubmission, format, args...)
}

// validateCaptureElement checks element i alone.
func validateCaptureElement(i int, e CaptureElement) error {
	switch {
	case strings.TrimSpace(e.Selector) == "":
		return refuseElement(i, "selector", ErrCaptureMissingSelector, "elements[%d].selector is required", i)
	case !utf8.ValidString(e.Selector):
		return invalidElements(i, "selector", "elements[%d].selector is not valid UTF-8", i)
	case len(e.Selector) > MaxCaptureSelectorBytes:
		return invalidElements(i, "selector", "elements[%d].selector is %d bytes, the limit is %d", i, len(e.Selector), MaxCaptureSelectorBytes)
	case strings.IndexFunc(e.Selector, refusedElementRune) >= 0:
		return invalidElements(i, "selector", "elements[%d].selector has a control character", i)
	}
	switch {
	case !utf8.ValidString(e.Content):
		return invalidElements(i, "content", "elements[%d].content is not valid UTF-8", i)
	case strings.TrimSpace(e.Content) == "":
		return refuseElement(i, "content", ErrCaptureMissingContent, "elements[%d].content is required", i)
	case len(e.Content) > MaxCaptureElementBytes:
		return invalidElements(i, "content", "elements[%d].content is %d bytes, the limit is %d", i, len(e.Content), MaxCaptureElementBytes)
	}
	if e.Heading == "" {
		return nil
	}
	switch {
	case !utf8.ValidString(e.Heading):
		return invalidElements(i, "heading", "elements[%d].heading is not valid UTF-8", i)
	case strings.TrimSpace(e.Heading) == "":
		return invalidElements(i, "heading", "elements[%d].heading is blank", i)
	case utf8.RuneCountInString(e.Heading) > MaxCaptureHeadingRunes:
		return invalidElements(i, "heading", "elements[%d].heading is %d characters, the limit is %d", i, utf8.RuneCountInString(e.Heading), MaxCaptureHeadingRunes)
	case strings.IndexFunc(e.Heading, refusedElementRune) >= 0:
		return invalidElements(i, "heading", "elements[%d].heading has a control character", i)
	case strings.IndexFunc(e.Heading, invisibleHeadingRune) >= 0:
		return invalidElements(i, "heading", "elements[%d].heading has an invisible character", i)
	}
	return nil
}

// headingGate refuses element i's heading on an encrypted capture and on
// a capture from a logged-in page (auth_state set and not "unknown").
func headingGate(i int, encrypt bool, encryptScope, authState string) error {
	if encrypt || strings.TrimSpace(encryptScope) != "" {
		return invalidElements(i, "heading", "elements[%d].heading is refused on an encrypted capture: it would quote the page in clear", i)
	}
	if a := strings.TrimSpace(authState); a != "" && a != "unknown" {
		return invalidElements(i, "heading", "elements[%d].heading is refused on a capture with auth_state: it would quote a logged-in page", i)
	}
	return nil
}

// refusedElementRune is a character neither a selector nor a heading may
// hold: C0 controls (NUL, tab and newline included), DEL and C1, the
// bidi controls, and the line and paragraph separators.
func refusedElementRune(r rune) bool {
	switch {
	case r <= 0x1F, r >= 0x7F && r <= 0x9F:
		return true
	case r == 0x061C, r == 0x200E, r == 0x200F, r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
		return true
	case r == 0x2028, r == 0x2029:
		return true
	}
	return false
}

// invisibleHeadingRune is a zero-width or invisible format character a
// heading may not hold, so two headings that look the same are the same
// and no text is hidden in one. A selector may hold them: the page's
// markup decides what it needs.
func invisibleHeadingRune(r rune) bool {
	return r >= 0x200B && r <= 0x200D || r == 0xFEFF || r == 0x00AD
}

// SubmitCapture enqueues a page, selection or element capture. The body
// is checked first (a missing field: its ErrCaptureMissing*; a bad
// anchor or element: ErrInvalidSubmission), then its suggestions feedback
// (CheckSuggestionsFeedback: invalid or not the owner's), all before
// anything is enqueued. A replayed idempotency key answers the first
// job. The feedback is recorded once the capture is accepted, not again
// on a replay; a failed record keeps the capture (CaptureResult
// FeedbackErr).
func (s *Service) SubmitCapture(ctx context.Context, w CaptureWire) (CaptureResult, error) {
	t, err := s.admitLookup(ctx, pathCapture)
	if err != nil {
		return CaptureResult{}, err
	}
	req, err := w.analyzeRequest()
	if err != nil {
		return CaptureResult{}, err
	}
	s.noteCapture(ctx, req.Profile, req.Source)
	req.dedupKey = captureDedupKey(w)
	req.resubmitKey = captureResubmitKey(w)
	fb := w.submission().SuggestionsFeedback
	if err := CheckSuggestionsFeedback(ctx, fb); err != nil {
		return CaptureResult{}, err
	}
	res, err := s.analyzeAdmitted(ctx, t, req)
	if err != nil {
		return CaptureResult{}, err
	}
	out := CaptureResult{JobID: res.ID(), Deduplicated: res.Deduplicated, DuplicateAgeS: res.DuplicateAgeS,
		Status: res.Status, Rerun: res.Rerun, Resubmit: res.Resubmit, Updated: res.Updated}
	if !res.Replayed && res.Deduplicated == "" {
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
	t, err := s.admitLookup(ctx, pathCapture)
	if err != nil {
		return CaptureItemResult{}, err
	}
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
	s.noteCapture(ctx, req.Profile, req.Source)
	req.dedupKey = captureDedupKey(w)
	req.resubmitKey = captureResubmitKey(w)
	res, err := s.captureItem(ctx, t, req, ItemCapture{Source: w.Source, Fields: w.Fields, List: *w.List})
	if err != nil {
		return CaptureItemResult{}, err
	}
	out := CaptureItemResult{ListID: res.ListID, Deduplicated: res.Deduplicated, DuplicateAgeS: res.DuplicateAgeS,
		Status: res.Status, Rerun: res.Rerun, Resubmit: res.Resubmit, Updated: res.Updated}
	if res.JobID == "" {
		out.ObjectID = res.ObjectID
	} else {
		out.JobID = res.JobID
	}
	if !res.Replayed && !res.Existing && res.Deduplicated == "" {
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
