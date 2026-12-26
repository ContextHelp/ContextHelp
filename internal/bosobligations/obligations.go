// Package bosobligations implements the peer (receiver) side of
// bos.obligations/v1: synchronous hold, release, and erase execution with
// durable idempotency, SHA-256 subject receipts, and hold-in-force refusals.
package bosobligations

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Contract states and error codes from bos.obligations/v1.
const (
	StateAccepted = "accepted"
	StateApplied  = "applied"
	StatePartial  = "partial"
	StateFailed   = "failed"

	KindErase     = "erase"
	KindHold      = "hold"
	KindRelease   = "release"
	KindAnonymize = "anonymize"

	CodeObligationInvalid = "obligation_invalid"
	CodeKindUnsupported   = "kind_unsupported"
	CodeIDReused          = "id_reused"
	CodeHoldInForce       = "hold_in_force"
	CodeObligationUnknown = "obligation_unknown"
	CodeUnavailable       = "unavailable"
	CodeNotPermitted      = "not_permitted"
)

// Request is an incoming bos.obligations/v1 obligation document.
type Request struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
	Hold        string   `json:"hold,omitempty"`
	Subjects    []string `json:"subjects"`
	EffectiveAt string   `json:"effective_at"`
	Derived     bool     `json:"derived,omitempty"`
	Tombstone   bool     `json:"tombstone,omitempty"`
}

// ReceiptCounts summarizes acted-on objects and derived data.
type ReceiptCounts struct {
	Objects int64            `json:"objects"`
	Derived map[string]int64 `json:"derived,omitempty"`
}

// Receipt is the cryptographic proof attached to an applied obligation.
type Receipt struct {
	CompletedAt string        `json:"completed_at"`
	Counts      ReceiptCounts `json:"counts"`
	Absent      []string      `json:"absent,omitempty"`
	Digest      string        `json:"digest"`
}

// Status is the response document for POST /bos/v1/obligations and
// GET /bos/v1/obligations/{id}.
type Status struct {
	ID      string   `json:"id"`
	State   string   `json:"state"`
	Receipt *Receipt `json:"receipt,omitempty"`
	Code    string   `json:"code,omitempty"`
	Message string   `json:"message,omitempty"`
}

// Error carries a bos.obligations/v1 wire error code and HTTP status.
type Error struct {
	HTTPStatus int
	Code       string
	Message    string
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// SubjectDigest computes the canonical SHA-256 subject digest specified by
// bos.obligations/v1: sort subjects bytewise, join with "\n", hash with SHA-256.
func SubjectDigest(subjects []string) string {
	s := append([]string(nil), subjects...)
	sort.Strings(s)
	sum := sha256.Sum256([]byte(strings.Join(s, "\n")))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// CanonicalHash returns a deterministic SHA-256 hash of req used to detect
// idempotency key reuse with a different request body (409 id_reused).
func CanonicalHash(req Request) string {
	norm := req
	norm.Subjects = append([]string(nil), req.Subjects...)
	sort.Strings(norm.Subjects)
	b, _ := json.Marshal(norm)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ParseRequest strictly decodes and validates an obligation request JSON body.
func ParseRequest(raw []byte) (Request, error) {
	var req Request
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return Request{}, &Error{HTTPStatus: http.StatusBadRequest, Code: CodeObligationInvalid, Message: "invalid JSON: " + err.Error()}
	}
	if dec.More() {
		return Request{}, &Error{HTTPStatus: http.StatusBadRequest, Code: CodeObligationInvalid, Message: "trailing data in JSON body"}
	}
	if err := validateRequest(req); err != nil {
		return Request{}, err
	}
	return req, nil
}

func validateRequest(req Request) error {
	if strings.TrimSpace(req.ID) == "" {
		return &Error{HTTPStatus: http.StatusBadRequest, Code: CodeObligationInvalid, Message: "id is required"}
	}
	switch req.Kind {
	case KindErase, KindHold, KindRelease, KindAnonymize:
	default:
		return &Error{HTTPStatus: http.StatusBadRequest, Code: CodeObligationInvalid, Message: fmt.Sprintf("unknown kind %q", req.Kind)}
	}
	if len(req.Subjects) == 0 {
		return &Error{HTTPStatus: http.StatusBadRequest, Code: CodeObligationInvalid, Message: "subjects must be non-empty"}
	}
	for _, s := range req.Subjects {
		if strings.TrimSpace(s) == "" {
			return &Error{HTTPStatus: http.StatusBadRequest, Code: CodeObligationInvalid, Message: "subject address must be non-empty"}
		}
	}
	if _, err := time.Parse(time.RFC3339Nano, req.EffectiveAt); err != nil {
		return &Error{HTTPStatus: http.StatusBadRequest, Code: CodeObligationInvalid, Message: "effective_at must be RFC 3339"}
	}
	if (req.Kind == KindHold || req.Kind == KindRelease) && strings.TrimSpace(req.Hold) == "" {
		return &Error{HTTPStatus: http.StatusBadRequest, Code: CodeObligationInvalid, Message: "hold is required for hold and release obligations"}
	}
	return nil
}

// Receiver executes bos.obligations/v1 obligations against a ctxt Service
// for one origin: the access authority or the owner.
//
// The origin is who the obligation's acts are recorded as: the source
// and actor of the holds it places and releases, and the source and
// erased_by of its erasures (tombstone and audit). It is also the
// obligation's id space (storage.ObligationRecord.Origin): neither
// origin reads, replays or takes the other's ids. An owner release
// never releases a hold the authority placed (service.ReleaseHold).
type Receiver struct {
	svc    *service.Service
	origin string
}

// NewReceiver creates the access authority's obligation receiver backed
// by svc: the access protocol's mount, reached by the configured
// authority peer only.
func NewReceiver(svc *service.Service) *Receiver {
	return &Receiver{svc: svc, origin: storage.ObligationOriginAuthority}
}

// NewOwnerReceiver creates the owner's obligation receiver backed by
// svc: ctxt obligation apply. Its acts are the operator's.
func NewOwnerReceiver(svc *service.Service) *Receiver {
	return &Receiver{svc: svc, origin: storage.ObligationOriginOwner}
}

// errNotPermitted refuses a caller the receiver does not act for. It
// names nothing.
var errNotPermitted = &Error{HTTPStatus: http.StatusForbidden, Code: CodeNotPermitted, Message: "not permitted"}

// callerAllowed is the owner receiver's caller check: its obligations
// run as the owner, over everything the instance holds, so only the
// owner (the unrestricted viewer) may send them. The authority's
// receiver is reached through the access protocol's mount, which
// authenticates the authority peer.
func (r *Receiver) callerAllowed(ctx context.Context) error {
	if r.origin != storage.ObligationOriginOwner {
		return nil
	}
	if v, ok := sharing.FromContext(ctx); ok && v.IsUnrestricted() {
		return nil
	}
	return errNotPermitted
}

// actingFor marks ctx as acting for the access authority when the
// receiver is the authority's: its holds, releases and erasures are then
// the authority's. The owner's receiver acts as the operator.
func (r *Receiver) actingFor(ctx context.Context) context.Context {
	if r.origin == storage.ObligationOriginAuthority {
		return service.WithAuthority(ctx)
	}
	return ctx
}

// reason is the hold reason recorded for obligation id.
func (r *Receiver) reason(id string) string {
	if r.origin == storage.ObligationOriginOwner {
		return "owner obligation " + id
	}
	return "bos obligation " + id
}

// Apply executes (or replays) req under an unrestricted owner context.
// The owner's receiver runs it for the owner only (callerAllowed): any
// other caller is refused, not permitted, before anything is read. The
// authority's receiver acts for the access authority (actingFor): its
// caller must have admitted the configured authority (the serving
// layer's access guard does).
func (r *Receiver) Apply(ctx context.Context, req Request) (Status, int, error) {
	if err := r.callerAllowed(ctx); err != nil {
		return Status{}, http.StatusForbidden, err
	}
	if err := validateRequest(req); err != nil {
		return Status{}, http.StatusBadRequest, err
	}
	if req.Kind == KindAnonymize {
		return Status{}, http.StatusBadRequest, &Error{
			HTTPStatus: http.StatusBadRequest,
			Code:       CodeKindUnsupported,
			Message:    "ctxt does not support anonymize obligations; use erase",
		}
	}

	ownerCtx := r.actingFor(sharing.WithViewer(ctx, sharing.Unrestricted))
	drv := r.svc.Store(ownerCtx)
	reqHash := CanonicalHash(req)

	// Idempotency check. A pending erase (accepted, not applied) is run
	// again: it is done only once it is complete.
	if existing, err := drv.Obligations().Get(ownerCtx, r.origin, req.ID); err == nil && existing != nil {
		if existing.RequestSHA256 != reqHash {
			return Status{}, http.StatusConflict, &Error{
				HTTPStatus: http.StatusConflict,
				Code:       CodeIDReused,
				Message:    "obligation id already used with a different request body",
			}
		}
		var prev Status
		if uerr := json.Unmarshal([]byte(existing.StatusJSON), &prev); uerr != nil {
			return Status{}, http.StatusInternalServerError, &Error{
				HTTPStatus: http.StatusInternalServerError,
				Code:       CodeUnavailable,
				Message:    "stored obligation receipt unreadable",
			}
		}
		if req.Kind != KindErase || prev.State != StateAccepted {
			return prev, http.StatusOK, nil
		}
	} else if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return Status{}, http.StatusServiceUnavailable, &Error{
			HTTPStatus: http.StatusServiceUnavailable,
			Code:       CodeUnavailable,
			Message:    err.Error(),
		}
	}

	st, err := r.applyKind(ownerCtx, drv, req)
	if err != nil {
		var oe *Error
		if errors.As(err, &oe) {
			return Status{ID: req.ID, State: StateFailed, Code: oe.Code, Message: oe.Message}, oe.HTTPStatus, oe
		}
		return Status{}, http.StatusServiceUnavailable, &Error{
			HTTPStatus: http.StatusServiceUnavailable,
			Code:       CodeUnavailable,
			Message:    err.Error(),
		}
	}

	rawStatus, _ := json.Marshal(st)
	now := time.Now().UTC()
	if err := drv.Obligations().Save(ownerCtx, &storage.ObligationRecord{
		Origin:        r.origin,
		ID:            req.ID,
		Kind:          req.Kind,
		RequestSHA256: reqHash,
		State:         st.State,
		StatusJSON:    string(rawStatus),
		CreatedAt:     now,
		UpdatedAt:     now,
	}); err != nil {
		if errors.Is(err, storage.ErrObligationIDReused) {
			return Status{}, http.StatusConflict, &Error{
				HTTPStatus: http.StatusConflict,
				Code:       CodeIDReused,
				Message:    "obligation id already used with a different request body",
			}
		}
		return Status{}, http.StatusServiceUnavailable, &Error{
			HTTPStatus: http.StatusServiceUnavailable,
			Code:       CodeUnavailable,
			Message:    err.Error(),
		}
	}
	if st.State == StateAccepted {
		return st, http.StatusAccepted, nil
	}
	return st, http.StatusOK, nil
}

// Status returns the persisted Status document for obligation id.
func (r *Receiver) Status(ctx context.Context, id string) (Status, error) {
	if err := r.callerAllowed(ctx); err != nil {
		return Status{}, err
	}
	ownerCtx := sharing.WithViewer(ctx, sharing.Unrestricted)
	rec, err := r.svc.Store(ownerCtx).Obligations().Get(ownerCtx, r.origin, id)
	if errors.Is(err, storage.ErrNotFound) {
		return Status{}, &Error{HTTPStatus: http.StatusNotFound, Code: CodeObligationUnknown, Message: "obligation not found"}
	}
	if err != nil {
		return Status{}, &Error{HTTPStatus: http.StatusServiceUnavailable, Code: CodeUnavailable, Message: err.Error()}
	}
	var st Status
	if err := json.Unmarshal([]byte(rec.StatusJSON), &st); err != nil {
		return Status{}, &Error{HTTPStatus: http.StatusInternalServerError, Code: CodeUnavailable, Message: "stored status invalid"}
	}
	return st, nil
}

func (r *Receiver) applyHold(ctx context.Context, drv storage.StorageDriver, req Request) (Status, error) {
	rc := Receipt{
		CompletedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Digest:      SubjectDigest(req.Subjects),
		Counts:      ReceiptCounts{Derived: map[string]int64{}},
	}
	for _, subj := range req.Subjects {
		objs, _, err := drv.Objects().List(ctx, storage.ObjectFilter{SourceKey: subj, Status: storage.ObjectStatusAll})
		if err != nil {
			return Status{}, err
		}
		if _, err := r.svc.PlaceHold(ctx, service.PlaceHoldOptions{
			SourceKey: subj,
			HoldID:    req.Hold,
			Source:    r.origin,
			Reason:    r.reason(req.ID),
			PlacedBy:  r.origin,
		}); err != nil {
			return Status{}, err
		}
		if len(objs) == 0 {
			rc.Absent = append(rc.Absent, subj)
		} else {
			rc.Counts.Objects += int64(len(objs))
		}
	}
	return Status{ID: req.ID, State: StateApplied, Receipt: &rc}, nil
}

func (r *Receiver) applyRelease(ctx context.Context, drv storage.StorageDriver, req Request) (Status, error) {
	rc := Receipt{
		CompletedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Digest:      SubjectDigest(req.Subjects),
		Counts:      ReceiptCounts{Derived: map[string]int64{}},
	}
	// All-or-nothing authority check: a subject the release would be
	// refused on (service.ReleaseHold's rule: only another source holds
	// it under this hold id) refuses the release before any hold is
	// released.
	for _, subj := range req.Subjects {
		if err := r.svc.CheckReleaseHold(ctx, r.releaseOptions(req, subj)); errors.Is(err, service.ErrHoldAuthority) {
			return Status{}, &Error{HTTPStatus: http.StatusConflict, Code: CodeHoldInForce, Message: err.Error()}
		} else if err != nil {
			return Status{}, err
		}
	}
	for _, subj := range req.Subjects {
		objs, _, err := drv.Objects().List(ctx, storage.ObjectFilter{SourceKey: subj, Status: storage.ObjectStatusAll})
		if err != nil {
			return Status{}, err
		}
		if _, err := r.svc.ReleaseHold(ctx, r.releaseOptions(req, subj)); errors.Is(err, service.ErrHoldAuthority) {
			return Status{}, &Error{HTTPStatus: http.StatusConflict, Code: CodeHoldInForce, Message: err.Error()}
		} else if err != nil {
			return Status{}, err
		}
		if len(objs) == 0 {
			rc.Absent = append(rc.Absent, subj)
		} else {
			rc.Counts.Objects += int64(len(objs))
		}
	}
	return Status{ID: req.ID, State: StateApplied, Receipt: &rc}, nil
}

func (r *Receiver) applyErase(ctx context.Context, drv storage.StorageDriver, req Request) (Status, error) {
	// All-or-nothing pre-check: check address-level holds across ALL subjects
	// before deleting any single subject.
	for _, subj := range req.Subjects {
		active, err := drv.Holds().ListActiveBySourceKey(ctx, subj)
		if err != nil {
			return Status{}, err
		}
		if len(active) > 0 {
			return Status{}, &Error{
				HTTPStatus: http.StatusConflict,
				Code:       CodeHoldInForce,
				Message:    fmt.Sprintf("subject %s has %d active hold(s)", subj, len(active)),
			}
		}
	}
	// Then every hold an erase of a subject would meet, its derived
	// objects and its pages' set notes included (a hold on any capture
	// of a subject's page holds the page's note), for every subject
	// before any is erased. A subject whose erase a sealed set note
	// would stop is checked for holds first; the next subject is still
	// checked, so a hold anywhere answers 409.
	sealed := false
	for _, subj := range req.Subjects {
		err := r.svc.CheckEraseBySourceKey(ctx, subj)
		switch {
		case errors.Is(err, storage.ErrObjectHeld):
			return Status{}, &Error{HTTPStatus: http.StatusConflict, Code: CodeHoldInForce, Message: err.Error()}
		case errors.Is(err, service.ErrSealedPageNoteUnerasable):
			sealed = true
		case err != nil:
			return Status{}, err
		}
	}

	// The owner's erase is complete or not done: while a sealed set note
	// the erase would meet cannot be named, nothing is erased and the
	// obligation stays pending, its subjects whole so the retry finds
	// their pages' notes.
	if sealed {
		return pendingErase(req), nil
	}
	if err := r.svc.SealedPageNotesErasable(ctx); errors.Is(err, service.ErrSealedPageNoteUnerasable) {
		return pendingErase(req), nil
	} else if err != nil {
		return Status{}, err
	}

	rc := Receipt{
		CompletedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Digest:      SubjectDigest(req.Subjects),
		Counts:      ReceiptCounts{Derived: map[string]int64{}},
	}
	for _, subj := range req.Subjects {
		res, err := r.svc.EraseBySourceKey(ctx, service.EraseBySourceOptions{
			SourceKey:    subj,
			Tombstone:    req.Tombstone,
			Source:       r.origin,
			ObligationID: req.ID,
			ErasedBy:     r.origin,
		})
		if errors.Is(err, storage.ErrObjectHeld) {
			return Status{}, &Error{
				HTTPStatus: http.StatusConflict,
				Code:       CodeHoldInForce,
				Message:    err.Error(),
			}
		}
		// A sealed note turned up after the check: this subject is not
		// erased (subjects before it are, notes and all) and the
		// obligation stays pending for the retry.
		if errors.Is(err, service.ErrSealedPageNoteUnerasable) {
			return pendingErase(req), nil
		}
		if err != nil {
			return Status{}, err
		}
		if len(res.MatchedIDs) == 0 && !res.Resumed {
			rc.Absent = append(rc.Absent, subj)
		} else {
			rc.Counts.Objects += int64(len(res.MatchedIDs))
		}
		if len(res.DerivedDeletedIDs) > 0 {
			rc.Counts.Derived["objects"] += int64(len(res.DerivedDeletedIDs))
		}
		if res.ScrubbedPages+res.DeletedPages > 0 {
			rc.Counts.Derived["pages"] += int64(res.ScrubbedPages + res.DeletedPages)
		}
	}
	return Status{ID: req.ID, State: StateApplied, Receipt: &rc}, nil
}

// applyKind runs req by its kind. A change only the access authority
// makes (erasing one of its records) is refused to the owner's
// receiver, not permitted: nothing is changed (the erase checks every
// subject first) and sending it again changes nothing.
func (r *Receiver) applyKind(ctx context.Context, drv storage.StorageDriver, req Request) (Status, error) {
	var (
		st  Status
		err error
	)
	switch req.Kind {
	case KindHold:
		st, err = r.applyHold(ctx, drv, req)
	case KindRelease:
		st, err = r.applyRelease(ctx, drv, req)
	case KindErase:
		st, err = r.applyErase(ctx, drv, req)
	}
	// The message names the refused subject (an object id or key). Only
	// the owner, who sees every object, sends the owner receiver's
	// obligations (callerAllowed), and the authority's own never meet
	// this refusal, so it tells the sender nothing it cannot read.
	if errors.Is(err, service.ErrNotAuthority) {
		return st, &Error{HTTPStatus: http.StatusForbidden, Code: CodeNotPermitted, Message: err.Error()}
	}
	return st, err
}

// releaseOptions is the release of req's hold on subj, as the
// receiver's origin.
func (r *Receiver) releaseOptions(req Request, subj string) service.ReleaseHoldOptions {
	return service.ReleaseHoldOptions{
		SourceKey:  subj,
		HoldID:     req.Hold,
		Source:     r.origin,
		ReleasedBy: r.origin,
		Reason:     r.reason(req.ID),
	}
}

// pendingErase is the status of an erase that could not be complete: a
// sealed set note it meets cannot be erased while the key is down.
// Accepted, not applied, with no receipt; sending the same obligation
// again once the key is back runs it again.
func pendingErase(req Request) Status {
	return Status{
		ID:      req.ID,
		State:   StateAccepted,
		Message: "pending: a sealed set note cannot be erased until the key is available; send the obligation again once it is",
	}
}
