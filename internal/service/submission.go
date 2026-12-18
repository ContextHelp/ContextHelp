package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/contentenc"
	"github.com/ideacrafterslabs/ctxt/internal/mentions"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
)

// Size limits on what a capture carries beside its content. A transcript
// of a long video is a few hundred KB, so the note limit leaves room; the
// data is metadata, not a document.
const (
	MaxAnalyzeNoteBytes = 2 << 20   // 2 MiB
	MaxAnalyzeDataBytes = 256 << 10 // 256 KiB encoded
	// analyzeBodyHeadroom is what a request body may carry beside the
	// content: the note, the data and metadata objects, JSON framing.
	analyzeBodyHeadroom = MaxAnalyzeNoteBytes + MaxAnalyzeDataBytes + MaxAnalyzeMetadataBytes + 64<<10
	// MaxAnalyzeMetadataBytes bounds the client metadata, like the data.
	MaxAnalyzeMetadataBytes = MaxAnalyzeDataBytes
	// MaxAnalyzeAmbientIDBytes bounds ambient_source, fingerprint and
	// session_id: short identifiers, not payloads.
	MaxAnalyzeAmbientIDBytes = 512
	// MaxAnalyzeKeyBytes bounds idempotency_key and source_key, stored in
	// indexed columns: identifiers, like the ambient ids.
	MaxAnalyzeKeyBytes = MaxAnalyzeAmbientIDBytes
)

// ErrInvalidSubmission marks an analyze or enqueue request whose note or
// data is refused. Surfaces map it to a client error (HTTP 400).
var ErrInvalidSubmission = errors.New("invalid submission")

// ErrInvalidContentEncoding marks a request whose content_encoding is
// unknown or whose content does not decode under it. Surfaces map it to
// a client error (HTTP 400 INVALID_REQUEST).
var ErrInvalidContentEncoding = errors.New("invalid content encoding")

// decodeContent returns req with Content decoded under its
// ContentEncoding, and the encoding cleared so no later layer decodes it
// twice.
func decodeContent(req AnalyzeRequest) (AnalyzeRequest, error) {
	if req.ContentEncoding == "" {
		return req, nil
	}
	c, err := contentenc.Decode(req.Content, req.ContentEncoding)
	if err != nil {
		return req, fmt.Errorf("%w: %w", ErrInvalidContentEncoding, err)
	}
	req.Content, req.ContentEncoding = c, ""
	return req, nil
}

// validateSubmission checks the note, data, metadata and ambient id
// limits, and the hints by the tag rule (taglabel.Parse).
func validateSubmission(req AnalyzeRequest) error {
	if err := validateHints(req.Hints); err != nil {
		return err
	}
	if _, err := parseSubmissionStance(req.Stance); err != nil {
		return err
	}
	if err := validateAnchor(req); err != nil {
		return err
	}
	if err := validateElements(req); err != nil {
		return err
	}
	if _, err := req.llmTimeout(); err != nil {
		return err
	}
	if req.Raw && strings.TrimSpace(req.LLMTimeout) != "" {
		return fmt.Errorf("%w: llm_timeout does not apply with raw: a raw capture runs no model", ErrInvalidSubmission)
	}
	if err := validateNoteAndData(req); err != nil {
		return err
	}
	if err := validateSubmissionKeys(req); err != nil {
		return err
	}
	if len(req.Metadata) > 0 {
		b, err := json.Marshal(req.Metadata)
		if err != nil {
			return fmt.Errorf("%w: metadata is not JSON: %w", ErrInvalidSubmission, err)
		}
		if len(b) > MaxAnalyzeMetadataBytes {
			return fmt.Errorf("%w: metadata is %d bytes encoded, the limit is %d", ErrInvalidSubmission, len(b), MaxAnalyzeMetadataBytes)
		}
	}
	return nil
}

// validateNoteAndData checks the note's and the data's size, and that
// both are text.
func validateNoteAndData(req AnalyzeRequest) error {
	if len(req.Note) > MaxAnalyzeNoteBytes {
		return fmt.Errorf("%w: note is %d bytes, the limit is %d", ErrInvalidSubmission, len(req.Note), MaxAnalyzeNoteBytes)
	}
	// The note and data are stored as text and JSON: NUL or invalid UTF-8
	// in either is refused here, not by the store's driver error later.
	if f := pipeline.SubmissionNonTextField(req.Note, req.Data, nil, nil); f != "" {
		return fmt.Errorf("%w: %s must be text (valid UTF-8, no NUL)", ErrInvalidSubmission, f)
	}
	if len(req.Data) > 0 {
		b, err := json.Marshal(req.Data)
		if err != nil {
			return fmt.Errorf("%w: data is not JSON: %w", ErrInvalidSubmission, err)
		}
		if len(b) > MaxAnalyzeDataBytes {
			return fmt.Errorf("%w: data is %d bytes encoded, the limit is %d", ErrInvalidSubmission, len(b), MaxAnalyzeDataBytes)
		}
	}
	return nil
}

// validateSubmissionKeys refuses a source key or URL of a list's key
// form, and checks the idempotency, source and ambient id limits.
func validateSubmissionKeys(req AnalyzeRequest) error {
	// A list's source key is written by an item capture only: a source
	// key, or a URL a stub page object would be keyed on, of that form
	// is refused, so no other object can take a list's key.
	if IsListSourceKey(req.SourceKey) {
		return fmt.Errorf("%w: source_key has the form of a list's source key (…#list)", ErrReservedListKey)
	}
	if IsListSourceKey(req.PageSource) {
		return fmt.Errorf("%w: url has the form of a list's source key (…#list)", ErrReservedListKey)
	}
	for name, v := range map[string]string{
		"idempotency_key": req.IdempotencyKey,
		"source_key":      req.SourceKey,
	} {
		if len(v) > MaxAnalyzeKeyBytes {
			return fmt.Errorf("%w: %s is %d bytes, the limit is %d", ErrInvalidSubmission, name, len(v), MaxAnalyzeKeyBytes)
		}
	}
	for name, v := range map[string]string{
		"ambient_source": req.AmbientSource,
		"fingerprint":    req.Fingerprint,
		"session_id":     req.SessionID,
		"attach_to":      req.AttachTo,
		"sitting_id":     req.SittingID,
	} {
		if len(v) > MaxAnalyzeAmbientIDBytes {
			return fmt.Errorf("%w: %s is %d bytes, the limit is %d", ErrInvalidSubmission, name, len(v), MaxAnalyzeAmbientIDBytes)
		}
	}
	return nil
}

// ambientContext is the job-record form of the request's ambient fields;
// nil when the request sent none.
func (r AnalyzeRequest) ambientContext() *storage.AmbientContext {
	a := &storage.AmbientContext{
		Source: r.AmbientSource, Fingerprint: r.Fingerprint,
		SessionID: r.SessionID, Metadata: r.Metadata,
	}
	if a.Empty() {
		return nil
	}
	return a
}

// updatesStored reports whether the request is an update of an object
// already stored rather than a new capture to drop as a duplicate: it
// names a source key or carries a note, data, stance or anchor to apply.
func (r AnalyzeRequest) updatesStored() bool {
	return r.SourceKey != "" || r.Note != "" || len(r.Data) > 0 || r.Stance != "" || !r.Anchor.IsZero()
}

// validateAnchor checks a capture's anchor (storage.QuoteAnchor.Validate)
// and refuses one on an encrypted capture: the anchor is stored in clear
// and quotes the content.
func validateAnchor(req AnalyzeRequest) error {
	if req.Anchor.IsZero() {
		return nil
	}
	if err := req.Anchor.Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidSubmission, err)
	}
	if req.Encrypt || strings.TrimSpace(req.EncryptScope) != "" {
		return fmt.Errorf("%w: anchor is refused on an encrypted capture: it would quote the content in clear", ErrInvalidSubmission)
	}
	return nil
}

// validateElements refuses an element heading on an encrypted capture
// (it would quote the page in clear) and on a capture whose auth_state is
// set and not "unknown" (it would quote a logged-in page). The element
// capture body checks the same before it builds the request
// (CaptureElementWire.Validate); this keeps the rule for every request.
func validateElements(req AnalyzeRequest) error {
	for i, e := range req.Elements {
		if e.Heading == "" {
			continue
		}
		if err := headingGate(i, req.Encrypt, req.EncryptScope, req.AuthState); err != nil {
			return err
		}
	}
	return nil
}

// ErrOwnerOnlyField is a write of an owner-private field (the stance) by
// a restricted principal. It is refused before anything is stored.
var ErrOwnerOnlyField = errors.New("owner-only field")

// OwnerOnlyFieldError is ErrOwnerOnlyField naming the owner-private
// field a restricted principal tried to write, or, for "version", to
// condition its write on.
type OwnerOnlyFieldError struct {
	Field string
}

func (e *OwnerOnlyFieldError) Error() string {
	if e.Field == "version" {
		return fmt.Sprintf("%s: version is owner-private; only the owner conditions a write on it", ErrOwnerOnlyField)
	}
	return fmt.Sprintf("%s: %s is owner-private; only the owner sets it", ErrOwnerOnlyField, e.Field)
}

func (e *OwnerOnlyFieldError) Unwrap() error { return ErrOwnerOnlyField }

// refuseRestrictedStance fails with ErrOwnerOnlyField when the caller of
// ctx is a restricted principal and sets a stance: the stance is
// owner-private, written by the owner alone.
func refuseRestrictedStance(ctx context.Context, set bool) error {
	if set && restrictedCaller(ctx) {
		return fmt.Errorf("%w: stance is owner-private; only the owner sets it", ErrOwnerOnlyField)
	}
	return nil
}

// restrictedCaller reports whether the caller of ctx is a restricted
// principal.
func restrictedCaller(ctx context.Context) bool {
	v, ok := sharing.FromContext(ctx)
	return ok && !v.IsUnrestricted()
}

// ownerNote is sub as the caller of ctx writes it onto a stored object:
// without its note when the caller is a restricted principal. The note
// on a stored object is the owner's (owner-private, never rendered to
// another principal), and a restricted caller's never replaces it; the
// rest of the submission applies and the caller's answer is unchanged.
func ownerNote(ctx context.Context, sub storageutil.Submission) storageutil.Submission {
	if restrictedCaller(ctx) {
		sub.Note = ""
	}
	return sub
}

// noteKeys are the keys a note on an encrypted object is sealed with.
func (s *Service) noteKeys() storageutil.NoteKeys {
	return storageutil.NoteKeys{Provider: s.keyProvider, Locator: s.encryptLocator}
}

// parseSubmissionStance returns a submission's stance: nil for "", an
// error wrapping ErrInvalidSubmission that names the allowed set for a
// value outside it.
func parseSubmissionStance(s string) (*storage.Stance, error) {
	if s == "" {
		return nil, nil
	}
	v, err := storage.ParseStance(s)
	if err != nil {
		return nil, fmt.Errorf("%w: stance: %w", ErrInvalidSubmission, err)
	}
	return &v, nil
}

// submission is what r, sent by the caller of ctx, writes onto the
// stored object it updates, as the worker reads it from the job. r's
// stance is valid (validateSubmission).
func (r AnalyzeRequest) submission(ctx context.Context) storageutil.Submission {
	stance, _ := parseSubmissionStance(r.Stance)
	return storageutil.Submission{
		Note:      r.Note,
		Data:      r.Data,
		Hints:     userHintsToTags(r.Hints),
		Mentions:  mentions.ParseSlice(r.Mentions),
		SittingID: r.SittingID,
		Anchor:    r.Anchor,
		Elements:  r.Elements,
		Stance:    stance,
		By:        actingPrincipal(ctx),
	}
}

// AnalyzeBodyLimit is the largest analyze or enqueue request body the
// server reads, 0 for no limit. A private (loopback-only) instance has
// none; a protected or public one allows server.max_analyze_bytes of
// content plus room for the note, data and metadata, and none when that
// is 0.
func (s *Service) AnalyzeBodyLimit() int64 {
	srv := s.Cfg.Server
	if srv.EffectiveAccess() == config.AccessPrivate || srv.MaxAnalyzeBytes <= 0 {
		return 0
	}
	return srv.MaxAnalyzeBytes + analyzeBodyHeadroom
}

// llmTimeout is the request's per-run model call bound: 0 when none was
// sent, an ErrInvalidSubmission error when it is not a duration or is out
// of range (the CLI and the server apply the same limits).
// validateSubmission checks req and returns its per-job llm timeout (0:
// none). A timeout at or past the server's jobs.stale_timeout is refused:
// the job would be requeued while it runs.
func (s *Service) validateSubmission(req AnalyzeRequest) (time.Duration, error) {
	if err := validateSubmission(req); err != nil {
		return 0, err
	}
	d, _ := req.llmTimeout() // validated just above
	if d > 0 {
		if err := config.ValidateCallTimeoutVsStale(d, s.Cfg.Jobs.StaleTimeout); err != nil {
			return 0, fmt.Errorf("%w: llm_timeout %w", ErrInvalidSubmission, err)
		}
	}
	return d, nil
}

func (r AnalyzeRequest) llmTimeout() (time.Duration, error) {
	v := strings.TrimSpace(r.LLMTimeout)
	if v == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("%w: llm_timeout: %w", ErrInvalidSubmission, err)
	}
	if err := config.ValidateLLMCallTimeout(d); err != nil {
		return 0, fmt.Errorf("%w: llm_timeout %w", ErrInvalidSubmission, err)
	}
	return d, nil
}

// validateHints refuses hints the tag rule refuses (taglabel.Parse): the
// whole request fails, naming the problem and the tag's position.
func validateHints(hints []string) error {
	if _, err := taglabel.Parse(hints); err != nil {
		return fmt.Errorf("%w: hints: %w", ErrInvalidSubmission, err)
	}
	return nil
}
