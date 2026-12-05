package storage

import (
	"errors"
	"strings"
	"testing"
)

func TestCollectionSettingsValidate(t *testing.T) {
	tests := []struct {
		name     string
		settings CollectionSettings
		wantErr  string // substring; empty means valid
	}{
		{name: "zero value is valid"},
		{name: "full valid set", settings: CollectionSettings{Pipeline: "text.long", Language: "en-US"}},
		{name: "simple language tag", settings: CollectionSettings{Language: "fr"}},
		{name: "three-letter language tag", settings: CollectionSettings{Language: "eng"}},
		{name: "script and region tag", settings: CollectionSettings{Language: "zh-Hans-CN"}},
		{name: "numeric region tag", settings: CollectionSettings{Language: "es-419"}},
		{name: "pipeline with space refused", settings: CollectionSettings{Pipeline: "text long"}, wantErr: "pipeline"},
		{name: "pipeline path refused", settings: CollectionSettings{Pipeline: "../x"}, wantErr: "pipeline"},
		{name: "language single letter refused", settings: CollectionSettings{Language: "e"}, wantErr: "language"},
		{name: "language word refused", settings: CollectionSettings{Language: "english"}, wantErr: "language"},
		{name: "language with space refused", settings: CollectionSettings{Language: "en US"}, wantErr: "language"},
		{name: "language with path refused", settings: CollectionSettings{Language: "../en"}, wantErr: "language"},
		{name: "language trailing dash refused", settings: CollectionSettings{Language: "en-"}, wantErr: "language"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.settings.Validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("Validate accepted %+v, want error containing %q", tc.settings, tc.wantErr)
			}
			if !errors.Is(err, ErrInvalidSettings) {
				t.Errorf("error %v does not wrap ErrInvalidSettings", err)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error %q does not name %q", err, tc.wantErr)
			}
		})
	}
}

func TestParseCollectionSettings(t *testing.T) {
	got, err := ParseCollectionSettings([]byte(`{"pipeline":"p.x","language":"en-GB"}`))
	if err != nil || got.Pipeline != "p.x" || got.Language != "en-GB" {
		t.Fatalf("ParseCollectionSettings = %+v, %v", got, err)
	}
	if got, err := ParseCollectionSettings(nil); err != nil || got != (CollectionSettings{}) {
		t.Errorf("empty input = %+v, %v; want zero value", got, err)
	}
	for _, raw := range []string{
		`{"audio_upload":true}`,
		`{"engine":"none"}`,
		`{"transcript":"local"}`,
		`{"shard_limit":10}`,
	} {
		if _, err := ParseCollectionSettings([]byte(raw)); !errors.Is(err, ErrInvalidSettings) {
			t.Errorf("ParseCollectionSettings(%s) = %v, want ErrInvalidSettings", raw, err)
		}
	}
}

func TestMediumForFeedURL(t *testing.T) {
	for u, want := range map[string]string{
		"https://www.youtube.com/feeds/videos.xml?channel_id=UCabc123": MediumYouTube,
		"https://youtube.com/feeds/videos.xml?playlist_id=PLabc":       MediumYouTube,
		"http://www.youtube.com/feeds/videos.xml?user=someone":         MediumYouTube,
		"https://www.youtube.com/@channel":                             MediumFeed,
		"https://www.youtube.com/watch?v=abc":                          MediumFeed,
		"https://youtu.be/abc":                                         MediumFeed,
		"https://example.com/feeds/videos.xml?channel_id=x":            MediumFeed,
		"https://www.youtube.com.evil.example/feeds/videos.xml?x=1":    MediumFeed,
		"https://example.com/rss":                                      MediumFeed,
		"not a url":                                                    MediumFeed,
		"":                                                             MediumFeed,
	} {
		if got := MediumForFeedURL(u); got != want {
			t.Errorf("MediumForFeedURL(%q) = %q, want %q", u, got, want)
		}
	}
}

func TestCollectionMediumIsValidated(t *testing.T) {
	for _, m := range []string{"", MediumFeed, MediumPodcast, MediumYouTube} {
		if err := (&Collection{Kind: CollectionKindSelection, Medium: m}).ValidateMedium(); err != nil {
			t.Errorf("medium %q refused: %v", m, err)
		}
	}
	for _, m := range []string{"radio", "YouTube", "pod cast"} {
		if err := (&Collection{Kind: CollectionKindSelection, Medium: m}).ValidateMedium(); !errors.Is(err, ErrInvalidCollection) {
			t.Errorf("medium %q = %v, want ErrInvalidCollection", m, err)
		}
	}
}

func TestCollectionKindIsValidated(t *testing.T) {
	for _, c := range []*Collection{
		{Kind: CollectionKindFeed, FeedID: "feed_1"},
		{Kind: CollectionKindSelection},
	} {
		if err := c.ValidateKind(); err != nil {
			t.Errorf("ValidateKind(%+v): %v", c, err)
		}
	}
	for _, c := range []*Collection{
		{Kind: ""},
		{Kind: "folder"},
		{Kind: CollectionKindFeed},
		{Kind: CollectionKindSelection, FeedID: "feed_1"},
	} {
		if err := c.ValidateKind(); !errors.Is(err, ErrInvalidCollection) {
			t.Errorf("ValidateKind(%+v) = %v, want ErrInvalidCollection", c, err)
		}
	}
}
