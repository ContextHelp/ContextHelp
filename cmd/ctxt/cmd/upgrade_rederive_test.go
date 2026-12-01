package cmd

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/console/output"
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
