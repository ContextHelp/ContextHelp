package dpkmsclient

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/ideacrafterslabs/ctxt/internal/contentenc"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// AnalyzeRequest is the body of POST /api/v1/analyze. It mirrors the
// request the dpkms handler decodes, field for field on the wire; a test
// holds the two in step. The client keeps its own copy so ctxt does not
// link the service layer and, through it, the storage drivers.
type AnalyzeRequest struct {
	Content string `json:"content"`
	// ContentEncoding is "" (UTF-8 text) or "base64". Analyze sets it
	// itself when Content is not valid UTF-8; callers leave it empty.
	ContentEncoding string     `json:"content_encoding,omitempty"`
	Type            string     `json:"type"`
	Pipeline        string     `json:"pipeline,omitempty"`
	Source          string     `json:"source,omitempty"`
	KnownHash       string     `json:"known_hash,omitempty"`
	SourceTitle     string     `json:"source_title,omitempty"`
	AuthState       string     `json:"auth_state,omitempty"`
	Raw             bool       `json:"raw,omitempty"`
	NoFanout        bool       `json:"no_fanout,omitempty"`
	SourceKey       string     `json:"source_key,omitempty"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	ExpiryScope     string     `json:"expiry_scope,omitempty"`
	Encrypt         bool       `json:"encrypt,omitempty"`
	EncryptScope    string     `json:"encrypt_scope,omitempty"`
	// LLMTimeout bounds each model call of the job: a Go duration (45m),
	// 1s to 2h. Empty is no override.
	LLMTimeout string   `json:"llm_timeout,omitempty"`
	Force      bool     `json:"force,omitempty"`
	Mentions   []string `json:"mentions,omitempty"`
	Hints      []string `json:"hints,omitempty"`
	Profile    string   `json:"profile,omitempty"`
	// IdempotencyKey identifies one logical submission. dpkms answers a
	// replayed key with the job it already created, re-running that job
	// first if it failed. Analyze mints one when it is empty.
	IdempotencyKey string `json:"idempotency_key,omitempty"`
	// NoReplay marks an automatic resend: a failed job the key resolves
	// to is answered as it is (Status "failed"), not re-run.
	// AnalyzeSubmission sets it on the resends it makes.
	NoReplay bool   `json:"no_replay,omitempty"`
	Note     string `json:"note,omitempty"`
	// Stance is the owner's stance (agree, lean-agree, neutral,
	// lean-disagree, disagree); "" is none.
	Stance string `json:"stance,omitempty"`
	// Data is structured JSON stored on the object as metadata["data"].
	Data map[string]any `json:"data,omitempty"`
	// Ambient capture fields (ADR-066, ADR-067): see service.AnalyzeRequest.
	AmbientSource string         `json:"ambient_source,omitempty"`
	Fingerprint   string         `json:"fingerprint,omitempty"`
	SessionID     string         `json:"session_id,omitempty"`
	Metadata      map[string]any `json:"metadata,omitempty"`
}

// AnalyzeResult is what POST /api/v1/analyze settled a submission as:
// an enqueued job, or an object stored or kept without one (a raw
// submission, a dropped duplicate). Exactly one is set.
type AnalyzeResult struct {
	JobID    string `json:"job_id,omitempty"`
	ObjectID string `json:"object_id,omitempty"`
	// Deduplicated is "content" when the server answered with the job of
	// an identical request sent DuplicateAgeS ago (200): nothing ran.
	Deduplicated  string `json:"deduplicated,omitempty"`
	DuplicateAgeS int    `json:"duplicate_age_s,omitempty"`
	// Status is "failed" when an automatic resend's key named a failed
	// job, and "failed" or "cancelled" when a dedup answer's job ended
	// so: JobID is that job, not re-run (200).
	Status string `json:"status,omitempty"`
	// Resubmit is "updated" when the server merged the request into the
	// owner's capture of the same content sent earlier in the dedup
	// window (200): JobID is that capture's job, ObjectID its object once
	// completed. Updated names the fields the merge changed (raw_content,
	// inbox_note, tags); empty when the request brought nothing new.
	Resubmit string   `json:"resubmit,omitempty"`
	Updated  []string `json:"updated,omitempty"`
}

// ID is the job ID, or the object ID when no job was enqueued.
func (r AnalyzeResult) ID() string {
	if r.JobID != "" {
		return r.JobID
	}
	return r.ObjectID
}

// Analyze is AnalyzeSubmission's ID: the job ID, or the object ID when
// dpkms settled the submission without a job.
func (c *Client) Analyze(ctx context.Context, req AnalyzeRequest) (string, error) {
	res, err := c.AnalyzeSubmission(ctx, req)
	return res.ID(), err
}

// AnalyzeSubmission enqueues content with POST /api/v1/analyze and
// returns what dpkms settled it as. One call is one logical submission:
// when req carries no idempotency key, it mints one, so a caller that
// retries the same request value is deduplicated by dpkms. A client
// with a retry policy resends it under the same key, marked NoReplay.
func (c *Client) AnalyzeSubmission(ctx context.Context, req AnalyzeRequest) (AnalyzeResult, error) {
	if req.IdempotencyKey == "" {
		req.IdempotencyKey = uuid.NewString()
	}
	if req.ContentEncoding == "" {
		req.Content, req.ContentEncoding = contentenc.Encode(req.Content)
	}
	resend := req
	resend.NoReplay = true
	var out AnalyzeResult
	if err := c.Do(ctx, Request{Method: http.MethodPost, Path: "/api/v1/analyze", Body: req, Resend: resend}, &out); err != nil {
		return AnalyzeResult{}, err
	}
	return out, nil
}

// SearchRequest is an RSQL query against GET /api/v1/search.
type SearchRequest struct {
	Query  string
	Limit  int
	Offset int
	// Profile is the caller's focus profile, a lens: dpkms never
	// narrows the search by it. "" names none.
	Profile string
	// NoHistory keeps the search out of the caller's search history
	// (history=false).
	NoHistory bool
}

// Search runs req and returns one page of objects and the total match
// count.
func (c *Client) Search(ctx context.Context, req SearchRequest) ([]*storage.KnowledgeObject, int, error) {
	q := url.Values{
		"q":      {req.Query},
		"limit":  {strconv.Itoa(req.Limit)},
		"offset": {strconv.Itoa(req.Offset)},
	}
	if req.Profile != "" {
		q.Set("profile", req.Profile)
	}
	if req.NoHistory {
		q.Set("history", "false")
	}
	var out struct {
		Data  []*storage.KnowledgeObject `json:"data"`
		Total int                        `json:"total"`
	}
	if err := c.Get(ctx, "/api/v1/search", q, &out); err != nil {
		return nil, 0, err
	}
	return out.Data, out.Total, nil
}
