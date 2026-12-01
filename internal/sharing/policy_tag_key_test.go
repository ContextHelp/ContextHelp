package sharing_test

import (
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
)

// A share policy that excludes a tag (tag!=client-data) hides every
// spelling of that tag from the viewer under each tags.joiner value:
// the filter matches by tag key and fails closed.
func TestPolicyTagExclusionHidesEverySpelling(t *testing.T) {
	visible := map[string][]string{
		"hyphen":     {"pt-none", "pt-under"},
		"-":          {"pt-none", "pt-under"},
		"underscore": {"pt-none", "pt-space", "pt-under"},
		"_":          {"pt-none", "pt-space", "pt-under"},
		"both":       {"pt-none"},
		"-_":         {"pt-none"},
	}
	for v, want := range visible {
		t.Run(v, func(t *testing.T) {
			j, err := taglabel.ParseJoiners(v)
			require.NoError(t, err)
			prev := taglabel.SetJoiners(j)
			t.Cleanup(func() { taglabel.SetJoiners(prev) })

			driver := storageutil.NewTestDriver(t)
			ctx := scopedCtx(sharing.Unrestricted)
			for id, label := range map[string]string{"pt-space": "client data", "pt-hyphen": "Client-Data", "pt-under": "client_data", "pt-none": ""} {
				obj := noteObject()
				obj.ID, obj.Pipeline, obj.ContentHash = id, "", "h-"+id
				obj.Tags, obj.Graph = nil, nil
				if label != "" {
					obj.Tags = []storage.Tag{{Label: label}}
				}
				require.NoError(t, driver.Objects().Create(ctx, obj))
			}
			policy := sharingtest.Everything()
			policy.Name, policy.Data = "no-client-data", "type!=__none__;tag!=client-data"
			sharingtest.EnsurePrincipal(t, driver, "prn_tags", storage.PrincipalKindPerson, "reader")
			sharingtest.Grant(t, driver, policy, "prn_tags")
			viewer, err := sharing.CompileFor(ctx, driver.Sharing(), "prn_tags", "", time.Now())
			require.NoError(t, err)

			vctx := scopedCtx(viewer)
			objs, _, err := sharing.Scoped(vctx, driver, nil).Objects().List(vctx, storage.ObjectFilter{Limit: 20})
			require.NoError(t, err)
			var got []string
			for _, o := range objs {
				got = append(got, o.ID)
			}
			sort.Strings(got)
			if !slices.Equal(got, want) {
				t.Errorf("viewer sees %v, want %v", got, want)
			}
		})
	}
}
