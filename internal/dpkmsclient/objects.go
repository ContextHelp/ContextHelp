package dpkmsclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/tagfilter"
)

// objectPath is /api/v1/objects/{id}, with id escaped.
func objectPath(id string) string { return "/api/v1/objects/" + url.PathEscape(id) }

// GetObject returns one object (GET /api/v1/objects/{id}). A missing
// object is a NOT_FOUND error (exit 3).
func (c *Client) GetObject(ctx context.Context, id string) (*storage.KnowledgeObject, error) {
	var obj storage.KnowledgeObject
	if err := c.Get(ctx, objectPath(id), nil, &obj); err != nil {
		return nil, err
	}
	return &obj, nil
}

// ObjectFilter selects objects for ListObjects (GET /api/v1/objects) and
// ObjectFacets (GET /api/v1/objects/facets). Empty fields do not filter;
// dpkms validates every value and answers a malformed one with 400
// (USAGE, exit 2). The API documents each parameter.
type ObjectFilter struct {
	Type    string
	Subtype string
	// Tagged selects by tag (internal/tagfilter): one of, or every
	// required one; optional tags rank higher. The zero value selects
	// all.
	Tagged    tagfilter.Filter
	Mention   string
	Pipeline  string
	SourceKey string
	// Status is active (the API's default when empty), inbox, discarded,
	// raw or all.
	Status string
	// Since and Until bound created_at, half-open (since <= created <
	// until): an RFC 3339 timestamp or a YYYY-MM-DD date, a UTC day; a date
	// Until is the start of the next day.
	Since string
	Until string
	// MetaType, Topic, Person and SourceType match the object's
	// metadata type, topics, people and source_type.
	MetaType   string
	Topic      string
	Person     string
	SourceType string
	// MentionedSince and MentionedUntil bound metadata.dates_mentioned:
	// YYYY-MM-DD dates.
	MentionedSince string
	MentionedUntil string
	// Limit caps the page; 0 returns every match. ListObjects only.
	Limit  int
	Offset int
	// Sort is created_at (the default), updated_at or stance (the
	// owner's only); Dir is desc (the default) or asc, except under
	// stance: agree first unless desc. ListObjects only.
	Sort string
	Dir  string
	// ChangedAfter, when non-nil, lists by change order: objects whose
	// change sequence is past it, oldest change first, paged by the
	// NextChangedAfter of ListObjectChanges. It excludes Sort, Dir and
	// Offset (dpkms answers the combination with 400). ListObjectChanges
	// only; 0 starts from the first change.
	ChangedAfter *int64
}

// filterQuery encodes the selecting fields, the parameters both
// GET /objects and GET /objects/facets take.
func (f ObjectFilter) filterQuery() url.Values {
	q := url.Values{}
	for k, v := range map[string]string{
		"type": f.Type, "subtype": f.Subtype, "tagged": f.Tagged.String(), "mention": f.Mention,
		"pipeline": f.Pipeline, "source_key": f.SourceKey, "status": f.Status, "since": f.Since, "until": f.Until,
		"meta_type": f.MetaType, "topic": f.Topic, "person": f.Person, "source_type": f.SourceType,
		"mentioned_since": f.MentionedSince, "mentioned_until": f.MentionedUntil,
	} {
		if v != "" {
			q.Set(k, v)
		}
	}
	return q
}

// query encodes the filter plus the page, for GET /objects.
func (f ObjectFilter) query() url.Values {
	q := f.filterQuery()
	q.Set("limit", strconv.Itoa(f.Limit))
	for k, v := range map[string]string{"sort": f.Sort, "dir": f.Dir} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if f.Offset > 0 {
		q.Set("offset", strconv.Itoa(f.Offset))
	}
	if f.ChangedAfter != nil {
		q.Set("changed_after", strconv.FormatInt(*f.ChangedAfter, 10))
	}
	return q
}

// ListObjects returns one page of the objects f matches and the total
// match count.
func (c *Client) ListObjects(ctx context.Context, f ObjectFilter) ([]*storage.KnowledgeObject, int, error) {
	var out struct {
		Data  []*storage.KnowledgeObject `json:"data"`
		Total int                        `json:"total"`
	}
	if err := c.Get(ctx, "/api/v1/objects", f.query(), &out); err != nil {
		return nil, 0, err
	}
	return out.Data, out.Total, nil
}

// ObjectChanges is one page of a change-order list.
type ObjectChanges struct {
	Objects []*storage.KnowledgeObject
	// Total counts every change past the request's cursor that the
	// filter matches, not just this page.
	Total int
	// NextChangedAfter is the ChangedAfter of the next page: the last
	// object's change sequence, or the request's own when the page is
	// empty. Keep it to resume where this page ended.
	NextChangedAfter int64
}

// ListObjectChanges returns one page of the objects f.ChangedAfter
// selects, in change order (GET /api/v1/objects?changed_after=N). It is
// ListObjects for a caller that follows changes: an object updated
// since the cursor lists again, whatever its timestamps say. A nil
// f.ChangedAfter lists from the first change.
func (c *Client) ListObjectChanges(ctx context.Context, f ObjectFilter) (ObjectChanges, error) {
	if f.ChangedAfter == nil {
		var zero int64
		f.ChangedAfter = &zero
	}
	var out struct {
		Data  []*storage.KnowledgeObject `json:"data"`
		Total int                        `json:"total"`
		Next  int64                      `json:"next_changed_after"`
	}
	if err := c.Get(ctx, "/api/v1/objects", f.query(), &out); err != nil {
		return ObjectChanges{}, err
	}
	return ObjectChanges{Objects: out.Data, Total: out.Total, NextChangedAfter: out.Next}, nil
}

// ObjectPatch is the body of PATCH /api/v1/objects/{id}. It mirrors the
// patch the dpkms handler decodes, field for field on the wire; a test
// holds the two in step. A nil field is left as it is; a non-nil empty
// list clears tags or mentions. Title and Summary both set the first
// summary, so dpkms refuses a patch with both.
type ObjectPatch struct {
	Type    *string `json:"type,omitempty"`
	Subtype *string `json:"subtype,omitempty"`
	// Title replaces the summaries with this one.
	Title *string `json:"title,omitempty"`
	// Summary replaces the first summary and keeps the others.
	Summary *string `json:"summary,omitempty"`
	// Tags replaces the tags with these labels.
	Tags *[]string `json:"tags,omitempty"`
	// Mentions replaces the mentions: "@ns.slug" or ctxt://entity/... URIs.
	Mentions *[]string `json:"mentions,omitempty"`
	// Stance sets the stance; Set with a nil Value clears it.
	Stance storage.OptionalStance `json:"stance,omitzero"`
	// Note replaces the note; "" clears it.
	Note *string `json:"note,omitempty"`
	// HighlightColor sets a highlight's colour; Set with a nil Value
	// clears it.
	HighlightColor storage.OptionalHighlightColor `json:"highlight_color,omitzero"`
	// IfVersion, when positive, applies the patch only while the object
	// is still at that version (sent as If-Match); otherwise dpkms
	// answers 412 (CONFLICT, exit 4) and writes nothing.
	IfVersion int64 `json:"-"`
}

// UpdateObject applies p to the object id and returns the stored result
// (PATCH /api/v1/objects/{id}, scope write:objects).
func (c *Client) UpdateObject(ctx context.Context, id string, p ObjectPatch) (*storage.KnowledgeObject, error) {
	r := Request{Method: http.MethodPatch, Path: objectPath(id), Body: p}
	if p.IfVersion > 0 {
		r.Header = http.Header{"If-Match": {strconv.Quote(strconv.FormatInt(p.IfVersion, 10))}}
	}
	var obj storage.KnowledgeObject
	if err := c.Do(ctx, r, &obj); err != nil {
		return nil, err
	}
	return &obj, nil
}

// SetPageNote replaces the set note of the page at source (its
// canonical URL) with note, "" clearing it (PATCH
// /api/v1/captures/note, scope write:objects), and returns the served
// body: {"source", "note", "version"} as stored. ifVersion, when
// positive, applies the write only while the note is still at that
// version (sent as If-Match); otherwise dpkms answers
// PRECONDITION_FAILED (exit 4). The set note is the owner's: any other
// principal gets an OWNER_ONLY_FIELD error (exit 5); a page with no
// highlight is a NOT_FOUND error (exit 3); a page under an active hold,
// hold_in_force (exit 4); a sealed set note while the instance's key is
// unavailable, KEY_UNAVAILABLE (exit 70).
func (c *Client) SetPageNote(ctx context.Context, source, note string, ifVersion int64) (json.RawMessage, error) {
	var raw json.RawMessage
	r := Request{Method: http.MethodPatch, Path: "/api/v1/captures/note", Body: map[string]string{"source": source, "note": note}}
	if ifVersion > 0 {
		r.Header = http.Header{"If-Match": {strconv.Quote(strconv.FormatInt(ifVersion, 10))}}
	}
	if err := c.Do(ctx, r, &raw); err != nil {
		return nil, err
	}
	return raw, nil
}

// DeleteObject deletes the object id and its edges (DELETE
// /api/v1/objects/{id}, scope delete:objects, which only admin tokens
// hold). A missing object is a NOT_FOUND error (exit 3).
func (c *Client) DeleteObject(ctx context.Context, id string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: objectPath(id)}, nil)
}

// EraseResult is the response of DELETE /api/v1/objects/by-source.
type EraseResult struct {
	SourceKey         string   `json:"source_key"`
	MatchedIDs        []string `json:"matched_ids"`
	DeletedIDs        []string `json:"deleted_ids"`
	DerivedDeletedIDs []string `json:"derived_deleted_ids,omitempty"`
	ScrubbedPages     int      `json:"scrubbed_pages"`
	DeletedPages      int      `json:"deleted_pages"`
	// PageNotesDeleted counts the set note rows erased with the pages
	// of the erased highlights.
	PageNotesDeleted   int  `json:"page_notes_deleted"`
	ScrubbedTopicIndex bool `json:"scrubbed_topic_index"`
	TombstoneWritten   bool `json:"tombstone_written"`
}

// DeleteBySource erases all objects with sourceKey and their derived data
// (DELETE /api/v1/objects/by-source, scope delete:objects).
func (c *Client) DeleteBySource(ctx context.Context, sourceKey string, tombstone bool) (*EraseResult, error) {
	q := url.Values{}
	q.Set("source_key", sourceKey)
	if tombstone {
		q.Set("tombstone", "true")
	}
	var out EraseResult
	if err := c.Do(ctx, Request{Method: http.MethodDelete, Path: "/api/v1/objects/by-source", Query: q}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// EraseCheck is the response of GET /api/v1/objects/by-source/check.
type EraseCheck struct {
	SourceKey string `json:"source_key"`
	Erasable  bool   `json:"erasable"`
}

// CheckDeleteBySource reports, erasing nothing, whether DeleteBySource of
// sourceKey would be refused: nil when it would not, else the refusal
// the erasure itself answers (GET /api/v1/objects/by-source/check, scope
// delete:objects). The check is a read on its own path, so no server
// version erases on it. Only the check's own answer, erasable for
// sourceKey, reports nil: a server without the check (404 or 405) or
// any other 2xx body is a prerequisite error (exit 70), never a pass.
func (c *Client) CheckDeleteBySource(ctx context.Context, sourceKey string) error {
	const path = "/api/v1/objects/by-source/check"
	q := url.Values{}
	q.Set("source_key", sourceKey)
	var out EraseCheck
	err := c.Do(ctx, Request{Method: http.MethodGet, Path: path, Query: q}, &out)
	var re *RemoteError
	switch {
	case errors.As(err, &re) && (re.StatusCode == http.StatusNotFound || re.StatusCode == http.StatusMethodNotAllowed):
		return c.noEraseCheck(fmt.Errorf("dpkms at %s has no erasure check (%s answered %d)", c.shown, path, re.StatusCode))
	case err != nil:
		return err
	case !out.Erasable || out.SourceKey != sourceKey:
		return c.noEraseCheck(fmt.Errorf("dpkms at %s answered %s without the check's answer for %q", c.shown, path, sourceKey))
	}
	return nil
}

// noEraseCheck is the error of an instance that gave no erasure check
// answer: the preview names nothing and nothing was erased.
func (c *Client) noEraseCheck(err error) error {
	e := output.WrapError(err, output.CodePrerequisite, output.ExitPrerequisite)
	e.SuggestedFix = "upgrade the dpkms instance to a version with the erasure check; nothing was erased"
	return e
}

// ReprocessObject enqueues a dpkms job that re-runs one enrichment step
// on the object id with the instance's providers, and returns the job ID
// (POST /api/v1/objects/{id}/reprocess, scope write:objects). An unknown
// step is a USAGE error (exit 2).
func (c *Client) ReprocessObject(ctx context.Context, id, step string) (string, error) {
	var out struct {
		JobID string `json:"job_id"`
	}
	if err := c.Post(ctx, objectPath(id)+"/reprocess", map[string]string{"step": step}, &out); err != nil {
		return "", err
	}
	return out.JobID, nil
}
