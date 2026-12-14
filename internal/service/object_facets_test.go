package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// ofEnv is jpEnv with a stance on the note the writer sees.
func ofEnv(t *testing.T) (*Service, context.Context) {
	t.Helper()
	svc, driver := jpEnv(t)
	_, err := driver.Objects().SetStance(ownerCtx(), "jp-vis", storage.StanceUpdate{
		Next: storage.StancePtr(storage.StanceAgree), At: regrNow,
	})
	require.NoError(t, err)
	writer, err := sharing.CompileFor(context.Background(), driver.Sharing(), jpWriter, "", time.Now())
	require.NoError(t, err)
	return svc, sharing.WithViewer(context.Background(), writer)
}

// The owner's facets count every matching object by metadata type and
// by stance, every stance named.
func TestObjectFacets_Owner(t *testing.T) {
	svc, _ := ofEnv(t)
	res, err := svc.ObjectFacets(ownerCtx(), storage.ObjectFilter{})
	require.NoError(t, err)
	assert.Equal(t, map[string]int{"(none)": 2}, res.Data)
	want := map[string]int{}
	for _, st := range storage.Stances {
		want[string(st)] = 0
	}
	want[string(storage.StanceAgree)] = 1
	assert.Equal(t, want, res.Stance)
}

// A restricted viewer's facets count only what its grant shows and carry
// no stance facet: the result marshals without the key.
func TestObjectFacets_RestrictedHasNoStance(t *testing.T) {
	svc, writer := ofEnv(t)
	res, err := svc.ObjectFacets(writer, storage.ObjectFilter{})
	require.NoError(t, err)
	assert.Equal(t, map[string]int{"(none)": 1}, res.Data)
	assert.Nil(t, res.Stance)
	b, err := json.Marshal(res)
	require.NoError(t, err)
	assert.JSONEq(t, `{"data":{"(none)":1}}`, string(b))
}

// The zero result marshals with no stance key.
func TestObjectFacetsResult_ZeroHasNoStanceKey(t *testing.T) {
	b, err := json.Marshal(ObjectFacetsResult{})
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"data"}, keysOf(jsonKeys(t, b)))
}
