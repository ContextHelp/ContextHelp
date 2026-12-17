package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// ctxt job stats answers the owner from the instance, live: the hour's
// admissions and the breakers. A non-owner token is refused (exit 5)
// and no count is printed.
func TestJobStatsCmdForbidden(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedJob(t, db, "job_pend", "ingest:text", "text.short", storage.JobPending)
	out, err := db.exec("capture", "a thought worth counting")
	require.NoError(t, err, out)

	out, err = db.exec("job", "stats", "--format", "json")
	require.NoError(t, err, out)
	var stats service.JobStats
	require.NoError(t, json.Unmarshal([]byte(out), &stats), out)
	assert.True(t, stats.Live)
	assert.Equal(t, 2, stats.Jobs.Pending)
	assert.Equal(t, service.MaxPending, stats.Queue.MaxPending)
	require.NotNil(t, stats.Window1h)
	assert.EqualValues(t, 1, stats.Window1h.Submitted)
	assert.Len(t, stats.Providers, 2)

	text, err := db.exec("job", "stats")
	require.NoError(t, err, text)
	for _, want := range []string{"Jobs:", "2 pending", "of 500 pending", "Last hour:  1 admitted", "Provider:", "Limits:"} {
		assert.Contains(t, text, want)
	}
	assert.NotContains(t, text, "no running server")

	db.useRole(t, dpkmstest.RoleWriter)
	out, err = db.exec("job", "stats", "--format", "json")
	assert.Equal(t, output.ExitUnauthorized, ExitCodeFor(err), "%v", err)
	assert.NotContains(t, out, "max_pending")
	assert.False(t, strings.Contains(out, "Jobs:"), out)
}
