package doclang

import (
	"errors"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolve_Cascade(t *testing.T) {
	cases := []struct {
		name       string
		request    string
		configured string
		want       string
	}{
		{"nothing set falls to en", "", "", "en"},
		{"config used", "", "fr", "fr"},
		{"request beats config", "de", "fr", "de"},
		{"request alone", "es", "", "es"},
		{"case and space are normalised", " FR ", "", "fr"},
		{"config case normalised", "", "PT", "pt"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Resolve(tc.request, tc.configured)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestResolve_RejectsUnsupported(t *testing.T) {
	for _, bad := range []string{"xx", "fra", "en-US", "english", "ja", "12"} {
		t.Run(bad, func(t *testing.T) {
			_, err := Resolve(bad, "fr")
			require.Error(t, err)
			var ue *UnsupportedLanguageError
			require.True(t, errors.As(err, &ue))
			assert.Equal(t, bad, ue.Code)
			for _, c := range Codes() {
				assert.Contains(t, err.Error(), c, "message lists every supported code")
			}
		})
	}
	// A bad configured value is rejected even when the request is fine.
	_, err := Resolve("", "xx")
	require.Error(t, err)
}

func TestSupported(t *testing.T) {
	for _, c := range Codes() {
		assert.True(t, Supported(c), c)
	}
	assert.False(t, Supported(""))
	assert.False(t, Supported("xx"))
}

// Every code Detect can name has a complete fixed-string row, and the
// table names no other code.
func TestFixedStrings_EveryCodeComplete(t *testing.T) {
	for _, code := range Codes() {
		t.Run(code, func(t *testing.T) {
			fs, ok := FixedStringsFor(code)
			require.True(t, ok)
			v := reflect.ValueOf(fs)
			for i := 0; i < v.NumField(); i++ {
				assert.NotEmpty(t, v.Field(i).String(), "%s.%s", code, v.Type().Field(i).Name)
			}
		})
	}
	assert.Len(t, fixedStrings, len(Codes()), "table has a row per supported code and no extras")
	_, ok := FixedStringsFor("xx")
	assert.False(t, ok)
}

func TestFixedStrings_ConflictMarkerIsBracketed(t *testing.T) {
	for _, code := range Codes() {
		fs, _ := FixedStringsFor(code)
		assert.Regexp(t, `^\[[^\]]+\]$`, fs.ConflictMarker, code)
	}
	en, _ := FixedStringsFor("en")
	assert.Equal(t, "[conflict]", en.ConflictMarker)
	assert.Equal(t, "Sources", en.Sources)
	assert.Equal(t, "not checked", en.NotChecked)
}

func TestFixedStrings_ComposeMarkersAndCounts(t *testing.T) {
	for _, code := range Codes() {
		fs, _ := FixedStringsFor(code)
		assert.Regexp(t, `^\[[^\]]+\]$`, fs.UpdateMarker, code)
		assert.Contains(t, fs.NotCheckedFor, "%d", code)
	}
}

func TestNameOf(t *testing.T) {
	assert.Equal(t, "French", NameOf("fr"))
	assert.Equal(t, "English", NameOf(" EN "))
	assert.Equal(t, "xx", NameOf("xx"))
	for _, code := range Codes() {
		assert.NotEqual(t, code, NameOf(code), code)
	}
}

func TestLanguageName_EveryLanguageInEveryLanguage(t *testing.T) {
	for _, in := range Codes() {
		seen := map[string]bool{}
		for _, code := range Codes() {
			n := LanguageName(in, code)
			assert.NotEmpty(t, n, "%s in %s", code, in)
			assert.False(t, seen[n], "%s: two languages named %q", in, n)
			seen[n] = true
		}
	}
	assert.Equal(t, "French", LanguageName("en", "fr"))
	assert.Equal(t, "anglais", LanguageName("fr", "en"))
	assert.Empty(t, LanguageName("en", "und"))
	assert.Empty(t, LanguageName("xx", "en"))
}

// A name is never read as another language by the detector: the point of
// printing it in place of the code.
func TestLanguageName_IsNotAFunctionWord(t *testing.T) {
	for _, in := range Codes() {
		for _, code := range Codes() {
			assert.False(t, IsFunctionWord(LanguageName(in, code)), "%s in %s", code, in)
		}
	}
}
