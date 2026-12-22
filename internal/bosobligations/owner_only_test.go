package bosobligations_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/bosobligations"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// The owner's obligations are the owner's alone: any other caller (a
// restricted viewer, or a context with no viewer) is refused, not
// permitted, before anything is read, recorded, held or erased; the
// refusal names nothing.
func TestOwnerObligationRefusesOtherCallers(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	owner, _ := originReceivers(t, drv)
	const subj = "https://example.com/owner-only"
	seedSubject(t, drv, "oo-1", subj)
	require.NoError(t, drv.PageNotes().Put(context.Background(), storage.PageNote{Key: subj, Note: "owner note", Version: 1, UpdatedAt: time.Now()}, ""))
	sharingtest.EnsurePrincipal(t, drv, "prn_oo_viewer", storage.PrincipalKindPerson, authn.RoleAdmin)
	sharingtest.Grant(t, drv, sharing.Policy{Name: "oo-all", Data: "type==note"}, "prn_oo_viewer")
	v, err := sharing.CompileFor(context.Background(), drv.Sharing(), "prn_oo_viewer", "", time.Now())
	require.NoError(t, err)

	for name, ctx := range map[string]context.Context{
		"restricted viewer": sharing.WithViewer(context.Background(), v),
		"no viewer":         context.Background(),
	} {
		t.Run(name, func(t *testing.T) {
			for _, req := range []bosobligations.Request{
				obligation("oo-e", bosobligations.KindErase, "", subj),
				obligation("oo-h", bosobligations.KindHold, "case-1", subj),
			} {
				_, code, err := owner.Apply(ctx, req)
				require.Error(t, err)
				var oe *bosobligations.Error
				require.ErrorAs(t, err, &oe)
				assert.Equal(t, http.StatusForbidden, code)
				assert.Equal(t, http.StatusForbidden, oe.HTTPStatus)
				assert.Equal(t, "not_permitted", oe.Code)
				assert.NotContains(t, oe.Message, subj)
			}
			_, err := drv.Objects().Get(context.Background(), "oo-1")
			require.NoError(t, err, "nothing erased")
			n, err := drv.PageNotes().Get(context.Background(), subj)
			require.NoError(t, err, "the owner's note is kept")
			assert.Equal(t, "owner note", n.Note)
			holds, err := drv.Holds().ListActiveBySourceKey(context.Background(), subj)
			require.NoError(t, err)
			assert.Empty(t, holds, "nothing held")
			_, err = drv.Obligations().Get(context.Background(), storage.ObligationOriginOwner, "oo-e")
			require.ErrorIs(t, err, storage.ErrNotFound, "nothing recorded")
		})
	}
}
