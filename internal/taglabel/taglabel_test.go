package taglabel

import (
	"slices"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/taglabel/taglabeltest"
)

func TestParseSharedCases(t *testing.T) {
	for _, tc := range taglabeltest.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			if got := Parse([]string{tc.In}); !slices.Equal(got, tc.Want) {
				t.Errorf("Parse(%q) = %q, want %q", tc.In, got, tc.Want)
			}
		})
	}
}

// Values concatenate in order and de-duplicate across values too.
func TestParseAcrossValues(t *testing.T) {
	got := Parse([]string{"#Design", "inspiration", "design,INSPIRATION", "ux"})
	if want := []string{"Design", "inspiration", "ux"}; !slices.Equal(got, want) {
		t.Errorf("Parse = %q, want %q", got, want)
	}
	if got := Parse(nil); got != nil {
		t.Errorf("Parse(nil) = %q, want nil", got)
	}
}

func TestKey(t *testing.T) {
	same := [][2]string{
		{"Design", "design"},
		{"DESIGN", "dEsIgN"},
		{"Écriture", "écriture"},
		{"ÉCRITURE", "écriture"},
		{"K", "K"}, // Kelvin sign lower-cases to k
	}
	for _, p := range same {
		if Key(p[0]) != Key(p[1]) {
			t.Errorf("Key(%q) != Key(%q)", p[0], p[1])
		}
	}
	differ := [][2]string{
		{"design", "designs"}, {"e", "é"}, {"star-list:a", "star-list:b"},
		// Known limit of the lower-casing rule, kept on purpose: final
		// sigma does not lower-case to sigma, so these stay two tags.
		{"ΚΟΣΜΟΣ", "κοσμος"},
	}
	for _, p := range differ {
		if Key(p[0]) == Key(p[1]) {
			t.Errorf("Key(%q) == Key(%q)", p[0], p[1])
		}
	}
}

func TestDedupe(t *testing.T) {
	got := Dedupe([]string{"Design", "ux", "design", "UX", "écriture", "Écriture"})
	if want := []string{"Design", "ux", "écriture"}; !slices.Equal(got, want) {
		t.Errorf("Dedupe = %q, want %q", got, want)
	}
}

// Key must equal the comparison the tagger and GitHub repo mapper steps
// used before they called it (strings.ToLower of the label), for every
// input, so moving them onto Key changes no step output.
func TestKeyMatchesStepComparison(t *testing.T) {
	labels := []string{
		"", "design", "Design", "DESIGN", "lang:Go", "star-list:Dev-Tools",
		"Écriture", "ÉCRITURE", "straße", "STRASSE", "ΚΟΣΜΟΣ", "κοσμος", "κόσμος",
		"İstanbul", "ISTANBUL", "ǅemal", "ǄEMAL", "K", "Å", "ﬁle", "ＡＢＣ",
		"Москва", "МОСКВА", "日本語", "mixedΣcriptÉ", "c++", "R&D", "ⓐⒷ",
		"\xff\xfeinvalid",
	}
	for _, l := range labels {
		if got, old := Key(l), strings.ToLower(l); got != old {
			t.Errorf("Key(%q) = %q, step comparison gave %q", l, got, old)
		}
	}
}

// Parse is idempotent: a client may resolve tags by the rule before
// sending them and the server resolves them again, so applying the rule
// twice must give what applying it once gives.
func TestParseIdempotent(t *testing.T) {
	for _, tc := range taglabeltest.Cases {
		once := Parse([]string{tc.In})
		if twice := Parse(once); !slices.Equal(twice, once) {
			t.Errorf("Parse(Parse(%q)) = %q, want %q", tc.In, twice, once)
		}
	}
}
