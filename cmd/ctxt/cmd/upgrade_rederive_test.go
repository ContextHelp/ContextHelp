package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/rederive"
	"github.com/ideacrafterslabs/ctxt/internal/upgrade"
)

func resetRederiveFlags(t *testing.T) {
	t.Helper()
	for _, f := range []string{"language", "budget", "rate-limit", "yes", "dry-run"} {
		t.Cleanup(func() { _ = upgradeRederiveCmd.Flags().Set(f, upgradeRederiveCmd.Flags().Lookup(f).DefValue) })
	}
}

func TestUpgradeRederive_ApplyNeedsYes(t *testing.T) {
	resetRederiveFlags(t)
	db := setupTestDB(t)
	out, err := db.exec("upgrade", "rederive")
	require.Error(t, err, "out: %s", out)
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err))
	assert.Contains(t, err.Error(), "--yes")
}

func TestUpgradeRederive_UnknownLanguageIsUsageError(t *testing.T) {
	resetRederiveFlags(t)
	db := setupTestDB(t)
	_, err := db.exec("upgrade", "rederive", "--dry-run", "--language", "klingon")
	require.Error(t, err)
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err))
	assert.Contains(t, err.Error(), "klingon")
}

func TestUpgradeRederive_DryRunJSONOnNothingStale(t *testing.T) {
	resetRederiveFlags(t)
	db := setupTestDB(t)
	out, err := db.exec("upgrade", "rederive", "--dry-run", "--language", "fr,unknown", "--format", "json")
	require.NoError(t, err, "out: %s", out)
	var rep struct {
		Plan struct {
			Stale      int            `json:"stale"`
			Selected   int            `json:"selected"`
			ByLanguage map[string]int `json:"by_language"`
		} `json:"plan"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &rep), out)
	assert.Zero(t, rep.Plan.Stale)
	assert.Zero(t, rep.Plan.Selected)
}

func TestUpgradeRederive_YesRunsAndReportsJSON(t *testing.T) {
	resetRederiveFlags(t)
	db := setupTestDB(t)
	out, err := db.exec("upgrade", "rederive", "--yes", "--format", "json")
	require.NoError(t, err, "out: %s", out)
	var rep struct {
		Result struct {
			Processed int `json:"processed"`
			Total     int `json:"total"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &rep), out)
	assert.Zero(t, rep.Result.Total)
}

func TestUpgradeRederive_DryRunPreviewsTheKnowledgeSteps(t *testing.T) {
	resetRederiveFlags(t)
	db := setupTestDB(t)
	out, err := db.exec("upgrade", "rederive", "--dry-run", "--format", "json")
	require.NoError(t, err, "out: %s", out)
	var rep struct {
		Plan struct {
			Links *struct {
				ObjectsWithoutClaims int `json:"objects_without_claims"`
				Backlog              int `json:"backlog"`
				Entities             int `json:"entities"`
				ClaimPairs           int `json:"claim_pairs_max"`
			} `json:"links"`
		} `json:"plan"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &rep), out)
	require.NotNil(t, rep.Plan.Links, "the plan previews the claim links and the merge pass: %s", out)
	assert.Zero(t, rep.Plan.Links.ObjectsWithoutClaims)
}

func TestUpgradeRederive_DryRunTextShowsTheKnowledgeSteps(t *testing.T) {
	resetRederiveFlags(t)
	db := setupTestDB(t)
	out, err := db.exec("upgrade", "rederive", "--dry-run")
	require.NoError(t, err, "out: %s", out)
	assert.Contains(t, out, "knowledge steps")
	assert.Contains(t, out, "entity merge now")
}

func TestRenderKnowledgeResult_ListsStaleEntitiesWithTheirReplacement(t *testing.T) {
	var b strings.Builder
	renderKnowledgeResult(&b, &rederive.KnowledgeResult{
		WithClaims: 3, Linked: 2, Queued: 1,
		Merge:         &upgrade.KnowledgeMerge{Merged: 1, Pending: 4, ModelCalls: 2},
		StaleEntities: 1, Stale: []rederive.StaleEntity{{Slug: "org/paris", ReplacedBy: []string{"place/paris"}}},
	})
	for _, want := range []string{"3 objects hold claims", "2 linked now", "1 queued", "1 merged, 4 waiting", "org/paris (now place/paris)", "never merged across namespaces"} {
		assert.Contains(t, b.String(), want)
	}
}

func TestRenderKnowledgeStatus_ShowsTheJobs(t *testing.T) {
	var b strings.Builder
	renderUpgradeStatus(&b, &upgradeEnvelope{State: "idle", Knowledge: &upgrade.Knowledge{
		Links: upgrade.KnowledgeLinks{Linked: 5, Queued: 2, Pending: 1},
		Merge: &upgrade.KnowledgeMerge{Merged: 3, Pending: 7},
	}})
	for _, want := range []string{"Claim links: 5 linked, 2 queued for the daemon, 1 pending", "Entity merge: 3 merged, 7 in the review queue"} {
		assert.Contains(t, b.String(), want)
	}
}
