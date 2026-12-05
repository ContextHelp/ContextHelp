package builtins

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// itemJobs returns every job except the feed.sync container's own: the item
// jobs the sync fanned out.
func itemJobs(t *testing.T, driver storage.StorageDriver) []*storage.Job {
	t.Helper()
	all, _, err := driver.Jobs().List(context.Background(), storage.JobFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	var out []*storage.Job
	for _, j := range all {
		if j.ID != "container" {
			out = append(out, j)
		}
	}
	return out
}

// A feed sync that carries its collection's pipeline and language overrides
// propagates both onto every fanned-out item job; one without overrides runs
// items with default pipelines and no language data.
func TestFeedSyncCollectionOverridesReachItems(t *testing.T) {
	base := fanOutJobs(t)["feed.sync"]

	t.Run("pipeline and language override", func(t *testing.T) {
		tc := base
		tc.userData = map[string]any{storageutil.CollectionDataKey: map[string]any{
			storageutil.CollectionPipelineKey: "text.short",
			storageutil.CollectionLanguageKey: "fr",
		}}
		driver := storageutil.NewTestDriver(t)
		runContainer(t, driver, "feed.sync", tc)
		got := itemJobs(t, driver)
		if len(got) != len(base.words) {
			t.Fatalf("%d item jobs, want %d", len(got), len(base.words))
		}
		for _, j := range got {
			if j.Pipeline != "text.short" {
				t.Errorf("job %s ran %q, want text.short", j.ID, j.Pipeline)
			}
			col, _ := j.UserData[storageutil.CollectionDataKey].(map[string]any)
			if lang, _ := col[storageutil.CollectionLanguageKey].(string); lang != "fr" {
				t.Errorf("job %s language = %q, want fr (UserData=%v)", j.ID, lang, j.UserData)
			}
		}
	})

	t.Run("no override behaves as before", func(t *testing.T) {
		driver := storageutil.NewTestDriver(t)
		runContainer(t, driver, "feed.sync", base)
		got := itemJobs(t, driver)
		if len(got) != len(base.words) {
			t.Fatalf("%d item jobs, want %d", len(got), len(base.words))
		}
		for _, j := range got {
			if j.Pipeline != "text.long" {
				t.Errorf("job %s ran %q, want text.long as before", j.ID, j.Pipeline)
			}
			if len(j.UserData) != 0 {
				t.Errorf("job %s carried unexpected UserData: %v", j.ID, j.UserData)
			}
		}
	})
}
