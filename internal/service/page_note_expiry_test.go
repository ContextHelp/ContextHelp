package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// expireNow sets id to expire an hour ago.
func expireNow(t *testing.T, drv storage.StorageDriver, id string) {
	t.Helper()
	require.NoError(t, drv.Objects().SetExpiry(ownerCtx(), id, time.Now().Add(-time.Hour), ""))
}

// noteRows is the page's plain row and, with the key, its sealed row.
func noteRows(t *testing.T, drv storage.StorageDriver, svc *Service, page string) (plain, sealed *storage.PageNote) {
	t.Helper()
	return noteRow(t, drv, page), noteRow(t, drv, sealedKeyOf(t, svc, page))
}

// RunExpiryKeepsNoteUntilLastCapture: the TTL expiry of one highlight,
// or its erasure by id, leaves the page's set note while another
// capture of the page is stored, plain and sealed alike; the expiry of
// the page's last capture deletes the note. A hold on the page key or
// on the last capture refuses that, nothing erased, the note kept.
func RunExpiryKeepsNoteUntilLastCapture(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	for _, sealed := range []bool{false, true} {
		kind := map[bool]string{false: "plain", true: "sealed"}[sealed]
		setup := func(t *testing.T, page string, ids ...string) (storage.StorageDriver, *Service, []storage.KnowledgeObject) {
			t.Helper()
			drv := newDriver(t)
			kp := memKeys(t)
			svc := noteSvc(drv, kp)
			var enc keys.Provider
			if sealed {
				enc = kp
			}
			var hls []storage.KnowledgeObject
			for _, id := range ids {
				hls = append(hls, storeHighlight(t, drv, enc, page, id))
			}
			_, err := svc.SetPageNote(ownerCtx(), page, kind+" note kept by the page", 0)
			require.NoError(t, err)
			plain, sealedRow := noteRows(t, drv, svc, page)
			require.Equal(t, sealed, sealedRow != nil, "fixture: the note is %s", kind)
			require.Equal(t, !sealed, plain != nil, "fixture: the note is %s", kind)
			return drv, svc, hls
		}
		assertNoteKept := func(t *testing.T, drv storage.StorageDriver, svc *Service, page string) {
			t.Helper()
			plain, sealedRow := noteRows(t, drv, svc, page)
			assert.Equal(t, sealed, sealedRow != nil, "the %s row stays", kind)
			assert.Equal(t, !sealed, plain != nil, "the %s row stays", kind)
			assert.Equal(t, kind+" note kept by the page", pageNoteOf(ownerCtx(), t, svc, page).SetNote)
		}
		assertNoteGone := func(t *testing.T, drv storage.StorageDriver, svc *Service, page string) {
			t.Helper()
			plain, sealedRow := noteRows(t, drv, svc, page)
			assert.Nil(t, plain, "no plain row names the page")
			assert.Nil(t, sealedRow, "no sealed row is left")
		}

		t.Run(kind+": one of two highlights expires, the note stays; the last goes with it", func(t *testing.T) {
			page := "https://example.com/expiry-keeps-" + kind
			drv, svc, hls := setup(t, page, "ek-1-"+kind, "ek-2-"+kind)

			expireNow(t, drv, hls[0].ID)
			res, err := svc.SweepExpired(ownerCtx(), time.Now(), 10)
			require.NoError(t, err)
			assert.Equal(t, []string{hls[0].ID}, res.DeletedIDs)
			assert.Zero(t, res.Errors)
			assertNoteKept(t, drv, svc, page)

			expireNow(t, drv, hls[1].ID)
			res, err = svc.SweepExpired(ownerCtx(), time.Now(), 10)
			require.NoError(t, err)
			assert.Equal(t, []string{hls[1].ID}, res.DeletedIDs)
			assert.Zero(t, res.Errors)
			assertNoteGone(t, drv, svc, page)
		})

		t.Run(kind+": erase by id follows the same rule", func(t *testing.T) {
			page := "https://example.com/erase-id-keeps-" + kind
			drv, svc, hls := setup(t, page, "ei-1-"+kind, "ei-2-"+kind)

			res, err := svc.EraseObject(ownerCtx(), hls[0].ID, "test")
			require.NoError(t, err)
			assert.Zero(t, res.PageNotesDeleted)
			assertNoteKept(t, drv, svc, page)

			res, err = svc.EraseObject(ownerCtx(), hls[1].ID, "test")
			require.NoError(t, err)
			assert.Equal(t, 1, res.PageNotesDeleted)
			assertNoteGone(t, drv, svc, page)
		})

		t.Run(kind+": the other highlight held, one expires, the note stays", func(t *testing.T) {
			page := "https://example.com/expiry-sibling-held-" + kind
			drv, svc, hls := setup(t, page, "es-1-"+kind, "es-2-"+kind)
			_, err := svc.PlaceHold(ownerCtx(), PlaceHoldOptions{ObjectID: hls[1].ID, HoldID: "lh-es-" + kind, Reason: "litigation"})
			require.NoError(t, err)

			expireNow(t, drv, hls[0].ID)
			res, err := svc.SweepExpired(ownerCtx(), time.Now(), 10)
			require.NoError(t, err)
			assert.Equal(t, []string{hls[0].ID}, res.DeletedIDs, "the note is not touched, so its hold does not stop the expiry")
			assert.Zero(t, res.SkippedHeld)
			assertNoteKept(t, drv, svc, page)
		})

		for _, hold := range []string{"the page key", "the last highlight"} {
			t.Run(kind+": the last expires under a hold on "+hold+", the note stays", func(t *testing.T) {
				page := "https://example.com/expiry-last-held-" + kind
				drv, svc, hls := setup(t, page, "eh-1-"+kind, "eh-2-"+kind)
				expireNow(t, drv, hls[0].ID)
				_, err := svc.SweepExpired(ownerCtx(), time.Now(), 10)
				require.NoError(t, err)
				assertNoteKept(t, drv, svc, page)

				opts := PlaceHoldOptions{SourceKey: page, HoldID: "lh-eh-" + kind, Reason: "litigation"}
				if hold == "the last highlight" {
					opts = PlaceHoldOptions{ObjectID: hls[1].ID, HoldID: "lh-eh-" + kind, Reason: "litigation"}
				}
				expireNow(t, drv, hls[1].ID)
				_, err = svc.PlaceHold(ownerCtx(), opts)
				require.NoError(t, err)
				res, err := svc.SweepExpired(ownerCtx(), time.Now(), 10)
				require.NoError(t, err)
				assert.Equal(t, 1, res.SkippedHeld, "expiry skips it as held")
				assert.Empty(t, res.DeletedIDs)
				_, err = svc.EraseObject(ownerCtx(), hls[1].ID, "test")
				require.ErrorIs(t, err, storage.ErrObjectHeld, "by id")

				_, err = drv.Objects().Get(ownerCtx(), hls[1].ID)
				require.NoError(t, err, "the last highlight is not erased")
				assertNoteKept(t, drv, svc, page)
			})
		}
	}
}

func TestExpiryKeepsNoteUntilLastCapture(t *testing.T) {
	RunExpiryKeepsNoteUntilLastCapture(t, storageutil.NewTestDriver)
}
