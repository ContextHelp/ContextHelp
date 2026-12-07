package episodespec

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func sampleCandidates() []Candidate {
	return []Candidate{
		{
			GUID:        "ep-4",
			SourceKey:   "youtube:Vid00000004",
			VideoID:     "Vid00000004",
			Title:       "Episode 4: Deep Sleep Architecture",
			Description: "Exploring slow-wave and REM cycles.",
			Published:   "2025-05-12T10:00:00Z",
		},
		{
			GUID:        "ep-3",
			SourceKey:   "youtube:Vid00000003",
			VideoID:     "Vid00000003",
			Title:       "Episode 3: Circadian Timing",
			Description: "Morning sunlight protocols.",
			Published:   "2025-05-05T10:00:00Z",
			Transcript:  "We also discuss sleep architecture in detail here.",
		},
		{
			GUID:        "ep-2",
			SourceKey:   "youtube:Vid00000002",
			VideoID:     "Vid00000002",
			Title:       "Episode 2: Dopamine Baselines",
			Description: "Motivation and reward circuitry.",
			Published:   "2025-04-20T10:00:00Z",
		},
		{
			GUID:        "ep-1",
			SourceKey:   "youtube:Vid00000001",
			VideoID:     "Vid00000001",
			Title:       "Episode 1: Foundations",
			Description: "Welcome to the show.",
			Published:   "2025-03-01T10:00:00Z",
		},
	}
}

func TestParseAndFilterCounts(t *testing.T) {
	now := time.Date(2025, 5, 15, 12, 0, 0, 0, time.UTC)
	cands := sampleCandidates()

	t.Run("negative count selects latest N descending", func(t *testing.T) {
		spec, err := Parse("-2")
		require.NoError(t, err)
		assert.Equal(t, -2, spec.Count)
		assert.False(t, spec.NeedsDates())

		res := spec.Filter(cands, now)
		require.Len(t, res.Matched, 2)
		assert.Equal(t, "ep-4", res.Matched[0].GUID)
		assert.Equal(t, "ep-3", res.Matched[1].GUID)
		assert.False(t, res.TranscriptUnavailable)
	})

	t.Run("latest prefix alias matches negative count", func(t *testing.T) {
		spec, err := Parse("latest:2")
		require.NoError(t, err)
		res := spec.Filter(cands, now)
		require.Len(t, res.Matched, 2)
		assert.Equal(t, "ep-4", res.Matched[0].GUID)
		assert.Equal(t, "ep-3", res.Matched[1].GUID)
	})

	t.Run("positive count selects earliest N ascending", func(t *testing.T) {
		spec, err := Parse("2")
		require.NoError(t, err)
		assert.Equal(t, 2, spec.Count)

		res := spec.Filter(cands, now)
		require.Len(t, res.Matched, 2)
		assert.Equal(t, "ep-1", res.Matched[0].GUID)
		assert.Equal(t, "ep-2", res.Matched[1].GUID)
	})

	t.Run("undated flat listing respects newest-first and oldest-first", func(t *testing.T) {
		undated := []Candidate{
			{GUID: "newest", Title: "Newest"},
			{GUID: "middle", Title: "Middle"},
			{GUID: "oldest", Title: "Oldest"},
		}
		latestSpec, err := Parse("-2")
		require.NoError(t, err)
		latestRes := latestSpec.Filter(undated, now)
		require.Len(t, latestRes.Matched, 2)
		assert.Equal(t, "newest", latestRes.Matched[0].GUID)
		assert.Equal(t, "middle", latestRes.Matched[1].GUID)

		earliestSpec, err := Parse("2")
		require.NoError(t, err)
		earliestRes := earliestSpec.Filter(undated, now)
		require.Len(t, earliestRes.Matched, 2)
		assert.Equal(t, "oldest", earliestRes.Matched[0].GUID)
		assert.Equal(t, "middle", earliestRes.Matched[1].GUID)
	})
}

func TestParseAndFilterDatesAndRanges(t *testing.T) {
	now := time.Date(2025, 5, 15, 12, 0, 0, 0, time.UTC)
	cands := sampleCandidates()

	t.Run("exact ISO date YYYY-MM-DD", func(t *testing.T) {
		spec, err := Parse("2025-05-12")
		require.NoError(t, err)
		assert.True(t, spec.NeedsDates())

		res := spec.Filter(cands, now)
		require.Len(t, res.Matched, 1)
		assert.Equal(t, "ep-4", res.Matched[0].GUID)
	})

	t.Run("exact slash month-first date MM/DD/YYYY", func(t *testing.T) {
		spec, err := Parse("05/12/2025")
		require.NoError(t, err)
		assert.True(t, spec.NeedsDates())

		res := spec.Filter(cands, now)
		require.Len(t, res.Matched, 1)
		assert.Equal(t, "ep-4", res.Matched[0].GUID)
	})

	t.Run("rejects ambiguous hyphenated MM-DD-YYYY", func(t *testing.T) {
		_, err := Parse("05-12-2025")
		require.ErrorIs(t, err, ErrInvalidSpec)
		assert.Contains(t, err.Error(), "ambiguous")

		_, err = Parse("05-01-2025..05-12-2025")
		require.ErrorIs(t, err, ErrInvalidSpec)
	})

	t.Run("bounded date range ISO and slash", func(t *testing.T) {
		spec, err := Parse("2025-04-15..2025-05-06")
		require.NoError(t, err)
		res := spec.Filter(cands, now)
		require.Len(t, res.Matched, 2)
		assert.Equal(t, "ep-3", res.Matched[0].GUID)
		assert.Equal(t, "ep-2", res.Matched[1].GUID)

		slashSpec, err := Parse("04/15/2025..05/06/2025")
		require.NoError(t, err)
		slashRes := slashSpec.Filter(cands, now)
		require.Len(t, slashRes.Matched, 2)
		assert.Equal(t, "ep-3", slashRes.Matched[0].GUID)
		assert.Equal(t, "ep-2", slashRes.Matched[1].GUID)
	})

	t.Run("open-ended ranges and relative durations", func(t *testing.T) {
		sinceSpec, err := Parse("2025-05-01..")
		require.NoError(t, err)
		sinceRes := sinceSpec.Filter(cands, now)
		require.Len(t, sinceRes.Matched, 2)
		assert.Equal(t, "ep-4", sinceRes.Matched[0].GUID)
		assert.Equal(t, "ep-3", sinceRes.Matched[1].GUID)

		untilSpec, err := Parse("..2025-04-20")
		require.NoError(t, err)
		untilRes := untilSpec.Filter(cands, now)
		require.Len(t, untilRes.Matched, 2)
		assert.Equal(t, "ep-2", untilRes.Matched[0].GUID)
		assert.Equal(t, "ep-1", untilRes.Matched[1].GUID)

		relRangeSpec, err := Parse("7d..")
		require.NoError(t, err)
		relRangeRes := relRangeSpec.Filter(cands, now)
		require.Len(t, relRangeRes.Matched, 1)
		assert.Equal(t, "ep-4", relRangeRes.Matched[0].GUID)

		relBareSpec, err := Parse("30d")
		require.NoError(t, err)
		relBareRes := relBareSpec.Filter(cands, now)
		require.Len(t, relBareRes.Matched, 3)
	})
}

func TestParseAndFilterKeywordsAndTranscriptUnavailable(t *testing.T) {
	now := time.Date(2025, 5, 15, 12, 0, 0, 0, time.UTC)
	cands := sampleCandidates()

	t.Run("quoted phrase matches title and stored transcript and flags uningested candidates", func(t *testing.T) {
		spec, err := Parse(`"sleep architecture"`)
		require.NoError(t, err)
		assert.True(t, spec.HasKeywords())

		res := spec.Filter(cands, now)
		require.Len(t, res.Matched, 2)
		assert.Equal(t, "ep-4", res.Matched[0].GUID)
		assert.Equal(t, "ep-3", res.Matched[1].GUID)
		assert.True(t, res.TranscriptUnavailable, "candidates without stored transcript must set TranscriptUnavailable")
	})

	t.Run("no transcript unavailable flag when all evaluated candidates have stored transcripts", func(t *testing.T) {
		stored := []Candidate{
			{GUID: "a", Title: "One", Transcript: "deep sleep architecture discussion", HasStoredTranscript: true},
			{GUID: "b", Title: "Two", Transcript: "other topic", HasStoredTranscript: true},
		}
		spec, err := Parse(`"sleep architecture"`)
		require.NoError(t, err)
		res := spec.Filter(stored, now)
		require.Len(t, res.Matched, 1)
		assert.Equal(t, "a", res.Matched[0].GUID)
		assert.False(t, res.TranscriptUnavailable)
	})

	t.Run("compose count and keyword filter", func(t *testing.T) {
		spec, err := Parse(`-1 "sleep architecture"`)
		require.NoError(t, err)
		res := spec.Filter(cands, now)
		require.Len(t, res.Matched, 1)
		assert.Equal(t, "ep-4", res.Matched[0].GUID)
		assert.True(t, res.TranscriptUnavailable)
	})

	t.Run("keyword matches description case-insensitively", func(t *testing.T) {
		spec, err := Parse("SUNLIGHT")
		require.NoError(t, err)
		res := spec.Filter(cands, now)
		require.Len(t, res.Matched, 1)
		assert.Equal(t, "ep-3", res.Matched[0].GUID)
	})
}

func TestParseAndFilterIndicesAndExplicitIDs(t *testing.T) {
	now := time.Date(2025, 5, 15, 12, 0, 0, 0, time.UTC)
	cands := sampleCandidates()

	t.Run("1-based index ranges", func(t *testing.T) {
		spec, err := Parse("1-2,4")
		require.NoError(t, err)
		res := spec.Filter(cands, now)
		require.Len(t, res.Matched, 3)
		assert.Equal(t, "ep-4", res.Matched[0].GUID)
		assert.Equal(t, "ep-3", res.Matched[1].GUID)
		assert.Equal(t, "ep-1", res.Matched[2].GUID)
	})

	t.Run("explicit case-preserving video ID", func(t *testing.T) {
		spec, err := Parse("youtube:Vid00000002")
		require.NoError(t, err)
		res := spec.Filter(cands, now)
		require.Len(t, res.Matched, 1)
		assert.Equal(t, "ep-2", res.Matched[0].GUID)

		wrongCase, err := Parse("youtube:vid00000002")
		require.NoError(t, err)
		assert.Empty(t, wrongCase.Filter(cands, now).Matched)
	})
}

func TestParseRejectsMalformedSpecs(t *testing.T) {
	badSpecs := []string{
		"",
		"   ",
		"0",
		"-0",
		"latest:0",
		"latest:abc",
		"05-12-2025",
		"2025-13-01",
		"13/05/2025",
		"..",
		"2025-05-10..2025-05-01",
		"foo..bar",
		`"unclosed quote`,
		`""`,
		"-5 10",
		"5-2",
		"id:",
		"???",
		"--unknown",
	}
	for _, raw := range badSpecs {
		t.Run(raw, func(t *testing.T) {
			_, err := Parse(raw)
			require.ErrorIs(t, err, ErrInvalidSpec, "spec %q must be rejected", raw)
		})
	}
}
