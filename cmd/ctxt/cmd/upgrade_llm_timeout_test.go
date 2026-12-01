package cmd

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// timeoutReanalyzer records the per-run call timeout each re-analysis
// context carries (0: none).
type timeoutReanalyzer struct {
	mu   sync.Mutex
	seen []time.Duration
}

func (r *timeoutReanalyzer) ReanalyzeObject(ctx context.Context, _ string) (string, float64, error) {
	d, _ := providers.CallTimeoutOf(ctx)
	r.mu.Lock()
	r.seen = append(r.seen, d)
	r.mu.Unlock()
	return "text.short@v1", 0, nil
}

// upgradeTimeoutRun is a run over two text.short@v0 objects with the llm
// role's timeout set to 45m in config, and a reanalyzer that records the
// per-run timeout each object's context carries.
func upgradeTimeoutRun(t *testing.T) (*testDB, *timeoutReanalyzer) {
	t.Helper()
	db, _ := budgetRunDB(t, "    backend: ollama\n    model: m\n    endpoint: http://127.0.0.1:11434\n    timeout: 45m\n")
	rec := &timeoutReanalyzer{}
	upgradeReanalyzer = func(*service.Service) interface {
		ReanalyzeObject(ctx context.Context, id string) (string, float64, error)
	} {
		return rec
	}
	t.Cleanup(func() {
		_ = upgradeRunCmd.Flags().Set(llmTimeoutFlag, "0")
		upgradeRunCmd.Flags().Lookup(llmTimeoutFlag).Changed = false
	})
	return db, rec
}

// --llm-timeout reaches every re-analysis of the run, over config.
func TestUpgradeRun_LLMTimeoutFlagReachesEachCall(t *testing.T) {
	db, rec := upgradeTimeoutRun(t)
	_, err := db.exec("upgrade", "run", "--filter", "pipeline=text.short@v0", "--llm-timeout", "90m")
	require.NoError(t, err)
	assert.Equal(t, []time.Duration{90 * time.Minute, 90 * time.Minute}, rec.seen)
}

// Without the flag the run carries no per-run timeout: config decides.
func TestUpgradeRun_NoLLMTimeoutFlagLeavesConfig(t *testing.T) {
	db, rec := upgradeTimeoutRun(t)
	_, err := db.exec("upgrade", "run", "--filter", "pipeline=text.short@v0")
	require.NoError(t, err)
	assert.Equal(t, []time.Duration{0, 0}, rec.seen)
}

// An out-of-range --llm-timeout is a usage error, refused before any
// object runs; one that is not a duration is refused by flag parsing.
func TestUpgradeRun_LLMTimeoutFlagRefused(t *testing.T) {
	t.Run("not a duration", func(t *testing.T) {
		db, rec := upgradeTimeoutRun(t)
		_, err := db.exec("upgrade", "run", "--filter", "pipeline=text.short@v0", "--llm-timeout", "soon")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "llm-timeout")
		assert.Empty(t, rec.seen, "nothing may run")
	})
	for _, v := range []string{"0s", "-5m", "500ms", "3h"} {
		t.Run(v, func(t *testing.T) {
			db, rec := upgradeTimeoutRun(t)
			_, err := db.exec("upgrade", "run", "--filter", "pipeline=text.short@v0", "--llm-timeout", v)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "llm-timeout")
			assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
			assert.Empty(t, rec.seen, "nothing may run")
		})
	}
}
