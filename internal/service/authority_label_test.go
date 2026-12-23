package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const (
	labelRecordID  = "o-authority-record"
	labelRecordKey = "bos://core.documents/doc_record"
	labelParentID  = "o-plain-parent"
)

// seedAuthorityRecord stores one authority record (as the authority's
// feed does) and one plain object.
func seedAuthorityRecord(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	for _, o := range []*storage.KnowledgeObject{
		{ID: labelRecordID, Type: "document", Status: storage.ObjectStatusActive, RawContent: "engagement letter",
			TextContent: "engagement letter", Source: AuthoritySource, SourceKey: labelRecordKey, CreatedAt: now, UpdatedAt: now},
		{ID: labelParentID, Type: "note", Status: storage.ObjectStatusActive, RawContent: "a post",
			TextContent: "a post", Source: "https://example.com/post", CreatedAt: now, UpdatedAt: now},
	} {
		require.NoError(t, drv.Objects().Create(ownerCtx(), o))
	}
}

// labelledObjects lists the stored objects that carry the authority's
// source or an authority address.
func labelledObjects(t *testing.T, drv storage.StorageDriver) []string {
	t.Helper()
	all, _, err := drv.Objects().List(ownerCtx(), storage.ObjectFilter{Status: storage.ObjectStatusAll, Limit: 1000})
	require.NoError(t, err)
	var out []string
	for _, o := range all {
		if storage.AuthorityLabel(o.Source) || storage.AuthorityLabel(o.SourceKey) {
			out = append(out, o.ID)
		}
	}
	return out
}

// RunAuthorityLabel pins that only the access authority stores or
// changes an object labelled as one of its records (source "bos", or a
// bos:// source key): every create path refuses the label from any other
// caller with ErrNotAuthority and stores nothing, every change path
// refuses to touch an authority record, the authority itself passes,
// and values that only look alike are untouched.
func RunAuthorityLabel(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	fresh := func(t *testing.T) (*Service, storage.StorageDriver) {
		t.Helper()
		drv := newDriver(t)
		svc := New(drv, nil, nil, nil, "", nil)
		seedAuthorityRecord(t, drv)
		return svc, drv
	}

	t.Run("create paths refuse the authority's label", func(t *testing.T) {
		svc, drv := fresh(t)
		raw := func(r AnalyzeRequest) AnalyzeRequest {
			r.Content, r.Type, r.Raw = "forged record", "text", true
			return r
		}
		for name, req := range map[string]AnalyzeRequest{
			"analyze source":          raw(AnalyzeRequest{Source: "bos"}),
			"analyze padded source":   raw(AnalyzeRequest{Source: " BOS "}),
			"analyze source address":  raw(AnalyzeRequest{Source: "bos://core.documents/x"}),
			"analyze source key":      raw(AnalyzeRequest{SourceKey: labelRecordKey}),
			"analyze new source key":  raw(AnalyzeRequest{SourceKey: "BOS://core.documents/new"}),
			"analyze page source":     raw(AnalyzeRequest{PageSource: "bos://core.documents/page"}),
			"analyze url content":     {Content: "bos://core.documents/fetched", Type: "url"},
			"analyze job, source":     {Content: "forged record", Type: "text", Source: "bos"},
			"analyze job, source key": {Content: "forged record", Type: "text", SourceKey: labelRecordKey},
		} {
			_, err := svc.AnalyzeSubmission(ownerCtx(), req)
			require.ErrorIs(t, err, ErrNotAuthority, name)
			_, err = svc.SubmitAnalyze(ownerCtx(), req)
			require.ErrorIs(t, err, ErrNotAuthority, name+" (transport entry)")
		}
		_, err := svc.EnqueueSubmission(ownerCtx(), AnalyzeRequest{Content: "forged record", Type: "text", Source: "bos"})
		require.ErrorIs(t, err, ErrNotAuthority, "enqueue source")
		_, err = svc.EnqueueSubmission(ownerCtx(), AnalyzeRequest{Content: "forged record", Type: "text", SourceKey: labelRecordKey})
		require.ErrorIs(t, err, ErrNotAuthority, "enqueue source key")

		_, err = svc.CaptureToInbox(ownerCtx(), InboxCaptureRequest{Content: "forged record", Type: "text", Source: "bos"})
		require.ErrorIs(t, err, ErrNotAuthority, "inbox source")

		_, err = svc.SubmitCapture(ownerCtx(), CapturePageWire{URL: "https://example.com/a", Title: "a", Content: "forged",
			CaptureSubmissionWire: CaptureSubmissionWire{SourceKey: labelRecordKey}})
		require.ErrorIs(t, err, ErrNotAuthority, "capture page source key")
		_, err = svc.SubmitCapture(ownerCtx(), CapturePageWire{URL: "bos://core.documents/page", Title: "a", Content: "forged"})
		require.ErrorIs(t, err, ErrNotAuthority, "capture page url")
		_, err = svc.SubmitCapture(ownerCtx(), CaptureSelectionWire{URL: "bos://core.documents/page", Title: "a", Selection: "forged"})
		require.ErrorIs(t, err, ErrNotAuthority, "capture selection url")

		_, err = svc.CaptureItem(ownerCtx(), CaptureItemWire{Content: "forged", Source: "bos://core.documents/item",
			List: &ItemList{URL: "https://example.com/list"}})
		require.ErrorIs(t, err, ErrNotAuthority, "capture item source")
		_, err = svc.CaptureItem(ownerCtx(), CaptureItemWire{Content: "forged", List: &ItemList{URL: "bos://core.documents/list"}})
		require.ErrorIs(t, err, ErrNotAuthority, "capture item list url")

		_, err = svc.AddLateralCandidate(ownerCtx(), LateralCandidateRequest{ParentID: labelParentID, URL: "bos://core.documents/cand", IdentityKey: "cand-1"})
		require.ErrorIs(t, err, ErrNotAuthority, "lateral candidate url")

		// A batch answers per record: the record is failed, naming why.
		batch, err := svc.CreateBatch(ownerCtx(), "content,source\nforged record,bos\n", "csv")
		require.NoError(t, err, "batch")
		require.Equal(t, 1, batch.Failed, "batch record")
		require.Len(t, batch.Errors, 1)
		assert.Contains(t, batch.Errors[0].Error, ErrNotAuthority.Error())

		now := time.Now().UTC()
		for name, obj := range map[string]storage.KnowledgeObject{
			"federation source":     {ID: "o-fed-1", Type: "note", Status: storage.ObjectStatusActive, RawContent: "pushed", Source: "bos", CreatedAt: now, UpdatedAt: now},
			"federation source key": {ID: "o-fed-2", Type: "note", Status: storage.ObjectStatusActive, RawContent: "pushed", SourceKey: "bos://core.documents/pushed", CreatedAt: now, UpdatedAt: now},
		} {
			plain := storage.KnowledgeObject{ID: "o-fed-plain", Type: "note", Status: storage.ObjectStatusActive, RawContent: "plain", Source: "peer://x", CreatedAt: now, UpdatedAt: now}
			n, err := svc.FederationAccept(ownerCtx(), []storage.KnowledgeObject{plain, obj}, nil, nil)
			require.ErrorIs(t, err, ErrNotAuthority, name)
			assert.Zero(t, n, name)
			_, err = drv.Objects().Get(ownerCtx(), "o-fed-plain")
			require.ErrorIs(t, err, storage.ErrNotFound, name+": a refused push stores nothing")
		}

		assert.Equal(t, []string{labelRecordID}, labelledObjects(t, drv), "no object took the authority's label")
	})

	t.Run("change paths refuse to touch an authority record", func(t *testing.T) {
		svc, drv := fresh(t)
		before, err := drv.Objects().Get(ownerCtx(), labelRecordID)
		require.NoError(t, err)
		title := "renamed"
		_, err = svc.PatchObject(ownerCtx(), labelRecordID, ObjectPatch{Title: &title})
		require.ErrorIs(t, err, ErrNotAuthority, "patch")
		_, err = svc.ReplaceBody(ownerCtx(), labelRecordID, storageutil.BodyReplacement{Content: "rewritten", Raw: true})
		require.ErrorIs(t, err, ErrNotAuthority, "replace body")
		_, err = svc.ClassifyObject(ownerCtx(), labelRecordID, []string{"contract"}, nil)
		require.ErrorIs(t, err, ErrNotAuthority, "classify")
		require.ErrorIs(t, svc.SetObjectReminder(ownerCtx(), labelRecordID, time.Now().Add(time.Hour)), ErrNotAuthority, "set reminder")
		require.ErrorIs(t, svc.ClearObjectReminder(ownerCtx(), labelRecordID), ErrNotAuthority, "clear reminder")
		require.ErrorIs(t, svc.SetObjectExpiry(ownerCtx(), labelRecordID, time.Now().Add(time.Hour), ""), ErrNotAuthority, "set expiry")
		require.ErrorIs(t, svc.ClearObjectExpiry(ownerCtx(), labelRecordID), ErrNotAuthority, "clear expiry")
		_, err = svc.ReprocessObject(ownerCtx(), labelRecordID, jobs.ReprocessSteps[0])
		require.ErrorIs(t, err, ErrNotAuthority, "reprocess")

		got, err := drv.Objects().Get(ownerCtx(), labelRecordID)
		require.NoError(t, err)
		assert.Equal(t, "engagement letter", got.RawContent)
		assert.Equal(t, before.Version, got.Version, "the record is unchanged")
		assert.Empty(t, got.Classes)
		assert.Nil(t, got.RemindAt)
		assert.Nil(t, got.ExpiresAt)
	})

	t.Run("deleting an authority record is a change only the authority makes", func(t *testing.T) {
		for name, newSvc := range map[string]func(*testing.T, storage.StorageDriver) *Service{
			"bound":   newBoundService,
			"unbound": func(_ *testing.T, drv storage.StorageDriver) *Service { return New(drv, nil, nil, nil, "", nil) },
		} {
			t.Run(name, func(t *testing.T) {
				drv := newDriver(t)
				svc := newSvc(t, drv)
				seedAuthorityRecord(t, drv)
				require.ErrorIs(t, svc.DeleteObject(ownerCtx(), labelRecordID), ErrNotAuthority, "no hold")
				_, err := svc.DeleteObjectOrphans(ownerCtx(), labelRecordID)
				require.ErrorIs(t, err, ErrNotAuthority, "no hold, orphans entry")

				for _, src := range []string{"operator", AuthoritySource} {
					_, err := drv.Holds().Place(ownerCtx(), &storage.ObjectHold{
						ObjectID: labelRecordID, HoldID: "h-" + src, Source: src, Reason: "review",
						PlacedBy: src, PlacedAt: time.Now().UTC(),
					})
					require.NoError(t, err)
					err = svc.DeleteObject(ownerCtx(), labelRecordID)
					require.ErrorIs(t, err, ErrNotAuthority, "held under "+src)
					assert.NotErrorIs(t, err, storage.ErrObjectHeld, "answered as the authority's record, hold or no hold")
				}
				_, err = drv.Objects().Get(ownerCtx(), labelRecordID)
				require.NoError(t, err, "the record is not deleted")

				// Erasure by key agrees: refused, bound or not.
				_, err = svc.EraseBySourceKey(ownerCtx(), EraseBySourceOptions{SourceKey: labelRecordKey})
				require.ErrorIs(t, err, ErrNotAuthority, "erase by key")
				assert.Equal(t, []string{labelRecordID}, labelledObjects(t, drv))

				require.NoError(t, svc.DeleteObject(ownerCtx(), labelParentID), "a plain object is deleted as before")
			})
		}
	})

	t.Run("the authority deletes its record", func(t *testing.T) {
		svc, drv := fresh(t)
		require.NoError(t, svc.DeleteObject(WithAuthority(ownerCtx()), labelRecordID))
		_, err := drv.Objects().Get(ownerCtx(), labelRecordID)
		require.ErrorIs(t, err, storage.ErrNotFound)
	})

	t.Run("an operator erasure whose derived objects hold an authority record erases nothing", func(t *testing.T) {
		svc, drv := fresh(t)
		const parentKey, keyedID = "https://example.com/keyed-post", "o-keyed-parent"
		now := time.Now().UTC().Truncate(time.Second)
		require.NoError(t, drv.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
			ID: keyedID, Type: "note", Status: storage.ObjectStatusActive, RawContent: "a keyed post",
			TextContent: "a keyed post", Source: parentKey, SourceKey: parentKey, CreatedAt: now, UpdatedAt: now,
		}))
		require.NoError(t, drv.Edges().Create(ownerCtx(), &storage.Edge{
			ID: "e-derived-record", FromType: "object", FromID: labelRecordID, ToType: "object", ToID: keyedID,
			EdgeType: "derives_from", Weight: 1, CreatedAt: now,
		}))
		require.ErrorIs(t, svc.CheckEraseBySourceKey(ownerCtx(), parentKey), ErrNotAuthority, "the check agrees with the run")
		_, err := svc.EraseBySourceKey(ownerCtx(), EraseBySourceOptions{SourceKey: parentKey, Tombstone: true})
		require.ErrorIs(t, err, ErrNotAuthority)
		for _, id := range []string{keyedID, labelRecordID} {
			_, err := drv.Objects().Get(ownerCtx(), id)
			require.NoError(t, err, id+" is kept")
		}
		erased, err := drv.Tombstones().Exists(ownerCtx(), parentKey)
		require.NoError(t, err)
		assert.False(t, erased, "no tombstone")
	})

	t.Run("an operator erasure that would delete or rewrite an entity page labelled as an authority record erases nothing", func(t *testing.T) {
		for name, otherSources := range map[string][]string{
			"page left with no source is deleted": {},
			"page keeping a source is rewritten":  {labelParentID},
		} {
			t.Run(name, func(t *testing.T) {
				svc, drv := fresh(t)
				const parentKey, keyedID, pageID = "https://example.com/paged-post", "o-paged-parent", "o-labelled-page"
				now := time.Now().UTC().Truncate(time.Second)
				require.NoError(t, drv.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
					ID: keyedID, Type: "note", Status: storage.ObjectStatusActive, RawContent: "a paged post",
					TextContent: "a paged post", Source: parentKey, SourceKey: parentKey, CreatedAt: now, UpdatedAt: now,
				}))
				const slug = "ctxt://entity/person/labelled"
				require.NoError(t, drv.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
					ID: pageID, Type: EntityPageType, Status: storage.ObjectStatusActive, RawContent: "page " + slug,
					TextContent: "page " + slug, Source: AuthoritySource, SourceKey: "bos://core.pages/labelled",
					Metadata: map[string]any{"entity_page": toMap(EntityPageMeta{
						EntitySlug: slug, SourceIDs: append([]string{keyedID}, otherSources...), RevisionCount: 1,
					})},
					CreatedAt: now, UpdatedAt: now,
				}))
				require.ErrorIs(t, svc.CheckEraseBySourceKey(ownerCtx(), parentKey), ErrNotAuthority, "the check agrees with the run")
				_, err := svc.EraseBySourceKey(ownerCtx(), EraseBySourceOptions{SourceKey: parentKey, Tombstone: true})
				require.ErrorIs(t, err, ErrNotAuthority)
				_, err = drv.Objects().Get(ownerCtx(), keyedID)
				require.NoError(t, err, "the plain object is kept")
				page, err := drv.Objects().Get(ownerCtx(), pageID)
				require.NoError(t, err, "the labelled page is kept")
				meta, ok := ExtractPageMeta(page)
				require.True(t, ok)
				assert.Contains(t, meta.SourceIDs, keyedID, "the labelled page is not rewritten")
				erased, err := drv.Tombstones().Exists(ownerCtx(), parentKey)
				require.NoError(t, err)
				assert.False(t, erased, "no tombstone")

				// The authority's own erasure passes the rule.
				_, err = svc.EraseBySourceKey(WithAuthority(ownerCtx()), EraseBySourceOptions{SourceKey: parentKey})
				require.NoError(t, err)
			})
		}
	})

	t.Run("a restricted caller whose view hides the source is refused as for any change it may not make", func(t *testing.T) {
		svc, drv := fresh(t)
		now := time.Now().UTC().Truncate(time.Second)
		require.NoError(t, drv.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
			ID: "o-record-note", Type: "note", Status: storage.ObjectStatusActive, RawContent: "file note",
			TextContent: "file note", Source: AuthoritySource, SourceKey: "bos://core.notes/n1", CreatedAt: now, UpdatedAt: now,
		}))
		const viewer = "prn_label_viewer"
		sharingtest.EnsurePrincipal(t, drv, viewer, storage.PrincipalKindPerson, authn.RoleWriter)
		sharingtest.Grant(t, drv, sharing.Policy{
			Name: "notes-no-source", Data: "type==note",
			Fields: map[string][]string{"*": {sharing.FieldTags, sharing.FieldContent}},
		}, viewer)
		v, err := sharing.CompileFor(context.Background(), drv.Sharing(), viewer, "", time.Now())
		require.NoError(t, err)
		ctx := sharing.WithViewer(context.Background(), v)
		seen, err := svc.Store(ctx).Objects().Get(ctx, "o-record-note")
		require.NoError(t, err, "the viewer sees the record")
		require.Empty(t, seen.Source+seen.SourceKey, "its view leaves out the source fields")

		// Refused as any other change the caller may not make, without
		// naming the source or key its view leaves out.
		tags := []string{"reviewed"}
		_, patchErr := svc.PatchObject(ctx, "o-record-note", ObjectPatch{Tags: &tags})
		_, bodyErr := svc.ReplaceBody(ctx, "o-record-note", storageutil.BodyReplacement{Content: "rewritten", Raw: true})
		for name, err := range map[string]error{
			"patch":        patchErr,
			"replace body": bodyErr,
			"reminder":     svc.SetObjectReminder(ctx, "o-record-note", time.Now().Add(time.Hour)),
			"expiry":       svc.SetObjectExpiry(ctx, "o-record-note", time.Now().Add(time.Hour), ""),
			"delete":       svc.DeleteObject(ctx, "o-record-note"),
		} {
			require.ErrorIs(t, err, storage.ErrRestrictedViewer, name)
			assert.NotErrorIs(t, err, ErrNotAuthority, name)
			for _, hidden := range []string{"authority", AuthoritySource, "bos://"} {
				assert.NotContains(t, strings.ToLower(err.Error()), hidden, name)
			}
		}
		got, err := drv.Objects().Get(ownerCtx(), "o-record-note")
		require.NoError(t, err)
		assert.Empty(t, got.Tags)
		assert.Equal(t, "file note", got.RawContent)

		// An authority record the caller does not see is answered as any
		// object it does not see: not found, as before.
		require.ErrorIs(t, svc.DeleteObject(ctx, labelRecordID), storage.ErrNotFound)
		_, err = drv.Objects().Get(ownerCtx(), labelRecordID)
		require.NoError(t, err)
	})

	t.Run("a restricted caller whose view hides the source does not erase a record by its plain key", func(t *testing.T) {
		svc, drv := fresh(t)
		const plainKey = "https://example.com/filed-note"
		now := time.Now().UTC().Truncate(time.Second)
		require.NoError(t, drv.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
			ID: "o-record-plain-key", Type: "note", Status: storage.ObjectStatusActive, RawContent: "file note",
			TextContent: "file note", Source: AuthoritySource, SourceKey: plainKey, CreatedAt: now, UpdatedAt: now,
		}))
		const viewer = "prn_erase_viewer"
		sharingtest.EnsurePrincipal(t, drv, viewer, storage.PrincipalKindPerson, authn.RoleWriter)
		sharingtest.Grant(t, drv, sharing.Policy{
			Name: "notes-no-source", Data: "type==note",
			Fields: map[string][]string{"*": {sharing.FieldTags, sharing.FieldContent}},
		}, viewer)
		v, err := sharing.CompileFor(context.Background(), drv.Sharing(), viewer, "", time.Now())
		require.NoError(t, err)
		ctx := sharing.WithViewer(context.Background(), v)
		seen, err := svc.Store(ctx).Objects().Get(ctx, "o-record-plain-key")
		require.NoError(t, err, "the viewer sees the record")
		require.Empty(t, seen.Source+seen.SourceKey, "its view leaves out the source fields")

		// Refused by the record rule on the stored row, ahead of the hold
		// check: the answer does not rest on holds being unreadable to
		// the caller.
		_, eraseErr := svc.EraseBySourceKey(ctx, EraseBySourceOptions{SourceKey: plainKey, Tombstone: true})
		for name, err := range map[string]error{
			"erase": eraseErr,
			"check": svc.CheckEraseBySourceKey(ctx, plainKey),
		} {
			require.ErrorIs(t, err, storage.ErrRestrictedViewer, name)
			assert.NotErrorIs(t, err, ErrNotAuthority, name)
			assert.NotContains(t, strings.ToLower(err.Error()), "hold", name+": refused before the hold check")
			for _, hidden := range []string{"authority", AuthoritySource, "bos://", plainKey} {
				assert.NotContains(t, strings.ToLower(err.Error()), hidden, name)
			}
		}
		_, err = drv.Objects().Get(ownerCtx(), "o-record-plain-key")
		require.NoError(t, err, "the record is kept")
		erased, err := drv.Tombstones().Exists(ownerCtx(), plainKey)
		require.NoError(t, err)
		assert.False(t, erased, "no tombstone")
	})

	t.Run("the authority passes", func(t *testing.T) {
		svc, drv := fresh(t)
		res, err := svc.AnalyzeSubmission(WithAuthority(ownerCtx()), AnalyzeRequest{
			Content: "record body", Type: "text", Raw: true, Source: AuthoritySource, SourceKey: "bos://core.documents/doc_new",
		})
		require.NoError(t, err)
		require.NotEmpty(t, res.ObjectID)
		title := "renamed by the authority"
		_, err = svc.PatchObject(WithAuthority(ownerCtx()), labelRecordID, ObjectPatch{Title: &title})
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{labelRecordID, res.ObjectID}, labelledObjects(t, drv))
	})

	t.Run("look-alike values are not the authority's", func(t *testing.T) {
		svc, drv := fresh(t)
		for _, req := range []AnalyzeRequest{
			{Source: "bossa-nova"}, {Source: "https://bos.example.com/x"}, {SourceKey: "boss://x"}, {SourceKey: "notes/bos://x"},
		} {
			req.Content, req.Type, req.Raw = "plain "+req.Source+req.SourceKey, "text", true
			_, err := svc.AnalyzeSubmission(ownerCtx(), req)
			require.NoError(t, err, req)
		}
		title := "renamed"
		_, err := svc.PatchObject(ownerCtx(), labelParentID, ObjectPatch{Title: &title})
		require.NoError(t, err, "a plain object is changed as before")
		assert.Equal(t, []string{labelRecordID}, labelledObjects(t, drv))
	})
}

func TestAuthorityLabel(t *testing.T) {
	RunAuthorityLabel(t, storageutil.NewTestDriver)
}

func TestAuthorityLabelPredicate(t *testing.T) {
	for _, tc := range []struct {
		v    string
		want bool
	}{
		{"bos", true}, {" BOS ", true}, {"bos://core.documents/x", true}, {"Bos://x", true},
		{"", false}, {"bossa", false}, {"boss://x", false}, {"https://bos.example.com", false}, {"x/bos://y", false},
	} {
		assert.Equal(t, tc.want, storage.AuthorityLabel(tc.v), tc.v)
	}
}
