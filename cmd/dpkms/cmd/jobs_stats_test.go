package cmd

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/testguard"
)

func seedPendingJob(t *testing.T, driver storage.StorageDriver, id string) {
	t.Helper()
	now := time.Now().UTC()
	require.NoError(t, driver.Jobs().Create(context.Background(), &storage.Job{
		ID: id, Type: "ingest:text", Status: storage.JobPending, Payload: "p", Pipeline: "text.short",
		MaxRetries: 3, CreatedAt: now, UpdatedAt: now,
	}))
}

// With a server answering, dpkms job stats carries its in-memory
// counters: live, the breakers and the hour's window.
func TestDpkmsJobsStatsLive(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	seedPendingJob(t, driver, "job_live")
	srv := dpkmstest.Start(t, driver)
	db := setupTestDB(t)

	out, err := db.run("--server-url", srv.URL, "job", "stats", "--format", "json")
	require.NoError(t, err, out)
	var stats service.JobStats
	require.NoError(t, json.Unmarshal([]byte(out), &stats), out)
	assert.True(t, stats.Live)
	assert.Equal(t, 1, stats.Jobs.Pending, "the server's store, not the local one")
	assert.Len(t, stats.Providers, 2)
	assert.NotNil(t, stats.Window1h)
	assert.NotNil(t, stats.Queue.Overloaded)
}

// With no server answering, dpkms job stats prints what the local store
// holds, not live, without the in-memory fields, and says so.
func TestDpkmsJobsStatsNoServer(t *testing.T) {
	db := setupTestDB(t)
	seedPendingJob(t, db.Driver, "job_local")

	out, err := db.run("--server-url", testguard.ClosedServerURL, "job", "stats", "--format", "json")
	require.NoError(t, err, out)
	var raw map[string]any
	require.NoError(t, json.Unmarshal([]byte(out), &raw), out)
	assert.Equal(t, false, raw["live"])
	for _, k := range []string{"providers", "window_1h", "top_principals_1h", "top_hosts_10m"} {
		assert.NotContains(t, raw, k)
	}
	queue := raw["queue"].(map[string]any)
	assert.NotContains(t, queue, "overloaded")
	assert.EqualValues(t, 1, queue["pending"])
	assert.EqualValues(t, service.MaxPending, queue["max_pending"])

	text, err := db.run("--server-url", testguard.ClosedServerURL, "job", "stats")
	require.NoError(t, err, text)
	assert.Contains(t, text, "live counters: no running server")
	assert.Contains(t, text, "1 of 500 pending")
}
