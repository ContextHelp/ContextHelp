package youtube

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/providers"
)

func vttFormat(u string) []SubtitleFormat {
	return []SubtitleFormat{{Ext: "vtt", URL: u}}
}

func assertSelectedTrack(t *testing.T, info VideoCaptionInfo, preferredLang string, wantKind TrackKind, wantLang string) {
	t.Helper()
	track, ok := SelectCaptionTrack(info, preferredLang)
	if !ok {
		t.Fatalf("SelectCaptionTrack(pref=%q): expected %s %s, got none", preferredLang, wantKind, wantLang)
	}
	if track.Kind != wantKind || track.Lang != wantLang {
		t.Errorf("SelectCaptionTrack(pref=%q) = %+v, want %s %s", preferredLang, track, wantKind, wantLang)
	}
}

func assertNoCaptionTrack(t *testing.T, info VideoCaptionInfo, preferredLang string) {
	t.Helper()
	if track, ok := SelectCaptionTrack(info, preferredLang); ok {
		t.Errorf("SelectCaptionTrack(pref=%q) = %+v, want no track", preferredLang, track)
	}
}

func TestSelectCaptionTrackPriorityRules(t *testing.T) {
	t.Run("publisher manual beats automatic for same language", func(t *testing.T) {
		info := VideoCaptionInfo{
			Language: "en",
			Subtitles: map[string][]SubtitleFormat{
				"en": vttFormat("https://www.youtube.com/api/timedtext?v=abc&lang=en&fmt=vtt"),
			},
			AutomaticCaptions: map[string][]SubtitleFormat{
				"en":      vttFormat("https://www.youtube.com/api/timedtext?v=abc&lang=en&kind=asr&fmt=vtt"),
				"en-orig": vttFormat("https://www.youtube.com/api/timedtext?v=abc&lang=en&kind=asr&fmt=vtt"),
			},
		}
		assertSelectedTrack(t, info, "", TrackManual, "en")
	})

	t.Run("collection preferred language beats video original language", func(t *testing.T) {
		info := VideoCaptionInfo{
			Language: "en",
			Subtitles: map[string][]SubtitleFormat{
				"en": vttFormat("https://www.youtube.com/api/timedtext?v=abc&lang=en&fmt=vtt"),
				"fr": vttFormat("https://www.youtube.com/api/timedtext?v=abc&lang=fr&fmt=vtt"),
			},
			AutomaticCaptions: map[string][]SubtitleFormat{
				"en": vttFormat("https://www.youtube.com/api/timedtext?v=abc&lang=en&kind=asr&fmt=vtt"),
			},
		}
		assertSelectedTrack(t, info, "fr", TrackManual, "fr")
	})

	t.Run("exact regional subtag beats primary and primary matches regional", func(t *testing.T) {
		info := VideoCaptionInfo{
			Language: "fr",
			Subtitles: map[string][]SubtitleFormat{
				"fr":    vttFormat("https://www.youtube.com/api/timedtext?v=abc&lang=fr&fmt=vtt"),
				"fr-CA": vttFormat("https://www.youtube.com/api/timedtext?v=abc&lang=fr-CA&fmt=vtt"),
				"fr-FR": vttFormat("https://www.youtube.com/api/timedtext?v=abc&lang=fr-FR&fmt=vtt"),
			},
		}
		assertSelectedTrack(t, info, "fr-CA", TrackManual, "fr-CA")

		regionalOnly := VideoCaptionInfo{
			Language: "en",
			Subtitles: map[string][]SubtitleFormat{
				"fr-FR": vttFormat("https://www.youtube.com/api/timedtext?v=abc&lang=fr-FR&fmt=vtt"),
			},
		}
		assertSelectedTrack(t, regionalOnly, "fr", TrackManual, "fr-FR")
	})

	t.Run("auto-translated tlang track is never selected", func(t *testing.T) {
		info := VideoCaptionInfo{
			Language: "en",
			AutomaticCaptions: map[string][]SubtitleFormat{
				"en": vttFormat("https://www.youtube.com/api/timedtext?v=abc&lang=en&kind=asr&fmt=vtt"),
				"fr": vttFormat("https://www.youtube.com/api/timedtext?v=abc&lang=en&kind=asr&tlang=fr&fmt=vtt"),
			},
		}
		assertSelectedTrack(t, info, "fr", TrackAutomatic, "en")
	})

	t.Run("automatic track in different language than video original is rejected even without tlang param", func(t *testing.T) {
		info := VideoCaptionInfo{
			Language: "en",
			AutomaticCaptions: map[string][]SubtitleFormat{
				"en": vttFormat("https://example.invalid/en.vtt"),
				"fr": vttFormat("https://example.invalid/fr.vtt"),
			},
		}
		assertSelectedTrack(t, info, "fr", TrackAutomatic, "en")
	})

	t.Run("only auto-translated tracks returns no captions", func(t *testing.T) {
		info := VideoCaptionInfo{
			Language: "en",
			AutomaticCaptions: map[string][]SubtitleFormat{
				"en": vttFormat("https://www.youtube.com/api/timedtext?v=abc&lang=es&tlang=en&fmt=vtt"),
				"fr": vttFormat("https://www.youtube.com/api/timedtext?v=abc&lang=es&tlang=fr&fmt=vtt"),
			},
		}
		assertNoCaptionTrack(t, info, "fr")
	})

	t.Run("unset video language detects -orig auto track and ignores translated en", func(t *testing.T) {
		info := VideoCaptionInfo{
			Language: "",
			AutomaticCaptions: map[string][]SubtitleFormat{
				"es-orig": vttFormat("https://www.youtube.com/api/timedtext?v=abc&lang=es&kind=asr&fmt=vtt"),
				"en":      vttFormat("https://www.youtube.com/api/timedtext?v=abc&lang=es&kind=asr&tlang=en&fmt=vtt"),
			},
		}
		assertSelectedTrack(t, info, "", TrackAutomatic, "es-orig")
	})

	t.Run("en fallback applies only when original language is unset", func(t *testing.T) {
		withOrig := VideoCaptionInfo{
			Language: "de",
			Subtitles: map[string][]SubtitleFormat{
				"en": vttFormat("https://www.youtube.com/api/timedtext?v=abc&lang=en&fmt=vtt"),
			},
		}
		assertNoCaptionTrack(t, withOrig, "")

		withoutOrig := VideoCaptionInfo{
			Language: "",
			Subtitles: map[string][]SubtitleFormat{
				"en": vttFormat("https://www.youtube.com/api/timedtext?v=abc&lang=en&fmt=vtt"),
			},
		}
		assertSelectedTrack(t, withoutOrig, "", TrackManual, "en")
	})

	t.Run("live_chat and non-vtt tracks are ignored", func(t *testing.T) {
		info := VideoCaptionInfo{
			Language: "en",
			Subtitles: map[string][]SubtitleFormat{
				"live_chat": {{Ext: "json", URL: "https://www.youtube.com/live_chat"}},
				"en":        {{Ext: "srv3", URL: "https://www.youtube.com/api/timedtext?fmt=srv3"}},
			},
		}
		assertNoCaptionTrack(t, info, "en")
	})
}

func TestFetchCaptionsSkipDownloadAndTempCleanup(t *testing.T) {
	const sampleVTT = "WEBVTT\n\n00:00:00.000 --> 00:00:02.000\nHello captions.\n"
	const metaJSON = `{
		"id": "AbCdEf12345",
		"title": "Systems Talk",
		"description": "Show notes description",
		"channel_id": "UC12345",
		"channel": "Tech Channel",
		"language": "en",
		"duration": 180.4,
		"subtitles": {
			"fr": [{"ext": "vtt", "url": "https://www.youtube.com/api/timedtext?v=AbCdEf12345&lang=fr&fmt=vtt"}],
			"en": [{"ext": "vtt", "url": "https://www.youtube.com/api/timedtext?v=AbCdEf12345&lang=en&fmt=vtt"}]
		},
		"automatic_captions": {
			"en": [{"ext": "vtt", "url": "https://www.youtube.com/api/timedtext?v=AbCdEf12345&lang=en&kind=asr&fmt=vtt"}]
		}
	}`

	var calls [][]string
	var createdTmpDir string
	var observedPerm os.FileMode

	runner := func(_ context.Context, name string, args ...string) (string, string, int, error) {
		calls = append(calls, append([]string{name}, args...))
		if slices.Equal(args, []string{"--version"}) {
			return "2026.11.23\n", "", 0, nil
		}
		if slices.Contains(args, "-J") {
			return metaJSON, "", 0, nil
		}
		outIdx := slices.Index(args, "-o")
		if outIdx < 0 || outIdx+1 >= len(args) {
			t.Fatalf("missing -o template in args: %v", args)
		}
		createdTmpDir = filepath.Dir(args[outIdx+1])
		st, err := os.Stat(createdTmpDir)
		if err != nil {
			t.Fatalf("stat temp dir: %v", err)
		}
		observedPerm = st.Mode().Perm()
		if err := os.WriteFile(filepath.Join(createdTmpDir, "AbCdEf12345.fr.vtt"), []byte(sampleVTT), 0o600); err != nil {
			t.Fatalf("write fake vtt: %v", err)
		}
		return "", "", 0, nil
	}

	ctx := providers.WithCommandRunner(context.Background(), runner)
	res, err := FetchCaptions(ctx, "https://www.youtube.com/watch?v=AbCdEf12345", "fr")
	if err != nil {
		t.Fatalf("FetchCaptions: %v", err)
	}
	if !res.HasCaptions {
		t.Fatal("expected HasCaptions=true")
	}
	if res.Track.Kind != TrackManual || res.Track.Lang != "fr" {
		t.Errorf("track = %+v, want manual fr", res.Track)
	}
	if string(res.VTTBytes) != sampleVTT {
		t.Errorf("VTTBytes = %q, want %q", string(res.VTTBytes), sampleVTT)
	}
	if len(calls) != 3 {
		t.Fatalf("expected 3 yt-dlp calls (version, metadata, caption), got %d: %v", len(calls), calls)
	}
	for i := 1; i < len(calls); i++ {
		if !slices.Contains(calls[i], "--skip-download") {
			t.Errorf("call %d missing --skip-download: %v", i, calls[i])
		}
	}
	if !slices.Contains(calls[2], "--write-subs") || slices.Contains(calls[2], "--write-auto-subs") {
		t.Errorf("manual track call should pass --write-subs only: %v", calls[2])
	}
	if observedPerm != 0o700 {
		t.Errorf("temp dir mode = %o, want 700", observedPerm)
	}
	if _, err := os.Stat(createdTmpDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("temp dir %s was not cleaned up (stat err=%v)", createdTmpDir, err)
	}
}

func TestFetchCaptionsNoTracksSkipsDownloadStep(t *testing.T) {
	const metaJSON = `{
		"id": "NoCap123456",
		"title": "Silent Video",
		"description": "Original show notes",
		"language": "en",
		"subtitles": {},
		"automatic_captions": {}
	}`
	var calls int
	runner := func(_ context.Context, _ string, args ...string) (string, string, int, error) {
		calls++
		if slices.Equal(args, []string{"--version"}) {
			return "2026.11.23\n", "", 0, nil
		}
		return metaJSON, "", 0, nil
	}
	res, err := FetchCaptions(providers.WithCommandRunner(context.Background(), runner), "https://www.youtube.com/watch?v=NoCap123456", "")
	if err != nil {
		t.Fatalf("FetchCaptions: %v", err)
	}
	if res.HasCaptions {
		t.Fatal("expected HasCaptions=false")
	}
	if res.Info.Title != "Silent Video" {
		t.Errorf("title = %q", res.Info.Title)
	}
	if calls != 2 {
		t.Errorf("calls = %d, want 2 (version + metadata only)", calls)
	}
}

func TestFetchCaptionsErrorsAndClassification(t *testing.T) {
	const stderrMarker = "unfiltered-stderr-detail"

	t.Run("outdated yt-dlp fails with minimum version", func(t *testing.T) {
		ctx := providers.WithCommandRunner(context.Background(), func(_ context.Context, _ string, _ ...string) (string, string, int, error) {
			return "2026.10.01\n", "", 0, nil
		})
		_, err := FetchCaptions(ctx, "https://www.youtube.com/watch?v=AbCdEf12345", "")
		if !errors.Is(err, ErrYTDLPOutdated) {
			t.Fatalf("err = %v, want ErrYTDLPOutdated", err)
		}
		if !strings.Contains(err.Error(), MinYTDLPVersion) {
			t.Errorf("err = %q, want min version %s", err.Error(), MinYTDLPVersion)
		}
	})

	t.Run("missing yt-dlp fails with minimum version", func(t *testing.T) {
		ctx := providers.WithCommandRunner(context.Background(), func(_ context.Context, _ string, _ ...string) (string, string, int, error) {
			return "", "", -1, exec.ErrNotFound
		})
		_, err := FetchCaptions(ctx, "https://www.youtube.com/watch?v=AbCdEf12345", "")
		if !errors.Is(err, ErrYTDLPNotInstalled) {
			t.Fatalf("err = %v, want ErrYTDLPNotInstalled", err)
		}
	})

	for _, tc := range []struct {
		name   string
		stderr string
		want   error
	}{
		{"unavailable video", "ERROR: [youtube] AbCdEf12345: Video unavailable " + stderrMarker, ErrNotFound},
		{"network error", "ERROR: Unable to connect to proxy " + stderrMarker, ErrNetwork},
		{"private video", "ERROR: Private video. Sign in if you have been granted access " + stderrMarker, ErrAuthRequired},
		{"rate limited", "ERROR: HTTP Error 429: Too Many Requests " + stderrMarker, ErrRateLimited},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := providers.WithCommandRunner(context.Background(), func(_ context.Context, _ string, args ...string) (string, string, int, error) {
				if slices.Equal(args, []string{"--version"}) {
					return "2026.11.23\n", "", 0, nil
				}
				return "", tc.stderr, 1, errors.New("exit status 1")
			})
			_, err := FetchCaptions(ctx, "https://www.youtube.com/watch?v=AbCdEf12345", "")
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if strings.Contains(err.Error(), stderrMarker) {
				t.Errorf("error leaked raw stderr: %v", err)
			}
		})
	}
}
