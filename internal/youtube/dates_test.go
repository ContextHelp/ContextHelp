package youtube

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/providers"
)

func TestPopulateUploadDatesBoundedAndParsed(t *testing.T) {
	datesByURL := map[string]string{
		"https://www.youtube.com/watch?v=Vid00000001": "20250512\n",
		"https://www.youtube.com/watch?v=Vid00000002": "20250501\n",
		"https://www.youtube.com/watch?v=Vid00000003": "NA\n",
		"https://www.youtube.com/watch?v=Vid00000004": "20250401\n",
	}

	var calls [][]string
	runner := func(_ context.Context, name string, args ...string) (string, string, int, error) {
		assert.Equal(t, YTDLPBinary, name)
		if slices.Equal(args, []string{"--version"}) {
			return "2026.11.23\n", "", 0, nil
		}
		calls = append(calls, append([]string(nil), args...))
		assert.Contains(t, args, "--skip-download")
		assert.Contains(t, args, "--no-playlist")
		target := args[len(args)-1]
		return datesByURL[target], "", 0, nil
	}
	ctx := providers.WithCommandRunner(context.Background(), runner)

	items := []BackfillItem{
		{VideoID: "Vid00000001", Link: "https://www.youtube.com/watch?v=Vid00000001"},
		{VideoID: "Vid00000002", Link: "https://www.youtube.com/watch?v=Vid00000002"},
		{VideoID: "Vid00000003", Link: "https://www.youtube.com/watch?v=Vid00000003"},
		{VideoID: "Vid00000004", Link: "https://www.youtube.com/watch?v=Vid00000004"},
	}

	res, err := PopulateUploadDates(ctx, items, DateLookupOptions{MaxLookups: 3})
	require.NoError(t, err)
	assert.Equal(t, 3, res.DateLookups)
	assert.True(t, res.DateLookupCapped)
	assert.Len(t, calls, 3)

	assert.Equal(t, "2025-05-12T00:00:00Z", res.Items[0].Published)
	assert.Equal(t, "2025-05-01T00:00:00Z", res.Items[1].Published)
	assert.Empty(t, res.Items[2].Published, "NA upload_date must remain empty")
	assert.Empty(t, res.Items[3].Published, "items past lookup cap must remain untouched")
}

func TestPopulateUploadDatesEarlyStopBeforeWindow(t *testing.T) {
	datesByURL := map[string]string{
		"https://www.youtube.com/watch?v=VidA": "20250512\n",
		"https://www.youtube.com/watch?v=VidB": "20250420\n",
		"https://www.youtube.com/watch?v=VidC": "20250401\n",
	}

	var lookups int
	runner := func(_ context.Context, _ string, args ...string) (string, string, int, error) {
		if slices.Equal(args, []string{"--version"}) {
			return "2026.11.23\n", "", 0, nil
		}
		lookups++
		return datesByURL[args[len(args)-1]], "", 0, nil
	}
	ctx := providers.WithCommandRunner(context.Background(), runner)

	items := []BackfillItem{
		{VideoID: "VidA", Link: "https://www.youtube.com/watch?v=VidA"},
		{VideoID: "VidB", Link: "https://www.youtube.com/watch?v=VidB"},
		{VideoID: "VidC", Link: "https://www.youtube.com/watch?v=VidC"},
	}

	cutoff := time.Date(2025, 5, 1, 0, 0, 0, 0, time.UTC)
	res, err := PopulateUploadDates(ctx, items, DateLookupOptions{
		MaxLookups:      10,
		EarlyStopBefore: cutoff,
	})
	require.NoError(t, err)
	assert.Equal(t, 2, res.DateLookups)
	assert.Equal(t, 2, lookups)
	assert.False(t, res.DateLookupCapped)
	assert.Equal(t, "2025-05-12T00:00:00Z", res.Items[0].Published)
	assert.Equal(t, "2025-04-20T00:00:00Z", res.Items[1].Published)
	assert.Empty(t, res.Items[2].Published)
}

func TestPopulateUploadDatesSkipsAlreadyDatedItems(t *testing.T) {
	called := false
	runner := func(_ context.Context, _ string, _ ...string) (string, string, int, error) {
		called = true
		return "", "", 0, nil
	}
	ctx := providers.WithCommandRunner(context.Background(), runner)

	items := []BackfillItem{
		{VideoID: "VidA", Published: "2025-05-12T00:00:00Z"},
	}
	res, err := PopulateUploadDates(ctx, items, DateLookupOptions{})
	require.NoError(t, err)
	assert.False(t, called)
	assert.Equal(t, 0, res.DateLookups)
	assert.False(t, res.DateLookupCapped)
}

func TestPopulateUploadDatesClassifiesErrorWithoutRawStderr(t *testing.T) {
	const stderrMarker = "unfiltered-stderr-detail"
	runner := func(_ context.Context, _ string, args ...string) (string, string, int, error) {
		if slices.Equal(args, []string{"--version"}) {
			return "2026.11.23\n", "", 0, nil
		}
		return "", "ERROR: HTTP Error 429: Too Many Requests " + stderrMarker, 1, errors.New("exit status 1")
	}
	ctx := providers.WithCommandRunner(context.Background(), runner)

	_, err := PopulateUploadDates(ctx, []BackfillItem{{VideoID: "VidA"}}, DateLookupOptions{MaxLookups: 5})
	require.ErrorIs(t, err, ErrRateLimited)
	assert.NotContains(t, err.Error(), stderrMarker)
}

func TestParseVideoURLCasePreserving(t *testing.T) {
	cases := []struct {
		raw  string
		want string
		ok   bool
	}{
		{"https://www.youtube.com/watch?v=AbCdEf12345", "AbCdEf12345", true},
		{"https://youtube.com/watch?v=abcdef12345&t=120", "abcdef12345", true},
		{"https://youtu.be/dQw4w9WgXcQ?si=test", "dQw4w9WgXcQ", true},
		{"https://www.youtube.com/shorts/AbC_123-XyZ", "AbC_123-XyZ", true},
		{"https://www.youtube.com/embed/AbCdEf12345", "AbCdEf12345", true},
		{"https://m.youtube.com/watch?v=MixedCase99", "MixedCase99", true},
		{"https://www.youtube.com/@example", "", false},
		{"https://www.youtube.com/channel/UC123456", "", false},
		{"https://www.youtube.com/playlist?list=PL123", "", false},
		{"https://example.com/watch?v=AbCdEf12345", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			got, ok := ParseVideoURL(tc.raw)
			assert.Equal(t, tc.ok, ok)
			assert.Equal(t, tc.want, got)
		})
	}
}
