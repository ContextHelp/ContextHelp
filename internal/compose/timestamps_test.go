package compose

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
)

func TestRun_RendersTimestampAnchorsAlongsideCitations(t *testing.T) {
	s0, e0 := int64(0), int64(15_000)
	s1, e1 := int64(252_000), int64(270_000)
	s2, e2 := int64(4_530_000), int64(4_550_000)

	ev0 := ev("ep-1", "ep-1/claim/0", "View morning sunlight within thirty minutes of waking.", "en", "", 0)
	ev0.StartMS, ev0.EndMS, ev0.Timestamp = &s0, &e0, "[00:00]"

	ev1 := ev("ep-1", "ep-1/claim/1", "Delay caffeine for ninety minutes after waking.", "en", "", 80)
	ev1.StartMS, ev1.EndMS, ev1.Timestamp = &s1, &e1, "[04:12]"

	ev2 := ev("ep-2", "ep-2/claim/0", "Avoid bright overhead lights late in the evening.", "en", "", 200)
	ev2.StartMS, ev2.EndMS, ev2.Timestamp = &s2, &e2, "[01:15:30]"

	set := &consolidate.KnowledgeSet{
		Query:    "sleep protocol",
		Language: "en",
		Coverage: consolidate.Coverage{LinkCoverage: consolidate.LinkCoverageFull},
		Statements: []consolidate.Statement{
			stmt("s1", "View morning sunlight within thirty minutes of waking.", "en", "", nil, ev0),
			stmt("s2", "Delay caffeine for ninety minutes after waking.", "en", "", nil, ev1),
			stmt("s3", "Avoid bright overhead lights late in the evening.", "en", "", nil, ev2),
		},
	}
	gen := &fakeGen{replies: []string{jsonReply(
		[3]any{"Morning", "View morning sunlight right after waking.", []int{1}},
		[3]any{"Caffeine", "Delay caffeine by ninety minutes.", []int{2}},
		[3]any{"Evening", "Avoid bright overhead lights in the evening.", []int{3}},
	)}}

	res, err := Run(context.Background(), gen, input(FAQ, set, "en"))
	require.NoError(t, err)
	assert.Contains(t, res.Text, "[ref:ep-1#ep-1/claim/0] [00:00] Doc ep-1")
	assert.Contains(t, res.Text, "[ref:ep-1#ep-1/claim/1] [04:12] Doc ep-1")
	assert.Contains(t, res.Text, "[ref:ep-2#ep-2/claim/0] [01:15:30] Doc ep-2")

	raw, err := json.Marshal(res)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"start_ms":0`)
	assert.Contains(t, string(raw), `"timestamp":"[00:00]"`)
	assert.Contains(t, string(raw), `"start_ms":252000`)
	assert.Contains(t, string(raw), `"timestamp":"[04:12]"`)
	assert.Contains(t, string(raw), `"start_ms":4530000`)
	assert.Contains(t, string(raw), `"timestamp":"[01:15:30]"`)
}
