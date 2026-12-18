package storageutil

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	uri "hop.top/cite/scheme"
)

// MetadataDataKey is the object metadata key that holds the structured
// data a caller attached to a capture (`ctxt analyze --data`). Namespaced
// so caller keys never collide with the keys pipeline steps write.
const MetadataDataKey = "data"

// Submission is what a re-submission of an already-stored source carries
// to the object it matches: the caller's note, structured data, hints and
// mentions. Content is not part of it: a re-submission under a stored
// source key whose content differs is a BodyReplacement, which carries a
// Submission beside the new content.
type Submission struct {
	Note     string
	Data     map[string]any
	Hints    []storage.Tag
	Mentions []uri.URI
	// SittingID is the sitting the capture was taken in; non-empty, it
	// replaces metadata[storage.MetadataSittingID].
	SittingID string
	// Anchor is a selection's text-quote anchor; non-zero, it replaces
	// metadata[storage.MetadataAnchor], except on an encrypted object,
	// which never takes one: it quotes the sealed content in clear.
	Anchor storage.QuoteAnchor
	// Elements are an element capture's parts (selector, heading) in
	// order; non-empty, they replace metadata[storage.MetadataElements]
	// whole, except on an encrypted object, which keeps no selectors or
	// headings.
	Elements storage.ElementRefs
	// Stance, when set, is the stance the submission gives the object.
	// Apply leaves it alone: it is written by ApplyStance, through
	// ObjectStore.SetStance, which keeps the history. By is the
	// submitting principal the history records.
	Stance *storage.Stance
	By     string
}

// ApplyStance sets s.Stance on object id through objs, at at, when the
// submission carries one; nothing otherwise. A stance equal to the
// stored one writes nothing.
func (s Submission) ApplyStance(ctx context.Context, objs storage.ObjectStore, id string, at time.Time) error {
	if s.Stance == nil {
		return nil
	}
	if _, err := objs.SetStance(ctx, id, storage.StanceUpdate{Next: s.Stance, By: s.By, At: at}); err != nil {
		return fmt.Errorf("apply stance: %w", err)
	}
	return nil
}

// Apply merges s into obj and returns the object fields it changed, in
// the names storage.ObjectUpdatedPayload.Fields uses. A non-empty note
// replaces the stored one (left alone, with a warning, on an encrypted
// object: Apply has no key to seal it with and never writes it in clear;
// ApplySealed does), non-empty data replaces metadata["data"] and
// a non-zero anchor metadata["anchor"] (dropped, with a warning, on an
// encrypted object: metadata is not sealed and the anchor quotes the
// content), non-empty elements metadata["elements"] (dropped on an
// encrypted object the same way); hints and mentions are added to the stored ones (a stored tag wins on
// a shared label, labels compared by taglabel.MatchKey: case-insensitively). Empty parts leave the stored value alone.
func (s Submission) Apply(obj *storage.KnowledgeObject) []string {
	var fields []string
	if s.applyNote(obj) {
		fields = append(fields, "inbox_note")
	}
	if s.applyMetadata(obj) {
		fields = append(fields, "metadata")
	}
	if tags, grew := unionTags(obj.Tags, s.Hints); grew {
		obj.Tags = tags
		fields = append(fields, "tags")
	}
	if ms, grew := unionMentions(obj.Mentions, s.Mentions); grew {
		obj.Mentions = ms
		fields = append(fields, "mentions")
	}
	return fields
}

// applyNote replaces obj's note with a non-empty, different s.Note and
// reports whether it did; an encrypted object keeps its note, with a
// warning.
func (s Submission) applyNote(obj *storage.KnowledgeObject) bool {
	switch {
	case s.Note == "" || s.Note == obj.InboxNote:
		return false
	case obj.Encrypted:
		slog.Warn("submission: note not stored: the object is encrypted", "object", obj.ID)
		return false
	default:
		obj.InboxNote = s.Note
		return true
	}
}

// applyMetadata writes s's data, sitting, anchor and elements into
// obj.Metadata (as Apply describes) and reports whether any changed.
func (s Submission) applyMetadata(obj *storage.KnowledgeObject) bool {
	changed := false
	if len(s.Data) > 0 && !reflect.DeepEqual(obj.Metadata[MetadataDataKey], s.Data) {
		setMetadata(obj, MetadataDataKey, s.Data)
		changed = true
	}
	if s.SittingID != "" && obj.Metadata[storage.MetadataSittingID] != s.SittingID {
		setMetadata(obj, storage.MetadataSittingID, s.SittingID)
		changed = true
	}
	if !s.Anchor.IsZero() {
		if obj.Encrypted {
			slog.Warn("submission: anchor not stored: the object is encrypted", "object", obj.ID)
		} else if s.Anchor.SetOn(&obj.Metadata) {
			changed = true
		}
	}
	if len(s.Elements) > 0 {
		if obj.Encrypted {
			slog.Warn("submission: elements not stored: the object is encrypted", "object", obj.ID)
		} else if s.Elements.SetOn(&obj.Metadata) {
			changed = true
		}
	}
	return changed
}

// setMetadata sets obj.Metadata[key], making the map when obj has none.
func setMetadata(obj *storage.KnowledgeObject, key string, v any) {
	if obj.Metadata == nil {
		obj.Metadata = map[string]any{}
	}
	obj.Metadata[key] = v
}

// AppendNoteBlocks appends each block, trimmed, to note after a blank
// line, unless it is empty or note already holds it as whole blocks
// between blank lines (byte for byte): a repeated send does not stack
// copies, and the note already stored is never rewritten. It returns
// the note and the blocks it appended.
func AppendNoteBlocks(note string, blocks ...string) (string, []string) {
	var added []string
	for _, b := range blocks {
		b = strings.TrimSpace(b)
		if b == "" || holdsNoteBlock(note, b) {
			continue
		}
		if note == "" {
			note = b
		} else {
			note += "\n\n" + b
		}
		added = append(added, b)
	}
	return note, added
}

func holdsNoteBlock(note, block string) bool {
	return note == block || strings.HasPrefix(note, block+"\n\n") || strings.HasSuffix(note, "\n\n"+block) ||
		strings.Contains(note, "\n\n"+block+"\n\n")
}

// NoteKeys seals a submission's note onto an encrypted object, and opens
// the note it holds, with the keys the object's capture was sealed with.
// Locator resolves a free-form encrypt scope (nil: such a scope cannot
// seal a note).
type NoteKeys struct {
	Provider keys.Provider
	Locator  keys.SpanLocator
}

// ApplySealed is Apply for an object that may be encrypted. On an
// encrypted object a non-empty note is sealed as the object's encrypt
// scope sealed its note at capture (whole, inline spans, or left in clear
// when the scope leaves the note out) and replaces the stored one; a note
// equal to the stored one, once opened, changes nothing. When the note
// cannot be sealed or the stored one opened (no key provider:
// keys.ErrUnavailable), it fails with obj unchanged: the note is never
// written in clear.
func (s Submission) ApplySealed(ctx context.Context, obj *storage.KnowledgeObject, k NoteKeys) ([]string, error) {
	if s.Note == "" || !obj.Encrypted {
		return s.Apply(obj), nil
	}
	note, changed, err := k.seal(ctx, obj, s.Note)
	if err != nil {
		return nil, fmt.Errorf("seal note: %w", err)
	}
	s.Note = ""
	fields := s.Apply(obj)
	if changed {
		obj.InboxNote = note
		fields = append([]string{"inbox_note"}, fields...)
	}
	return fields, nil
}

// seal returns note sealed for encrypted object obj, and whether it
// differs from the note obj holds.
func (k NoteKeys) seal(ctx context.Context, obj *storage.KnowledgeObject, note string) (string, bool, error) {
	fieldAAD := []byte("object:" + obj.ID + ":inbox_note")
	spanAAD := []byte("object:" + obj.ID + ":inbox_note:span")
	cur, err := keys.DecryptFieldOrSpans(ctx, k.Provider, obj.InboxNote, fieldAAD, spanAAD)
	if err != nil {
		return "", false, fmt.Errorf("open stored note: %w", err)
	}
	if cur == note {
		return "", false, nil
	}
	plan := keys.ClassifyEncryptScope(obj.EncryptScope)
	var sealed string
	switch {
	case plan.WholeContent || plan.InboxNote:
		sealed, err = keys.SealFieldText(ctx, k.Provider, note, fieldAAD)
	case !plan.RawContent && (len(plan.Patterns) > 0 || plan.NeedsLLM):
		sealed, _, err = keys.SealSelectiveText(ctx, k.Provider, note, obj.EncryptScope, spanAAD, plan, k.Locator)
	default:
		// The scope leaves the note out, as at capture.
		sealed = note
	}
	if err != nil {
		return "", false, err
	}
	return sealed, true, nil
}

func unionTags(have, add []storage.Tag) ([]storage.Tag, bool) {
	out := storage.MergeTags(have, add)
	if len(out) == len(have) {
		return have, false
	}
	return out, true
}

func unionMentions(have, add []uri.URI) ([]uri.URI, bool) {
	seen := make(map[string]bool, len(have))
	for _, m := range have {
		seen[m.String()] = true
	}
	out, grew := have, false
	for _, m := range add {
		if k := m.String(); !seen[k] {
			seen[k] = true
			out = append(out[:len(out):len(out)], m)
			grew = true
		}
	}
	return out, grew
}

// BodyReplacement is a re-submission under a stored source key that
// carries a body: the new content, the caller's submission, and how the
// replaced body is derived.
type BodyReplacement struct {
	// Content is the new body, decoded.
	Content string
	// Raw replaces the body without analysis: the derived output is
	// cleared. Otherwise Pipeline names the pipeline the new body is
	// derived with ("" keeps the stored one).
	Raw      bool
	Pipeline string
	// Submission is applied as on any re-submission.
	Submission Submission
	// Ambient is the submission's ambient-capture context, landed on the
	// object as on a capture (ApplyAmbient); nil changes nothing.
	Ambient *storage.AmbientContext
	// NoFanOut skips the post-write fan-out enrichment (--no-fanout).
	NoFanOut bool
	// Encrypt reports that the submission asked for per-capture
	// encryption, which a replaced body does not take: it is refused.
	Encrypt bool
	// ExpiresAt, when set, replaces the stored expiry with ExpiryScope.
	ExpiresAt   *time.Time
	ExpiryScope string
}

// ReplaceOutcome is what a BodyReplacement did to the stored object.
type ReplaceOutcome int

const (
	// BodyKept: the body was not replaced. The content is the stored
	// body, binary content under Raw, or the stored body is encrypted and
	// is never replaced. ReplaceBody applied the submission (note, data,
	// hints, mentions) and reinforced the object, on the row it loaded:
	// callers must not write it again.
	BodyKept ReplaceOutcome = iota
	// BodyReplaced: the new content replaced the body and the object was
	// derived from it (or, Raw, stored as a raw capture of it).
	BodyReplaced
	// NotABody: the pipeline fetches its content, stages the items of a
	// container, or reads the source file: the submitted content is not
	// the object's body. Nothing was written; the caller runs the
	// pipeline as for any keyed re-submission.
	NotABody
)
