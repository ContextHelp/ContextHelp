package youtube

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/providers"
)

func loadFlatFixture(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("testdata/ytdlp-flat-sample.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return string(b)
}

func TestVideoIdentityCasePreserving(t *testing.T) {
	upper := "AbCdEf12345"
	lower := "abcdef12345"

	if got := VideoGUID(upper); got != "yt:video:AbCdEf12345" {
		t.Fatalf("VideoGUID(%q) = %q", upper, got)
	}
	if got := VideoSourceKey(upper); got != "youtube:AbCdEf12345" {
		t.Fatalf("VideoSourceKey(%q) = %q", upper, got)
	}
	if VideoGUID(upper) == VideoGUID(lower) {
		t.Fatal("VideoGUID must preserve case")
	}
	if VideoSourceKey(upper) == VideoSourceKey(lower) {
		t.Fatal("VideoSourceKey must preserve case")
	}
	if got := ExtractVideoID("yt:video:AbCdEf12345"); got != upper {
		t.Errorf("ExtractVideoID(guid) = %q, want %q", got, upper)
	}
	if got := ExtractVideoID("youtube:AbCdEf12345"); got != upper {
		t.Errorf("ExtractVideoID(source_key) = %q, want %q", got, upper)
	}
	if VideoGUID("  ") != "" || VideoSourceKey("") != "" || WatchURL("") != "" {
		t.Error("blank ID must return empty string")
	}
}

func TestResolveFeedURLDirectAndPassthrough(t *testing.T) {
	// Direct resolutions must never invoke yt-dlp.
	failRunner := func(_ context.Context, name string, args ...string) (string, string, int, error) {
		t.Fatalf("unexpected subprocess call: %s %v", name, args)
		return "", "", -1, errors.New("unexpected")
	}
	ctx := providers.WithCommandRunner(context.Background(), failRunner)

	cases := []struct {
		name       string
		in         string
		wantYT     bool
		wantFeed   string
		wantSource string
		wantCh     string
		wantPL     string
	}{
		{
			name:       "channel URL",
			in:         "https://www.youtube.com/channel/UCSHZKyawb77ixDdsGog4iWA",
			wantYT:     true,
			wantFeed:   "https://www.youtube.com/feeds/videos.xml?channel_id=UCSHZKyawb77ixDdsGog4iWA",
			wantSource: "https://www.youtube.com/channel/UCSHZKyawb77ixDdsGog4iWA",
			wantCh:     "UCSHZKyawb77ixDdsGog4iWA",
		},
		{
			name:       "channel videos tab URL",
			in:         "https://youtube.com/channel/UCSHZKyawb77ixDdsGog4iWA/videos",
			wantYT:     true,
			wantFeed:   "https://www.youtube.com/feeds/videos.xml?channel_id=UCSHZKyawb77ixDdsGog4iWA",
			wantSource: "https://youtube.com/channel/UCSHZKyawb77ixDdsGog4iWA/videos",
			wantCh:     "UCSHZKyawb77ixDdsGog4iWA",
		},
		{
			name:       "playlist URL",
			in:         "https://www.youtube.com/playlist?list=PL123AbC_xyz",
			wantYT:     true,
			wantFeed:   "https://www.youtube.com/feeds/videos.xml?playlist_id=PL123AbC_xyz",
			wantSource: "https://www.youtube.com/playlist?list=PL123AbC_xyz",
			wantPL:     "PL123AbC_xyz",
		},
		{
			name:       "watch URL with explicit playlist list param",
			in:         "https://www.youtube.com/watch?v=v1X9Fqs5a14&list=UU_abc123",
			wantYT:     true,
			wantFeed:   "https://www.youtube.com/feeds/videos.xml?playlist_id=UU_abc123",
			wantSource: "https://www.youtube.com/playlist?list=UU_abc123",
			wantPL:     "UU_abc123",
		},
		{
			name:       "official Atom channel feed passthrough",
			in:         "https://www.youtube.com/feeds/videos.xml?channel_id=UCSHZKyawb77ixDdsGog4iWA",
			wantYT:     true,
			wantFeed:   "https://www.youtube.com/feeds/videos.xml?channel_id=UCSHZKyawb77ixDdsGog4iWA",
			wantSource: "https://www.youtube.com/channel/UCSHZKyawb77ixDdsGog4iWA/videos",
			wantCh:     "UCSHZKyawb77ixDdsGog4iWA",
		},
		{
			name:       "official Atom playlist feed passthrough",
			in:         "https://www.youtube.com/feeds/videos.xml?playlist_id=PLabc123",
			wantYT:     true,
			wantFeed:   "https://www.youtube.com/feeds/videos.xml?playlist_id=PLabc123",
			wantSource: "https://www.youtube.com/playlist?list=PLabc123",
			wantPL:     "PLabc123",
		},
		{
			name:     "non-YouTube feed untouched",
			in:       "https://example.com/feed.xml",
			wantYT:   false,
			wantFeed: "https://example.com/feed.xml",
		},
		{
			name:     "lookalike evil host untouched",
			in:       "https://www.youtube.com.evil.example/channel/UCabc",
			wantYT:   false,
			wantFeed: "https://www.youtube.com.evil.example/channel/UCabc",
		},
		{
			name:     "single video watch URL without list untouched",
			in:       "https://www.youtube.com/watch?v=v1X9Fqs5a14",
			wantYT:   false,
			wantFeed: "https://www.youtube.com/watch?v=v1X9Fqs5a14",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveFeedURL(ctx, tc.in)
			if err != nil {
				t.Fatalf("ResolveFeedURL(%q): %v", tc.in, err)
			}
			if got.IsYouTube != tc.wantYT {
				t.Errorf("IsYouTube = %v, want %v", got.IsYouTube, tc.wantYT)
			}
			if got.FeedURL != tc.wantFeed {
				t.Errorf("FeedURL = %q, want %q", got.FeedURL, tc.wantFeed)
			}
			if tc.wantSource != "" && got.SourceURL != tc.wantSource {
				t.Errorf("SourceURL = %q, want %q", got.SourceURL, tc.wantSource)
			}
			if got.ChannelID != tc.wantCh {
				t.Errorf("ChannelID = %q, want %q", got.ChannelID, tc.wantCh)
			}
			if got.PlaylistID != tc.wantPL {
				t.Errorf("PlaylistID = %q, want %q", got.PlaylistID, tc.wantPL)
			}
		})
	}
}

func TestResolveFeedURLHandleViaYTDLP(t *testing.T) {
	fixture := loadFlatFixture(t)
	var calls [][]string

	runner := func(_ context.Context, name string, args ...string) (string, string, int, error) {
		argv := append([]string{name}, args...)
		calls = append(calls, argv)
		if slices.Equal(args, []string{"--version"}) {
			return "2026.11.15\n", "", 0, nil
		}
		return fixture, "", 0, nil
	}
	ctx := providers.WithCommandRunner(context.Background(), runner)

	for _, input := range []string{
		"https://www.youtube.com/@lexfridman",
		"https://www.youtube.com/@lexfridman/videos",
		"https://www.youtube.com/c/LexFridman",
		"https://www.youtube.com/user/lexfridman",
	} {
		t.Run(input, func(t *testing.T) {
			calls = nil
			got, err := ResolveFeedURL(ctx, input)
			if err != nil {
				t.Fatalf("ResolveFeedURL(%q): %v", input, err)
			}
			if !got.IsYouTube {
				t.Fatal("expected IsYouTube=true")
			}
			wantFeed := "https://www.youtube.com/feeds/videos.xml?channel_id=UCSHZKyawb77ixDdsGog4iWA"
			if got.FeedURL != wantFeed {
				t.Errorf("FeedURL = %q, want %q", got.FeedURL, wantFeed)
			}
			if got.SourceURL != input {
				t.Errorf("SourceURL = %q, want original %q", got.SourceURL, input)
			}
			if got.ChannelID != "UCSHZKyawb77ixDdsGog4iWA" {
				t.Errorf("ChannelID = %q", got.ChannelID)
			}
			if got.Title != "Lex Fridman" {
				t.Errorf("Title = %q, want Lex Fridman", got.Title)
			}
			wantFlat := []string{"yt-dlp", "--flat-playlist", "--playlist-end", "1", "-J", input}
			if len(calls) != 2 || !slices.Equal(calls[1], wantFlat) {
				t.Fatalf("calls = %v, want second call %v", calls, wantFlat)
			}
		})
	}
}

func TestCheckYTDLPVersion(t *testing.T) {
	t.Run("accepts minimum and newer", func(t *testing.T) {
		for _, ver := range []string{"2026.11.01", "2026.11.15", "2026.11.23.1", "2027.01.02"} {
			ctx := providers.WithCommandRunner(context.Background(), func(_ context.Context, _ string, _ ...string) (string, string, int, error) {
				return ver + "\n", "", 0, nil
			})
			got, err := CheckYTDLPVersion(ctx)
			if err != nil {
				t.Fatalf("CheckYTDLPVersion(%q): unexpected err %v", ver, err)
			}
			if got != ver {
				t.Errorf("got %q, want %q", got, ver)
			}
		}
	})

	t.Run("rejects older version with actionable hint", func(t *testing.T) {
		ctx := providers.WithCommandRunner(context.Background(), func(_ context.Context, _ string, _ ...string) (string, string, int, error) {
			return "2026.10.01\n", "", 0, nil
		})
		_, err := CheckYTDLPVersion(ctx)
		if !errors.Is(err, ErrYTDLPOutdated) {
			t.Fatalf("err = %v, want ErrYTDLPOutdated", err)
		}
		if !strings.Contains(err.Error(), MinYTDLPVersion) || !strings.Contains(err.Error(), "yt-dlp -U") {
			t.Errorf("error should name %s and upgrade hint, got: %v", MinYTDLPVersion, err)
		}
	})

	t.Run("rejects missing binary with install hint", func(t *testing.T) {
		ctx := providers.WithCommandRunner(context.Background(), func(_ context.Context, _ string, _ ...string) (string, string, int, error) {
			return "", "", -1, exec.ErrNotFound
		})
		_, err := CheckYTDLPVersion(ctx)
		if !errors.Is(err, ErrYTDLPNotInstalled) {
			t.Fatalf("err = %v, want ErrYTDLPNotInstalled", err)
		}
		if !strings.Contains(err.Error(), MinYTDLPVersion) || !strings.Contains(err.Error(), "install") {
			t.Errorf("error should name %s and install hint, got: %v", MinYTDLPVersion, err)
		}
	})
}

func TestListBackfillMetadataOnlyAndEmptyPublished(t *testing.T) {
	fixture := loadFlatFixture(t)
	var flatArgs []string

	runner := func(_ context.Context, name string, args ...string) (string, string, int, error) {
		if slices.Equal(args, []string{"--version"}) {
			return "2026.11.15\n", "", 0, nil
		}
		flatArgs = append([]string{name}, args...)
		return fixture, "", 0, nil
	}
	ctx := providers.WithCommandRunner(context.Background(), runner)

	sourceURL := "https://www.youtube.com/@lexfridman/videos"
	listing, err := ListBackfill(ctx, sourceURL, 5)
	if err != nil {
		t.Fatalf("ListBackfill: %v", err)
	}

	wantArgs := []string{"yt-dlp", "--flat-playlist", "--playlist-end", "5", "-J", sourceURL}
	if !slices.Equal(flatArgs, wantArgs) {
		t.Fatalf("argv = %v, want %v", flatArgs, wantArgs)
	}
	if listing.ChannelID != "UCSHZKyawb77ixDdsGog4iWA" {
		t.Errorf("ChannelID = %q", listing.ChannelID)
	}
	if len(listing.Items) != 2 {
		t.Fatalf("len(Items) = %d, want 2", len(listing.Items))
	}

	first := listing.Items[0]
	if first.VideoID != "v1X9Fqs5a14" {
		t.Errorf("VideoID = %q", first.VideoID)
	}
	if first.GUID != "yt:video:v1X9Fqs5a14" {
		t.Errorf("GUID = %q", first.GUID)
	}
	if first.SourceKey != "youtube:v1X9Fqs5a14" {
		t.Errorf("SourceKey = %q", first.SourceKey)
	}
	if first.Link != "https://www.youtube.com/watch?v=v1X9Fqs5a14" {
		t.Errorf("Link = %q", first.Link)
	}
	if first.ChannelID != "UCSHZKyawb77ixDdsGog4iWA" {
		t.Errorf("ChannelID = %q", first.ChannelID)
	}
	if first.Duration != 12074 {
		t.Errorf("Duration = %d, want 12074", first.Duration)
	}
	if first.Thumbnail != "https://i.ytimg.com/vi/v1X9Fqs5a14/hq720.jpg" {
		t.Errorf("Thumbnail = %q, want highest-width thumbnail", first.Thumbnail)
	}
	if first.Published != "" {
		t.Errorf("Published = %q, want empty string when flat metadata has no timestamp", first.Published)
	}
	if listing.Items[1].Published != "" {
		t.Errorf("Items[1].Published = %q, want empty string", listing.Items[1].Published)
	}
}

func TestListBackfillClassifiesErrorsWithoutLeakingRawStderr(t *testing.T) {
	const stderrMarker = "unfiltered-stderr-detail"

	cases := []struct {
		name   string
		stderr string
		want   error
	}{
		{
			name:   "404 nonexistent channel",
			stderr: "ERROR: [youtube:tab] @doesnotexist: HTTP Error 404: Not Found " + stderrMarker,
			want:   ErrNotFound,
		},
		{
			name:   "network proxy cut",
			stderr: "ERROR: [youtube:tab] @lex: Unable to connect to proxy " + stderrMarker,
			want:   ErrNetwork,
		},
		{
			name:   "private playlist auth",
			stderr: "ERROR: [youtube:tab] PL123: This playlist is private. Sign in to confirm " + stderrMarker,
			want:   ErrAuthRequired,
		},
		{
			name:   "rate limited 429",
			stderr: "ERROR: HTTP Error 429: Too Many Requests " + stderrMarker,
			want:   ErrRateLimited,
		},
		{
			name:   "unclassified exit 1",
			stderr: "ERROR: unexpected extractor crash " + stderrMarker,
			want:   ErrYTDLPFailed,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner := func(_ context.Context, _ string, args ...string) (string, string, int, error) {
				if slices.Equal(args, []string{"--version"}) {
					return "2026.11.15\n", "", 0, nil
				}
				return "null\n", tc.stderr, 1, errors.New("exit status 1")
			}
			ctx := providers.WithCommandRunner(context.Background(), runner)

			_, err := ListBackfill(ctx, "https://www.youtube.com/@broken/videos", 5)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if strings.Contains(err.Error(), stderrMarker) {
				t.Errorf("error leaked raw stderr: %v", err)
			}
		})
	}
}
