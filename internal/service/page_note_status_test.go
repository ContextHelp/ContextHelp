package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// RunSealedDecisionCountsEveryStatus: an encrypted capture of a page
// in the inbox, raw or discarded makes the page's note sealed as an
// active one does: a note set after it is stored sealed, and a plain
// note found beside it is sealed by the owner's read.
func RunSealedDecisionCountsEveryStatus(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	for _, status := range []string{storage.ObjectStatusInbox, storage.ObjectStatusRaw, storage.ObjectStatusDiscarded} {
		t.Run(status, func(t *testing.T) {
			drv := newDriver(t)
			kp := memKeys(t)
			svc := noteSvc(drv, kp)
			const page = "https://example.com/sealed-status"
			const secret = "a note that must not lie in clear"
			storeHighlight(t, drv, nil, page, "ss-plain")
			enc := noteHighlight(t, kp, page, "ss-enc", time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC))
			enc.Status = status
			require.NoError(t, drv.Objects().Create(ownerCtx(), &enc))

			n, err := svc.SetPageNote(ownerCtx(), page, secret, 0)
			require.NoError(t, err)
			assert.Nil(t, noteRow(t, drv, page), "no plain row beside a %s encrypted capture", status)
			sealed := noteRow(t, drv, sealedKeyOf(t, svc, page))
			require.NotNil(t, sealed)
			assert.True(t, sealed.Sealed)
			assert.NotContains(t, sealed.Note, secret)

			// A plain note stored by a path that could not seal it is
			// sealed by the owner's read, never shown beside the capture
			// in clear at rest.
			require.NoError(t, drv.PageNotes().Put(ownerCtx(), storage.PageNote{Key: page, Note: secret, Version: n.Version + 1, UpdatedAt: time.Now()}, ""))
			res := pageNoteOf(ownerCtx(), t, svc, page)
			assert.Equal(t, secret, res.SetNote)
			assert.Nil(t, noteRow(t, drv, page), "the read sealed the plain note")
		})
	}
}

func TestSealedDecisionCountsEveryStatus(t *testing.T) {
	RunSealedDecisionCountsEveryStatus(t, storageutil.NewTestDriver)
}
