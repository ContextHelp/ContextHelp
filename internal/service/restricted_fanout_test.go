package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// A restricted principal's body replacement through the worker fans out
// as the worker's own fan-out does, under the system scope it is wired
// with: the entity page of what the new body
// mentions records the object whether or not the principal sees the page,
// and no second page is created for the entity beside one hidden from it.
func TestRestrictedReplaceBodyFansOutToTheEntityPage(t *testing.T) {
	for name, seesPages := range map[string]bool{"page visible": true, "page hidden": false} {
		t.Run(name, func(t *testing.T) {
			svc, driver := rbService(t, []pipeline.PipelineStep{rbTagger()})
			svc.Cfg.FanOut = config.FanOutConfig{Enabled: true, Entities: true}
			rbSeed(t, driver, "rb-1", "doc:1")
			rbSeed(t, driver, "rb-2", "doc:2")
			_, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV2, Pipeline: "regr"})
			require.NoError(t, err)
			pages, _, err := driver.Objects().List(ownerCtx(), storage.ObjectFilter{Type: EntityPageType, Status: storage.ObjectStatusAll, Limit: 50})
			require.NoError(t, err)
			require.NotEmpty(t, pages, "fixture: the owner's replacement created entity pages")
			wbGrantWhole(t, driver, "text")
			if seesPages {
				wbGrantWhole(t, driver, EntityPageType)
			}

			// The worker's hook, as a restricted principal's keyed job
			// reaches the replacement: under the job's viewer, with the
			// system scope the worker is wired with.
			_, err = svc.ReplaceBodyHook(asSystemCtx)(wbViewerCtx(t, driver), "rb-2", storageutil.BodyReplacement{Content: rbBodyV2 + " too", Pipeline: "regr"})
			require.NoError(t, err)

			after, _, err := driver.Objects().List(ownerCtx(), storage.ObjectFilter{Type: EntityPageType, Status: storage.ObjectStatusAll, Limit: 50})
			require.NoError(t, err)
			assert.Len(t, after, len(pages), "a second page was created for an entity")
			for _, p := range after {
				meta, ok := ExtractPageMeta(p)
				require.True(t, ok)
				assert.Contains(t, meta.SourceIDs, "rb-2", "page %s does not record the replaced object", meta.EntitySlug)
			}
		})
	}
}
