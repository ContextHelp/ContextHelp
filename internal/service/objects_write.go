package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/mentions"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
	uri "hop.top/cite/scheme"
)

// ObjectPatch is a partial update of an object's editable metadata
// (PATCH /api/v1/objects/{id}). A nil field is left as it is; a non-nil
// empty list clears tags or mentions.
type ObjectPatch struct {
	Type    *string `json:"type,omitempty"`
	Subtype *string `json:"subtype,omitempty"`
	// Title replaces the object's summaries with this one: the first
	// summary is what list and show print as the title.
	Title *string `json:"title,omitempty"`
	// Summary replaces the first summary and keeps the others.
	Summary *string `json:"summary,omitempty"`
	// Tags replaces the tags with these labels. A label already on the
	// object keeps its source and weight; a new label is marked "manual".
	Tags *[]string `json:"tags,omitempty"`
	// Mentions replaces the mentions, each "@ns.slug" or a
	// ctxt://entity/... URI.
	Mentions *[]string `json:"mentions,omitempty"`
	// Stance sets the stance (one of storage.Stances); null clears it.
	// A change is kept in the stance history.
	Stance storage.OptionalStance `json:"stance,omitzero"`
	// Note replaces the object's note (the capture note); "" clears it.
	// Owner-private, and refused on an encrypted object.
	Note *string `json:"note,omitempty"`
	// HighlightColor sets the colour a highlight (an object carrying an
	// anchor) is painted in, one of storage.HighlightColors; null clears
	// it. Owner-private.
	HighlightColor storage.OptionalHighlightColor `json:"highlight_color,omitzero"`
	// IfVersion, when positive, applies the patch only while the object's
	// version is still IfVersion (the If-Match header); otherwise
	// *VersionMismatchError and nothing is written.
	IfVersion int64 `json:"-"`
}

// VersionMismatchError is a conditional patch (ObjectPatch.IfVersion)
// refused because the object is at another version. It wraps
// storage.ErrObjectChanged. Only the owner conditions a patch on the
// version, so Current is always the owner's to read.
type VersionMismatchError struct {
	ID      string
	Want    int64
	Current int64
}

func (e *VersionMismatchError) Error() string {
	return fmt.Sprintf("object %s is at version %d, not %d", e.ID, e.Current, e.Want)
}

func (e *VersionMismatchError) Unwrap() error { return storage.ErrObjectChanged }

var (
	// ErrInvalidPatch is a patch that cannot be applied.
	ErrInvalidPatch = errors.New("invalid object patch")
	// ErrInvalidMention is a mention that does not parse.
	ErrInvalidMention = errors.New("invalid mention")
)

// PatchObject applies p to the object id and stores it, bumping
// updated_at: every field it sets in one store write
// (storage.ObjectStore.Patch), so a hold or a version check refuses all
// of it or none. storage.ErrNotFound when the object is missing;
// ErrInvalidPatch or ErrInvalidMention when p cannot be applied (a note
// on an encrypted object, a colour on an object without an anchor), and
// ErrOwnerOnlyField when a restricted principal sets the stance, the
// note or the highlight colour, or conditions the patch on the version
// (IfVersion), all owner-private; in every case nothing is written.
func (s *Service) PatchObject(ctx context.Context, id string, p ObjectPatch) (*storage.KnowledgeObject, error) {
	c, err := checkPatch(ctx, p)
	if err != nil {
		return nil, err
	}

	// The caller's copy: a hidden object is storage.ErrNotFound.
	seen, err := s.Store(ctx).Objects().Get(ctx, id)
	if err != nil {
		return nil, err
	}
	// The stored row, refs and all, is what the patch lands on: the
	// patch touches no content, so no blob is put or left unreferenced
	// by it.
	obj, drv, err := s.writeTarget(ctx, seen)
	if err != nil {
		return nil, fmt.Errorf("patch object: %w", err)
	}
	if err := checkPatchTarget(obj, p); err != nil {
		return nil, err
	}
	w, changed, err := s.patchWrite(ctx, obj, p, c, time.Now().UTC().Truncate(time.Second))
	if err != nil {
		return nil, err
	}
	uctx, ev := s.announce(ctx, events.TopicObjectUpdated, "service.objects", id, events.ObjectUpdatedPayload{
		ObjectID: id, Type: obj.Type, Fields: changed,
	})
	res, err := drv.Objects().Patch(uctx, id, w)
	if err != nil {
		return nil, s.versionMismatch(ctx, id, p.IfVersion, err)
	}
	if res.Written {
		s.publish(ctx, ev)
	}
	if p.Mentions != nil {
		if err := s.patchMentions(ctx, obj); err != nil {
			return nil, err
		}
	}
	return s.GetObject(ctx, id)
}

// checkedPatch is an ObjectPatch checked before the object is read:
// whether it sets any field written with the row (metadata), and its
// tags and mentions parsed.
type checkedPatch struct {
	metadata bool
	labels   []string
	mentions []uri.URI
}

// checkPatch checks p against the caller of ctx before anything is
// read: it sets a field, sets no owner-only field for a restricted
// caller, sets title or summary but not both, and its tags and
// mentions parse.
func checkPatch(ctx context.Context, p ObjectPatch) (checkedPatch, error) {
	fields := p
	fields.IfVersion, fields.Stance, fields.HighlightColor = 0, storage.OptionalStance{}, storage.OptionalHighlightColor{}
	c := checkedPatch{metadata: fields != (ObjectPatch{})}
	if !c.metadata && !p.Stance.Set && !p.HighlightColor.Set {
		return c, fmt.Errorf("%w: no field to update; send type, subtype, title, summary, tags, mentions, stance, note or highlight_color", ErrInvalidPatch)
	}
	if err := refuseRestrictedStance(ctx, p.Stance.Set); err != nil {
		return c, err
	}
	if err := refuseRestrictedOwnerFields(ctx, p.Note != nil, p.HighlightColor.Set, p.IfVersion > 0); err != nil {
		return c, err
	}
	if p.Title != nil && p.Summary != nil {
		return c, fmt.Errorf("%w: title and summary both set the first summary; send one", ErrInvalidPatch)
	}
	var err error
	if c.mentions, err = parsePatchMentions(p.Mentions); err != nil {
		return c, err
	}
	if c.labels, err = parsePatchTags(p.Tags); err != nil {
		return c, err
	}
	return c, nil
}

// checkPatchTarget checks p against obj, the row it lands on: no note
// on an encrypted object, no highlight colour on an object without an
// anchor.
func checkPatchTarget(obj *storage.KnowledgeObject, p ObjectPatch) error {
	if p.Note != nil && obj.Encrypted {
		return fmt.Errorf("%w: object %s is encrypted; its note is sealed with it and is not edited", ErrInvalidPatch, obj.ID)
	}
	if p.HighlightColor.Value != nil {
		if _, ok := storage.AnchorOf(obj.Metadata); !ok {
			return fmt.Errorf("%w: highlight_color: object %s is not a highlight (it carries no anchor)", ErrInvalidPatch, obj.ID)
		}
	}
	return nil
}

// patchWrite applies p to obj at at and returns the store write and the
// fields its event names: the stance and the highlight colour by name,
// none when the whole row is written (as UpdateObject's event).
func (s *Service) patchWrite(ctx context.Context, obj *storage.KnowledgeObject, p ObjectPatch, c checkedPatch, at time.Time) (storage.ObjectPatchWrite, []string, error) {
	w := storage.ObjectPatchWrite{IfVersion: p.IfVersion}
	if c.metadata {
		applyPatchMetadata(obj, p, c.labels, c.mentions, at)
		var err error
		if w.Object, err = s.storable(ctx, obj); err != nil {
			return w, nil, err
		}
	}
	var changed []string
	if p.Stance.Set {
		w.Stance = &storage.StanceUpdate{Next: p.Stance.Value, By: actingPrincipal(ctx), At: at}
		changed = append(changed, "stance")
	}
	if p.HighlightColor.Set {
		w.HighlightColor = &storage.HighlightColorUpdate{Next: p.HighlightColor.Value, At: at}
		changed = append(changed, "highlight_color")
	}
	if c.metadata {
		// The whole row is written: the event names no field.
		changed = nil
	}
	return w, changed, nil
}

// writeTarget is the row a write of seen, an object as the caller of
// ctx read it, lands on, and the driver to write it through. For the
// owner both are its own: seen is the row. A restricted caller's copy
// is rendered (masked text, hidden fields left out, no owner note, no
// sealing fields or content hash), so written back it would replace
// the row with the projection: its write lands on the stored row, read
// unscoped, onto which it applies only the fields it sets, and goes
// through the unscoped driver (the scoped one refuses a rendered
// write-back). Nothing of the row reaches the caller; the caller has
// read seen, so the object is one it sees.
func (s *Service) writeTarget(ctx context.Context, seen *storage.KnowledgeObject) (*storage.KnowledgeObject, storage.StorageDriver, error) {
	if err := s.refuseAuthorityRow(ctx, seen); err != nil {
		return nil, nil, err
	}
	if !restrictedCaller(ctx) {
		return seen, s.Store(ctx), nil
	}
	row, err := s.store.Objects().Get(ctx, seen.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("load stored row of %s: %w", seen.ID, err)
	}
	return row, s.store, nil
}

// rowDriver is the driver a write built on the stored row (writeTarget)
// goes through: the caller's own for the owner, the unscoped one for a
// restricted caller. Never for a write of a copy the caller read.
func (s *Service) rowDriver(ctx context.Context) storage.StorageDriver {
	if restrictedCaller(ctx) {
		return s.store
	}
	return s.Store(ctx)
}

// refuseRestrictedOwnerFields fails with an *OwnerOnlyFieldError
// (ErrOwnerOnlyField) naming the field when the caller of ctx is not
// the owner (ownerOf: a restricted principal, or a context no viewer
// was attached to, as the scoped store sees it) and sets the note or
// the highlight colour, or conditions its write on the version: all
// three are the owner's. A condition on the version reads it (a
// refusal or not tells it), so the refusal names no version, whichever
// the caller sent.
func refuseRestrictedOwnerFields(ctx context.Context, note, color, version bool) error {
	if !note && !color && !version {
		return nil
	}
	if ownerOf(ctx) {
		return nil
	}
	switch {
	case note:
		return &OwnerOnlyFieldError{Field: "note"}
	case color:
		return &OwnerOnlyFieldError{Field: "highlight_color"}
	default:
		return &OwnerOnlyFieldError{Field: "version"}
	}
}

// versionMismatch turns err, a conditional write refused with
// storage.ErrObjectChanged, into a *VersionMismatchError naming the
// object's version now; any other err is returned as is.
func (s *Service) versionMismatch(ctx context.Context, id string, want int64, err error) error {
	if want <= 0 || !errors.Is(err, storage.ErrObjectChanged) {
		return err
	}
	cur, gerr := s.Store(ctx).Objects().Get(ctx, id)
	if gerr != nil {
		return err
	}
	return &VersionMismatchError{ID: id, Want: want, Current: cur.Version}
}

// actingPrincipal is the principal a change by the caller of ctx is
// recorded under: the authenticated principal, else the viewer's.
func actingPrincipal(ctx context.Context) string {
	if p, ok := authn.FromContext(ctx); ok && p.ID != "" {
		return p.ID
	}
	principal, _ := submittingPrincipal(ctx)
	return principal
}

// applyPatchMetadata applies the metadata fields of p (all but the
// stance and the colour) to obj, as just loaded, stamping updated_at
// at.
func applyPatchMetadata(obj *storage.KnowledgeObject, p ObjectPatch, labels []string, ms []uri.URI, at time.Time) {
	if p.Type != nil {
		obj.Type = *p.Type
	}
	if p.Subtype != nil {
		obj.Subtype = *p.Subtype
	}
	if p.Title != nil {
		obj.Summaries = []string{*p.Title}
	}
	if p.Summary != nil {
		if len(obj.Summaries) > 0 {
			obj.Summaries[0] = *p.Summary
		} else {
			obj.Summaries = []string{*p.Summary}
		}
	}
	if p.Tags != nil {
		obj.Tags = patchTags(obj.Tags, labels)
	}
	if p.Mentions != nil {
		obj.Mentions = ms
	}
	if p.Note != nil {
		obj.InboxNote = *p.Note
	}
	obj.UpdatedAt = at
}

// parsePatchTags resolves a patch's tags by the tag rule (taglabel.Parse).
// A refused tag fails the patch; so does a list that is not empty but
// names no tag (["#"], ["+"]), which would otherwise clear every tag. An
// empty list ([]) is the one way to clear them.
func parsePatchTags(tags *[]string) ([]string, error) {
	if tags == nil {
		return nil, nil
	}
	labels, err := taglabel.Parse(*tags)
	if err != nil {
		return nil, fmt.Errorf("%w: tags: %w", ErrInvalidPatch, err)
	}
	if len(labels) == 0 && len(*tags) > 0 {
		return nil, fmt.Errorf("%w: tags name no tag; send [] to clear every tag", ErrInvalidPatch)
	}
	return labels, nil
}

// patchTags replaces stored with labels, already resolved by the tag rule
// (parsePatchTags). A label matching a stored one case-insensitively
// (taglabel.MatchKey) keeps the stored tag, its spelling, source and weight; a
// new label is marked manual.
func patchTags(stored []storage.Tag, labels []string) []storage.Tag {
	existing := make(map[string]storage.Tag, len(stored))
	for _, t := range stored {
		if _, ok := existing[taglabel.MatchKey(t.Label)]; !ok {
			existing[taglabel.MatchKey(t.Label)] = t
		}
	}
	tags := make([]storage.Tag, 0, len(labels))
	for _, label := range labels {
		if kept, ok := existing[taglabel.MatchKey(label)]; ok {
			tags = append(tags, kept)
			continue
		}
		tags = append(tags, storage.Tag{Label: label, Source: "manual"})
	}
	return tags
}

// ReprocessObject enqueues a job that re-runs step on the object id
// (see jobs.Reprocessor). storage.ErrNotFound when the object is
// missing; jobs.ErrUnknownReprocessStep for a step outside
// jobs.ReprocessSteps.
func (s *Service) ReprocessObject(ctx context.Context, id, step string) (*storage.Job, error) {
	t, err := s.admitLookup(ctx, pathReprocess)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(jobs.ReprocessSteps, step) {
		return nil, fmt.Errorf("step %q: %w", step, jobs.ErrUnknownReprocessStep)
	}
	obj, err := s.Store(ctx).Objects().Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.refuseAuthorityRow(ctx, obj); err != nil {
		return nil, err
	}
	return s.enqueueReprocessAdmitted(ctx, t, id, step)
}

// parsePatchMentions parses the mentions of a patch; nil when the patch
// sets none, ErrInvalidMention for one that does not parse.
func parsePatchMentions(raw *[]string) ([]uri.URI, error) {
	if raw == nil {
		return nil, nil
	}
	ms := make([]uri.URI, 0, len(*raw))
	for _, m := range *raw {
		u, ok := mentions.Parse(strings.TrimSpace(m))
		if !ok {
			return nil, fmt.Errorf("%w %q: want @namespace.slug or ctxt://entity/<namespace>/<slug>", ErrInvalidMention, m)
		}
		ms = append(ms, u)
	}
	return ms, nil
}

// patchMentions persists the mentions a patch set on obj: thin entity
// rows and missing edges for each, and no edge for a mention the patch
// dropped that the caller's mentions field had made.
func (s *Service) patchMentions(ctx context.Context, obj *storage.KnowledgeObject) error {
	if err := s.writeUserMentionEdges(ctx, obj); err != nil {
		return fmt.Errorf("patch object: mentions: %w", err)
	}
	if err := s.dropUserMentionEdges(ctx, obj); err != nil {
		return fmt.Errorf("patch object: mentions: %w", err)
	}
	return nil
}

// dropUserMentionEdges deletes, in both directions, the mention edges of
// obj that name an entity no longer in obj.Mentions and that came from
// the mentions field as the caller asserted it (source_field
// MentionSourceMentions). An edge extracted from the object's text stays:
// the text still holds the mention. The entity rows stay too.
func (s *Service) dropUserMentionEdges(ctx context.Context, obj *storage.KnowledgeObject) error {
	kept := make(map[string]bool, len(obj.Mentions))
	for _, m := range obj.Mentions {
		kept[storage.MentionTarget(m)] = true
	}
	edges, err := s.Store(ctx).Edges().ListFrom(ctx, storage.EdgeEndpointObject, obj.ID)
	if err != nil {
		return fmt.Errorf("list mention edges: %w", err)
	}
	drop := make([]storage.EdgeMatch, 0, 2*len(edges))
	for _, e := range edges {
		if e.EdgeType != storage.EdgeTypeMentions || e.ToType != storage.EdgeEndpointEntity || kept[e.ToID] {
			continue
		}
		if field, _ := e.Metadata[storage.ProvenanceSourceField].(string); field != storage.MentionSourceMentions {
			continue
		}
		drop = append(drop, storage.EdgeMatch{
			FromType: storage.EdgeEndpointObject, FromID: obj.ID,
			ToType: storage.EdgeEndpointEntity, ToID: e.ToID,
			EdgeTypes: []string{storage.EdgeTypeMentions},
		}, storage.EdgeMatch{
			FromType: storage.EdgeEndpointEntity, FromID: e.ToID,
			ToType: storage.EdgeEndpointObject, ToID: obj.ID,
			EdgeTypes: []string{storage.EdgeTypeMentionedIn},
		})
	}
	if len(drop) == 0 {
		return nil
	}
	if _, err := s.Store(ctx).Edges().DeleteMatching(ctx, drop); err != nil {
		return fmt.Errorf("delete dropped mention edges: %w", err)
	}
	return nil
}
