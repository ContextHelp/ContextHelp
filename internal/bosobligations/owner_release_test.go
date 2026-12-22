package bosobligations_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/bosobligations"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// activeSources lists the sources of subj's active holds.
func activeSources(t *testing.T, drv storage.StorageDriver, subj string) []string {
	t.Helper()
	holds, err := drv.Holds().ListActiveBySourceKey(context.Background(), subj)
	require.NoError(t, err)
	out := make([]string, 0, len(holds))
	for _, h := range holds {
		out = append(out, h.Source)
	}
	return out
}

// The owner and the access authority may each hold a subject under the
// same hold id, and each release frees only its own: the owner's release
// is applied and leaves the authority's hold in force, and the
// authority's release leaves an operator hold of the same id in force.
func TestReleaseUnderSharedHoldIDFreesOnlyOwn(t *testing.T) {
	RunReleaseUnderSharedHoldIDFreesOnlyOwn(t, storageutil.NewTestDriver)
}

func RunReleaseUnderSharedHoldIDFreesOnlyOwn(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	drv := newDriver(t)
	owner, authority := originReceivers(t, drv)
	const both, mine = "https://example.com/shared-both", "https://example.com/shared-mine"
	seedSubject(t, drv, "o-shared-both", both)
	seedSubject(t, drv, "o-shared-mine", mine)

	_, code, err := owner.Apply(ctx, obligation("ob-own-hold", bosobligations.KindHold, "case-7", both, mine))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, code)
	_, code, err = authority.Apply(ctx, obligation("ob-auth-hold", bosobligations.KindHold, "case-7", both))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, code)
	assert.ElementsMatch(t, []string{storage.ObligationOriginOwner, storage.ObligationOriginAuthority}, activeSources(t, drv, both))

	// The authority's release frees its own hold only.
	st, code, err := authority.Apply(ctx, obligation("ob-auth-release", bosobligations.KindRelease, "case-7", both))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, bosobligations.StateApplied, st.State)
	assert.Equal(t, []string{storage.ObligationOriginOwner}, activeSources(t, drv, both), "the operator's hold stays in force")

	// Held again by the authority: the owner's release over both
	// subjects is applied and frees the owner's holds only.
	_, code, err = authority.Apply(ctx, obligation("ob-auth-hold-2", bosobligations.KindHold, "case-7", both))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, code)
	st, code, err = owner.Apply(ctx, obligation("ob-own-release", bosobligations.KindRelease, "case-7", both, mine))
	require.NoError(t, err, "a subject the owner holds is released though the authority holds it too")
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, bosobligations.StateApplied, st.State)
	assert.Equal(t, []string{storage.ObligationOriginAuthority}, activeSources(t, drv, both), "the authority's hold stays in force")
	assert.Empty(t, activeSources(t, drv, mine))
}
