package jobstats

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// The last hour splits repeats into exact ones and resubmits that
// updated the earlier capture, and names resubmit updates the worker
// dropped; with none dropped that line is left out.
func TestWriteResubmitCounters(t *testing.T) {
	var b bytes.Buffer
	Write(&b, service.JobStats{Live: true, Window1h: &service.WindowStats{Submitted: 9, DedupHits: 5, DedupUpdated: 2, AmendmentsDropped: 1}})
	assert.Contains(t, b.String(), "Last hour:  9 admitted, 5 repeats answered (3 exact, 2 updated the earlier capture),")
	assert.Contains(t, b.String(), "Dropped:    1 resubmit updates, the capture sealed before they were applied\n")

	b.Reset()
	Write(&b, service.JobStats{Live: true, Window1h: &service.WindowStats{DedupHits: 1}})
	assert.Contains(t, b.String(), "1 repeats answered (1 exact, 0 updated the earlier capture)")
	assert.NotContains(t, b.String(), "Dropped:")
}
