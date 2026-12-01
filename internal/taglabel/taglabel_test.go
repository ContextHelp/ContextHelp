package taglabel

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/ideacrafterslabs/ctxt/internal/taglabel/taglabeltest"
)

func TestParseSharedCases(t *testing.T) {
	for _, tc := range taglabeltest.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			if got, err := Parse([]string{tc.In}); err != nil || !slices.Equal(got, tc.Want) {
				t.Errorf("Parse(%q) = %q, want %q", tc.In, got, tc.Want)
			}
		})
	}
}

// Values concatenate in order and de-duplicate across values too.
func TestParseAcrossValues(t *testing.T) {
	got, _ := Parse([]string{"#Design", "inspiration", "design,INSPIRATION", "ux"})
	if want := []string{"Design", "inspiration", "ux"}; !slices.Equal(got, want) {
		t.Errorf("Parse = %q, want %q", got, want)
	}
	if got, err := Parse(nil); got != nil || err != nil {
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

// The tagger and GitHub repo mapper keyed tags with strings.ToLower before
// they called Key. These are that comparison's outputs, written out, so a
// change to Key that would change what those steps write fails here.
func TestKeyPinsStepComparison(t *testing.T) {
	for in, want := range map[string]string{
		"":                    "",
		"Design":              "design",
		"DESIGN":              "design",
		"lang:Go":             "lang:go",
		"star-list:Dev-Tools": "star-list:dev-tools",
		"Écriture":            "écriture",
		"straße":              "straße",
		"STRASSE":             "strasse",
		"ΚΟΣΜΟΣ":              "κοσμοσ",   // capital sigma lowers to medial sigma
		"κοσμος":              "κοσμος",   // final sigma stays final: two tags
		"İstanbul":            "istanbul", // dotted capital I lowers to plain i
		"ǅemal":               "ǆemal",
		"\u212A":              "k", // Kelvin sign
		"Å":                   "å",
		"ﬁle":                 "ﬁle",
		"ＡＢＣ":                 "ａｂｃ",
		"МОСКВА":              "москва",
		"日本語":                 "日本語",
		"mixedΣcriptÉ":        "mixedσcripté",
		"R&D":                 "r&d",
		"\xff\xfeX":           "\ufffd\ufffdx", // invalid bytes lower to U+FFFD
	} {
		if got := Key(in); got != want {
			t.Errorf("Key(%q) = %q, want %q", in, got, want)
		}
	}
}

// Parse is idempotent: a client may resolve tags by the rule before
// sending them and the server resolves them again, so applying the rule
// twice must give what applying it once gives.
func TestParseIdempotent(t *testing.T) {
	for _, tc := range taglabeltest.Cases {
		once, _ := Parse([]string{tc.In})
		if twice, _ := Parse(once); !slices.Equal(twice, once) {
			t.Errorf("Parse(Parse(%q)) = %q, want %q", tc.In, twice, once)
		}
	}
}

func TestParseRefusesInvalid(t *testing.T) {
	for _, tc := range taglabeltest.InvalidCases {
		t.Run(tc.Name, func(t *testing.T) {
			got, err := Parse([]string{tc.In})
			if err == nil {
				t.Fatalf("Parse(%q) = %q, want an error", tc.In, got)
			}
			for _, w := range tc.Want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q does not hold %q", err, w)
				}
			}
			if !utf8.ValidString(err.Error()) || strings.ContainsFunc(err.Error(), func(r rune) bool { return r < 0x20 || r > 0x7e }) {
				t.Errorf("error %q is not printable ASCII: raw bytes echoed", err)
			}
		})
	}
}

func TestLimitsAreInclusive(t *testing.T) {
	if _, err := Parse([]string{strings.Repeat("a", MaxTagBytes)}); err != nil {
		t.Errorf("a %d-byte tag: %v", MaxTagBytes, err)
	}
	if _, err := Parse([]string{strings.Repeat("t ", MaxTags)}); err != nil {
		t.Errorf("%d tags: %v", MaxTags, err)
	}
	// Ordinary non-ASCII letters, marks and emoji pass.
	if _, err := Parse([]string{"écriture 日本語 κόσμος é 🚀 c++"}); err != nil {
		t.Errorf("ordinary tags: %v", err)
	}
}
