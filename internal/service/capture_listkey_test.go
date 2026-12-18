package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const squatURL = "https://example.com/squat"

// listKeyForms are the keys ListSourceKey writes for squatURL: plain,
// with a query, with a principal, with both.
func listKeyForms() []string {
	return []string{
		ListSourceKey(squatURL, "", ""),
		ListSourceKey(squatURL, "q", ""),
		ListSourceKey(squatURL, "", jpWriter),
		ListSourceKey(squatURL, "q", "a@b#list"),
	}
}

func TestIsListSourceKey(t *testing.T) {
	for _, k := range listKeyForms() {
		assert.True(t, IsListSourceKey(k), k)
	}
	for _, k := range []string{
		"", squatURL, squatURL + "#lists", squatURL + "#list-x", squatURL + "#list:abc",
		squatURL + "#listing", squatURL + "#sel:0123456789abcdef", ItemSource("", squatURL, "c"),
		squatURL + "#list/x", "doc:list",
	} {
		assert.False(t, IsListSourceKey(k), k)
	}
}

func objectCount(t *testing.T, driver storage.StorageDriver) int {
	t.Helper()
	objs, _, err := driver.Objects().List(ownerCtx(), storage.ObjectFilter{Limit: 100})
	require.NoError(t, err)
	return len(objs)
}

// A capture whose source_key, or whose URL a stub page object would be
// keyed on, has the form of a list's source key is refused before
// anything is stored or enqueued, owner or restricted writer: only an
// item capture writes such a key. An item whose source has that form is
// refused the same way.
func TestCapture_ListKeyFormRefused(t *testing.T) {
	svc, driver := jpEnv(t)
	before := objectCount(t, driver)
	for who, ctx := range map[string]context.Context{"owner": ownerCtx(), "writer": writerCtx(t, driver)} {
		for _, key := range listKeyForms() {
			for field, req := range map[string]AnalyzeRequest{
				"source_key": {Content: "a page", Type: "text", Pipeline: "regr", SuppliedContent: true, Source: squatURL, SourceKey: key},
				"url":        {Content: "a selection", Type: "text", Pipeline: "regr", SuppliedContent: true, Source: key, PageSource: key},
			} {
				_, err := svc.AnalyzeSubmission(ctx, req)
				require.ErrorIs(t, err, ErrInvalidSubmission, "%s %s %q", who, field, key)
				assert.ErrorIs(t, err, ErrReservedListKey, "%s %s %q", who, field, key)
			}
			_, err := svc.captureItemAdmitted(ctx, AnalyzeRequest{Content: "an item", Type: "text", Pipeline: "regr", SuppliedContent: true, Source: key},
				ItemCapture{Source: key, List: ItemList{URL: "https://example.com/other"}})
			require.ErrorIs(t, err, ErrInvalidSubmission, "%s item source %q", who, key)
			assert.ErrorIs(t, err, ErrReservedListKey, "%s item source %q", who, key)
			assert.Contains(t, err.Error(), "source has the form", "%s item source %q: names the item's field", who, key)
			assert.NotContains(t, err.Error(), "source_key", "%s item source %q: an item takes no source_key", who, key)
		}
	}
	assert.Equal(t, 0, jobCount(t, driver), "a refused capture enqueued a job")
	assert.Equal(t, before, objectCount(t, driver), "a refused capture stored an object (a stub or a list)")
}

// seedSquat stores a non-list object under the owner's list key of
// squatURL, as an object that reached the key past the capture checks.
func seedSquat(t *testing.T, driver storage.StorageDriver) *storage.KnowledgeObject {
	t.Helper()
	key := ListSourceKey(squatURL, "", "")
	require.NoError(t, driver.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
		ID: "jp-squat", Type: "note", Source: squatURL, SourceKey: key, Status: storage.ObjectStatusActive,
		ContentHash: storageutil.ContentHash("squat", key), RawContent: "squat", CreatedAt: regrNow, UpdatedAt: regrNow,
		Metadata: map[string]any{"squat": "yes"},
	}))
	got, err := driver.Objects().Get(ownerCtx(), "jp-squat")
	require.NoError(t, err)
	return got
}

// An object under a list key that is not a list is not the caller's
// list: an item capture into that list, new item or one already stored,
// links nothing to it, writes no pages on it and answers no list.
func TestCaptureItem_NonListUnderListKeyIsNoList(t *testing.T) {
	svc, driver := jpEnv(t)
	squat := seedSquat(t, driver)
	list := ItemList{URL: squatURL, Pages: []string{squatURL + "?page=2"}}

	res, err := svc.captureItemAdmitted(ownerCtx(), AnalyzeRequest{Content: "a new item", Type: "text", Pipeline: "regr", SuppliedContent: true},
		ItemCapture{Source: "https://example.com/new-item", List: list})
	require.NoError(t, err)
	assert.Empty(t, res.ListID)
	job, err := svc.Queue.Get(context.Background(), res.JobID)
	require.NoError(t, err)
	assert.Empty(t, job.UserListOf)

	res, err = svc.captureItemAdmitted(ownerCtx(), AnalyzeRequest{Content: "an item", Type: "text", Pipeline: "regr", SuppliedContent: true},
		ItemCapture{Source: "doc:vis", List: list})
	require.NoError(t, err)
	require.True(t, res.Existing)
	assert.Empty(t, res.ListID)

	assert.Empty(t, edgesOf(t, driver, "jp-squat"))
	assert.Empty(t, edgesOf(t, driver, "jp-vis"))
	after, err := driver.Objects().Get(ownerCtx(), "jp-squat")
	require.NoError(t, err)
	assert.Equal(t, squat.Metadata, after.Metadata)
	assert.Equal(t, squat.UpdatedAt, after.UpdatedAt)
}

// The fallback of a list key another capture took first answers no list
// when the object there is not a list.
func TestCreateList_TakenByNonListIsNoList(t *testing.T) {
	svc, driver := jpEnv(t)
	seedSquat(t, driver)
	id, created, err := svc.createList(ownerCtx(), ItemList{URL: squatURL}, ListSourceKey(squatURL, "", ""), "")
	require.NoError(t, err)
	assert.False(t, created)
	assert.Empty(t, id)
}

// linkIntoList links nothing from an object that is not a list, as the
// worker does not.
func TestLinkIntoList_NonListLinksNothing(t *testing.T) {
	svc, driver := jpEnv(t)
	require.NoError(t, svc.linkIntoList(ownerCtx(), "jp-hid", "jp-vis"))
	assert.Empty(t, edgesOf(t, driver, "jp-hid"))
	assert.Empty(t, edgesOf(t, driver, "jp-vis"))

	seedList(t, driver, "jp-list", "https://example.com/list")
	require.NoError(t, svc.linkIntoList(ownerCtx(), "jp-list", "jp-vis"))
	assert.ElementsMatch(t, []string{"jp-list contains jp-vis", "jp-vis contained-in jp-list"}, edgesOf(t, driver, "jp-list"))
}
