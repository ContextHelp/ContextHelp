package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blobref"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
)

// Resubmits within the dedup window. A request whose content matches an
// earlier capture of the same caller in the window (dedup key v1 with
// note and hints left out: the resubmit key) is merged into that
// capture instead of making a second one, when the caller is the owner
// and nothing about either capture is encrypted or binary:
//
//   - the same note and hints, a new wording, the earlier job pending:
//     the job's payload takes the new wording (the pipeline runs once,
//     on it);
//   - a note or hints the capture does not hold yet, whatever the
//     wording: the new note is appended as a block after a blank line,
//     unless the capture's note already holds it as a whole block, and
//     the new hints are added; the wording stays as it is. On a pending
//     or running job this is the job's amendment, which the worker
//     applies to the result on completion; on a completed job it is
//     written to the result object at once.
//
// Anything else (a restricted caller, a caller with no viewer, an
// encrypted or binary capture, a new wording on a running or completed
// job, a failed or cancelled job) gets the answer the request gets
// without the resubmit key: a new job, since key v1 missed.

// ResubmitUpdated is AnalyzeResult.Resubmit for a request merged into
// the earlier capture.
const ResubmitUpdated = "updated"

// The fields a merge reports in AnalyzeResult.Updated, in the names
// storage.ObjectUpdatedPayload.Fields uses.
const (
	ResubmitFieldRawContent = "raw_content"
	ResubmitFieldInboxNote  = "inbox_note"
	ResubmitFieldTags       = "tags"
)

// resubmitKeyDomain separates the stored resubmit key from the stored
// dedup key under the one process key: a resubmit key can never equal
// any request's dedup key.
const resubmitKeyDomain = "resubmit-key-v1\x00"

// mergeAttempts bounds how often a merge reads the capture again after
// a write landed on it between its read and its own write.
const mergeAttempts = replaceBodyAttempts

// storedResubmitKey is the value jobs.resubmit_key holds for plain.
func (a *admitter) storedResubmitKey(plain string) string {
	return a.storedDedupKey(resubmitKeyDomain + plain)
}

// resubmitKeyAnalyze is an analyze body's resubmit key: its dedup key
// with note and hints left out. ok is false when D1 is off for it.
func resubmitKeyAnalyze(req AnalyzeRequest) (string, bool) {
	req.Note, req.Hints = "", nil
	return dedupKeyAnalyze(dedupKindAnalyze, req)
}

// captureResubmitKey is a capture body's resubmit key.
func captureResubmitKey(w any) string {
	bare := func(s *CaptureSubmissionWire) { s.Note, s.Hints = "", nil }
	switch w := w.(type) {
	case CapturePageWire:
		bare(&w.CaptureSubmissionWire)
		return dedupKeyPage(w)
	case *CapturePageWire:
		return captureResubmitKey(*w)
	case CaptureSelectionWire:
		bare(&w.CaptureSubmissionWire)
		return dedupKeySelection(w)
	case *CaptureSelectionWire:
		return captureResubmitKey(*w)
	case CaptureElementWire:
		bare(&w.CaptureSubmissionWire)
		return dedupKeyElement(w)
	case *CaptureElementWire:
		return captureResubmitKey(*w)
	case CaptureItemWire:
		bare(&w.CaptureSubmissionWire)
		return dedupKeyItem(w)
	case *CaptureItemWire:
		return captureResubmitKey(*w)
	}
	return ""
}

// FieldRefusal is a request refused for one field (Field) as a whole:
// the merge of a resubmit that would take the capture's note or user
// tags past the per-request limit. Nothing is written. It wraps
// ErrInvalidSubmission.
type FieldRefusal struct {
	Field string
	msg   string
}

func (e FieldRefusal) Error() string { return e.msg }
func (e FieldRefusal) Unwrap() error { return ErrInvalidSubmission }

// ownerCaller reports whether ctx carries the owner's viewer: a viewer
// that is unrestricted. A context with no viewer is not the owner.
func ownerCaller(ctx context.Context) bool {
	v, ok := sharing.FromContext(ctx)
	return ok && v.IsUnrestricted()
}

// mergedNote is note with each block appended after a blank line.
func mergedNote(note string, blocks ...string) string {
	for _, b := range blocks {
		if note == "" {
			note = b
			continue
		}
		note += "\n\n" + b
	}
	return note
}

// captureAdditions is what a merge adds to a capture holding note and
// the user tags labels: the note blocks and the tags it does not hold
// yet, in order, and the fields that changes. A merge past the note or
// tag limit is a FieldRefusal.
type captureAdditions struct {
	notes, hints []string
	fields       []string
}

func additions(note string, labels []string, blocks, hints []string) (captureAdditions, error) {
	var add captureAdditions
	note, add.notes = storageutil.AppendNoteBlocks(note, blocks...)
	if len(note) > MaxAnalyzeNoteBytes {
		return captureAdditions{}, FieldRefusal{Field: "note", msg: fmt.Sprintf(
			"%v: note: the capture's note would be %d bytes with this one appended, the limit is %d", ErrInvalidSubmission, len(note), MaxAnalyzeNoteBytes)}
	}
	seen := make(map[string]bool, len(labels))
	for _, l := range labels {
		seen[taglabel.MatchKey(l)] = true
	}
	for _, h := range taglabel.Split(hints) {
		if k := taglabel.MatchKey(h); !seen[k] {
			seen[k] = true
			add.hints = append(add.hints, h)
		}
	}
	if n := len(labels) + len(add.hints); n > taglabel.MaxTags {
		return captureAdditions{}, FieldRefusal{Field: "hints", msg: fmt.Sprintf(
			"%v: hints: the capture would hold %d user tags with these added, at most %d", ErrInvalidSubmission, n, taglabel.MaxTags)}
	}
	if len(add.notes) > 0 {
		add.fields = append(add.fields, ResubmitFieldInboxNote)
	}
	if len(add.hints) > 0 {
		add.fields = append(add.fields, ResubmitFieldTags)
	}
	return add, nil
}

// resubmitOutOfScope reports whether req or the earlier job prev is
// encrypted or binary: the request asks for encryption, the job was
// sealed, a body is binary or a blob ref, or the object req's
// source_key or attach_to names, or the one prev is part of, is
// encrypted. Such a request keeps the answer it gets without the
// resubmit key.
func (s *Service) resubmitOutOfScope(ctx context.Context, req AnalyzeRequest, prev *storage.Job) (bool, error) {
	switch {
	case req.Encrypt || strings.TrimSpace(req.EncryptScope) != "",
		prev.UserEncrypt || strings.TrimSpace(prev.UserEncryptScope) != "",
		blobref.NeedsBlob(req.Content) || blobref.Is(req.Content),
		prev.PayloadEncoding != "" || blobref.Is(prev.Payload):
		return true, nil
	}
	if sealed, err := s.captureTargetEncrypted(ctx, req); err != nil || sealed {
		return sealed, err
	}
	if prev.UserPartOf != "" {
		obj, err := s.Store(ctx).Objects().Get(ctx, prev.UserPartOf)
		switch {
		case errors.Is(err, storage.ErrNotFound):
		case err != nil:
			return false, fmt.Errorf("resubmit: part-of target: %w", err)
		case obj.Encrypted:
			return true, nil
		}
	}
	return false, nil
}

// mergeResubmit merges req into d.prev, when the merge rules allow it.
// merged false is the answer of today: key v1's answer when it hit
// (d.hit), else a new job.
func (s *Service) mergeResubmit(ctx context.Context, req AnalyzeRequest, d dedupLookup, now time.Time) (AnalyzeResult, bool, error) {
	prev := d.prev
	if d.hit != nil && req.Content == prev.Payload {
		// The request key v1 describes, byte for byte: a duplicate.
		return AnalyzeResult{}, false, nil
	}
	if !ownerCaller(ctx) {
		return AnalyzeResult{}, false, nil
	}
	switch prev.Status {
	case storage.JobPending, storage.JobRunning, storage.JobCompleted:
	default:
		return AnalyzeResult{}, false, nil
	}
	if out, err := s.resubmitOutOfScope(ctx, req, prev); err != nil || out {
		return AnalyzeResult{}, false, err
	}
	age := now.Sub(prev.CreatedAt)
	var (
		res    AnalyzeResult
		merged bool
		err    error
	)
	if prev.Status == storage.JobCompleted {
		res, merged, err = s.mergeIntoObject(ctx, req, d, prev, age)
	} else {
		res, merged, err = s.mergeIntoJob(ctx, req, d, prev, age)
	}
	if err != nil || !merged {
		return AnalyzeResult{}, false, err
	}
	if d.hit == nil {
		s.noteDedupHit(ctx, d.principal, d.resubmit, prev.ID)
	}
	if res.Resubmit != "" {
		s.noteDedupUpdated()
	}
	return res, true, nil
}

func updatedAnswer(prev *storage.Job, age time.Duration, fields []string) AnalyzeResult {
	return AnalyzeResult{JobID: prev.ID, Resubmit: ResubmitUpdated, Updated: fields, DuplicateAgeS: int(max(age, 0).Seconds())}
}

// mergeIntoJob merges req into prev, pending or running: a new wording
// replaces a pending job's payload; a new note or hints go into its
// amendment, written only while its sequence has not moved. A job that
// completes meanwhile takes the merge on its object.
func (s *Service) mergeIntoJob(ctx context.Context, req AnalyzeRequest, d dedupLookup, prev *storage.Job, age time.Duration) (AnalyzeResult, bool, error) {
	store := s.store.Jobs()
	sameWording := req.Content == prev.Payload
	for attempt := 1; ; attempt++ {
		a, seq, err := store.Amendment(ctx, prev.ID)
		if err != nil {
			return AnalyzeResult{}, false, fmt.Errorf("resubmit: %w", err)
		}
		note := mergedNote(prev.UserNote, a.Notes...)
		hints := append(slices.Clone(prev.UserHints), a.Hints...)
		if req.Note == note && slices.Equal(req.Hints, hints) {
			if sameWording {
				return *dedupAnswer(prev, age), true, nil
			}
			// A new wording replaces a pending job's only; a job that
			// started keeps it and is the answer, as a duplicate.
			if prev.Status != storage.JobPending {
				return *dedupAnswer(prev, age), true, nil
			}
			payload, encoding := jobs.Payload(req.Content)
			ok, err := store.ReplacePendingPayload(ctx, prev.ID, payload, encoding, d.stored)
			if err != nil {
				return AnalyzeResult{}, false, fmt.Errorf("resubmit: %w", err)
			}
			if !ok {
				return *dedupAnswer(prev, age), true, nil
			}
			return updatedAnswer(prev, age, []string{ResubmitFieldRawContent}), true, nil
		}
		add, err := additions(note, taglabel.Split(hints), []string{req.Note}, req.Hints)
		if err != nil {
			return AnalyzeResult{}, false, err
		}
		key := ""
		if sameWording {
			key = d.stored
		}
		if len(add.notes) == 0 && len(add.hints) == 0 && key == "" {
			return updatedAnswer(prev, age, nil), true, nil
		}
		next := storage.JobAmendment{Notes: append(slices.Clone(a.Notes), add.notes...), Hints: append(slices.Clone(a.Hints), add.hints...)}
		ok, err := store.Amend(ctx, prev.ID, next, seq, key)
		if err != nil {
			return AnalyzeResult{}, false, fmt.Errorf("resubmit: %w", err)
		}
		if ok {
			return updatedAnswer(prev, age, add.fields), true, nil
		}
		cur, err := store.Get(ctx, prev.ID)
		if err != nil {
			return AnalyzeResult{}, false, fmt.Errorf("resubmit: %w", err)
		}
		switch cur.Status {
		case storage.JobCompleted:
			return s.mergeIntoObject(ctx, req, d, cur, age)
		case storage.JobPending, storage.JobRunning:
			if attempt < mergeAttempts {
				prev = cur
				continue
			}
			return AnalyzeResult{}, false, fmt.Errorf("resubmit: job %s kept changing: %w", prev.ID, storage.ErrObjectChanged)
		default:
			return AnalyzeResult{}, false, nil
		}
	}
}

// userTagLabels are the labels of the tags a user gave obj.
func userTagLabels(tags []storage.Tag) []string {
	var out []string
	for _, t := range tags {
		if t.Source == "user" {
			out = append(out, t.Label)
		}
	}
	return out
}

// sameLabels reports whether a and b name the same tags in order.
func sameLabels(a, b []string) bool {
	return slices.EqualFunc(a, b, func(x, y string) bool { return taglabel.MatchKey(x) == taglabel.MatchKey(y) })
}

// mergeIntoObject merges req into the result object of prev, completed,
// with any amendment prev still holds: one write on the object as
// loaded, read again when another write landed first. An object gone or
// encrypted gets the answer of today.
func (s *Service) mergeIntoObject(ctx context.Context, req AnalyzeRequest, d dedupLookup, prev *storage.Job, age time.Duration) (AnalyzeResult, bool, error) {
	if prev.ResultID == "" {
		return AnalyzeResult{}, false, nil
	}
	left, _, err := s.store.Jobs().Amendment(ctx, prev.ID)
	if err != nil {
		return AnalyzeResult{}, false, fmt.Errorf("resubmit: %w", err)
	}
	sameWording := req.Content == prev.Payload
	for attempt := 1; ; attempt++ {
		obj, err := s.Store(ctx).Objects().Get(ctx, prev.ResultID)
		if errors.Is(err, storage.ErrNotFound) {
			return AnalyzeResult{}, false, nil
		}
		if err != nil {
			return AnalyzeResult{}, false, fmt.Errorf("resubmit: %w", err)
		}
		if obj.Encrypted {
			return AnalyzeResult{}, false, nil
		}
		labels := userTagLabels(obj.Tags)
		// The capture as it is now: the object with any left-over
		// amendment applied.
		held, err := additions(obj.InboxNote, labels, left.Notes, left.Hints)
		if err != nil {
			return AnalyzeResult{}, false, err
		}
		note := mergedNote(obj.InboxNote, held.notes...)
		if req.Note == note && sameLabels(taglabel.Split(req.Hints), append(slices.Clone(labels), held.hints...)) && len(held.fields) == 0 {
			// The same capture, a new wording: the stored wording stays,
			// answered as a duplicate.
			return *dedupAnswer(prev, age), true, nil
		}
		add, err := additions(obj.InboxNote, labels, append(slices.Clone(left.Notes), req.Note), append(slices.Clone(left.Hints), req.Hints...))
		if err != nil {
			return AnalyzeResult{}, false, err
		}
		if len(add.fields) > 0 {
			obj.InboxNote = mergedNote(obj.InboxNote, add.notes...)
			obj.Tags = storage.MergeTags(obj.Tags, userTags(add.hints))
			obj.UpdatedAt = time.Now().UTC().Truncate(time.Second)
			err = s.updateObjectFields(ctx, obj, add.fields)
			if errors.Is(err, storage.ErrObjectChanged) && attempt < mergeAttempts {
				continue
			}
			if err != nil {
				return AnalyzeResult{}, false, fmt.Errorf("resubmit: %w", err)
			}
		}
		if sameWording {
			if err := s.store.Jobs().SetDedupKey(ctx, prev.ID, d.stored); err != nil {
				return AnalyzeResult{}, false, fmt.Errorf("resubmit: %w", err)
			}
		}
		res := updatedAnswer(prev, age, add.fields)
		res.ObjectID = obj.ID
		return res, true, nil
	}
}

// userTags are labels as the tags a user gave.
func userTags(labels []string) []storage.Tag {
	out := make([]storage.Tag, 0, len(labels))
	for _, l := range labels {
		out = append(out, storage.Tag{Label: l, Source: "user", Weight: 1.0})
	}
	return out
}

// updateObjectFields stores obj, as just loaded and changed in fields,
// only while the row is unchanged since (storage.ErrObjectChanged
// otherwise), with one object.updated naming the fields.
func (s *Service) updateObjectFields(ctx context.Context, obj *storage.KnowledgeObject, fields []string) error {
	row, err := s.storable(ctx, obj)
	if err != nil {
		return err
	}
	uctx, ev := s.announce(ctx, events.TopicObjectUpdated, "service.resubmit", obj.ID, events.ObjectUpdatedPayload{
		ObjectID: obj.ID, Type: obj.Type, Fields: fields,
	})
	orphans, err := blob.UpdateObjectUnchanged(uctx, s.Store(ctx), row, obj.ChangeSeq)
	if err != nil {
		return err
	}
	logOrphans("resubmit", obj.ID, orphans)
	s.publish(ctx, ev)
	return nil
}
