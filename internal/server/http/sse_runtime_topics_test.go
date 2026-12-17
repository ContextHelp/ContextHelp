package http

import (
	"net/http"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/events"
)

// Runtime events reach the owner only: a non-owner reader with a grant
// receives none of them, live or replayed from the outbox, while the
// owner's stream receives every one both ways.
func TestSSERuntimeTopicsOwnerOnly(t *testing.T) {
	e := newSSEEnv(t)
	own := e.open(t, capOwnerToken)
	col := e.open(t, capColleagueToken)
	require.Equal(t, http.StatusOK, col.status)
	e.waitSubscribed(t, 2)

	want := make([]string, 0, len(events.RuntimeTopics))
	for _, topic := range events.RuntimeTopics {
		e.publish(t, topic, "service.admission", map[string]any{"schema_version": 1, "principal": "prn_a", "host": "example.com"})
		want = append(want, string(topic))
	}
	sort.Strings(want)
	types := func(s *stream) []string {
		var got []string
		for range want {
			got = append(got, s.next(t).Type)
		}
		sort.Strings(got)
		return got
	}
	assert.Equal(t, want, types(own), "the owner's live stream")
	assert.Empty(t, col.quiet(300*time.Millisecond), "a non-owner's live stream")

	ownReplay := e.openAt(t, capOwnerToken, "0", "")
	colReplay := e.openAt(t, capColleagueToken, "0", "")
	assert.Equal(t, want, types(ownReplay), "the owner's replay")
	assert.Empty(t, colReplay.quiet(300*time.Millisecond), "a non-owner's replay")
}
