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
		typed := make([]string, 0, len(once))
		for _, o := range once {
			typed = append(typed, Typed(o))
		}
		if twice, _ := Parse(typed); !slices.Equal(twice, once) {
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

// withJoiners runs t under the tags.joiner value v.
func withJoiners(t *testing.T, v string) {
	t.Helper()
	j, err := ParseJoiners(v)
	if err != nil {
		t.Fatal(err)
	}
	prev := SetJoiners(j)
	t.Cleanup(func() { SetJoiners(prev) })
}

func TestJoinerSettings(t *testing.T) {
	type row struct {
		value              string
		hyphen, underscore bool   // which joiners equal a space
		typed              string // how "machine learning" renders typed
	}
	for _, r := range []row{
		{"hyphen", true, false, "machine-learning"},
		{"-", true, false, "machine-learning"},
		{"underscore", false, true, "machine_learning"},
		{"_", false, true, "machine_learning"},
		{"both", true, true, "machine-learning"},
		{"-_", true, true, "machine-learning"},
		{"", true, true, "machine-learning"}, // the default, both
	} {
		t.Run("joiner="+r.value, func(t *testing.T) {
			withJoiners(t, r.value)
			checkJoinerRow(t, r.hyphen, r.underscore, r.typed)
		})
	}
}

func checkJoinerRow(t *testing.T, hyphen, underscore bool, typed string) {
	t.Helper()
	same := func(a, b string) bool { return MatchKey(a) == MatchKey(b) }
	if got := same("Machine-Learning", "machine learning"); got != hyphen {
		t.Errorf("hyphen form matches spaced form: %v, want %v", got, hyphen)
	}
	if got := same("machine learning", "Machine-Learning"); got != hyphen {
		t.Errorf("spaced form matches hyphen form: %v, want %v", got, hyphen)
	}
	if got := same("MACHINE_learning", "machine learning"); got != underscore {
		t.Errorf("underscore form matches spaced form: %v, want %v", got, underscore)
	}
	if got := same("machine-learning", "machine_learning"); got != (hyphen && underscore) {
		t.Errorf("hyphen and underscore forms match: %v", got)
	}
	// A disabled joiner is an ordinary character.
	if !underscore && MatchKey("snake_case") != "snake_case" {
		t.Errorf("disabled underscore: MatchKey(snake_case) = %q", MatchKey("snake_case"))
	}
	if !hyphen && MatchKey("x-ray") != "x-ray" {
		t.Errorf("disabled hyphen: MatchKey(x-ray) = %q", MatchKey("x-ray"))
	}
	// Runs and edges make no empty word and no edge space.
	edges := "--machine--learning--"
	if underscore && !hyphen {
		edges = "__machine__learning__"
	}
	if got := MatchKey(edges); got != "machine learning" {
		t.Errorf("MatchKey(%q) = %q, want machine learning", edges, got)
	}
	// A tag that is only joiners has no words.
	only := "-_-"
	want := ""
	if !hyphen || !underscore {
		want = map[bool]string{true: "_", false: "- -"}[hyphen]
	}
	if got := MatchKey(only); got != want {
		t.Errorf("MatchKey(%q) = %q, want %q", only, got, want)
	}
	if got := Typed("machine learning"); got != typed {
		t.Errorf("Typed = %q, want %q", got, typed)
	}
	// The six required forms still give inspiration and design.
	for _, in := range []string{"inspiration,design", "#inspiration #design", "inspiration design", "#inspiration,#design", "inspiration #design", "#inspiration,design"} {
		if got, err := Parse([]string{in}); err != nil || !slices.Equal(got, []string{"inspiration", "design"}) {
			t.Errorf("Parse(%q) = %q, %v", in, got, err)
		}
	}
}

// Under both, a tag typed with an underscore shows with the hyphen: the
// typed spelling is not remembered.
func TestTypedBothUsesHyphen(t *testing.T) {
	withJoiners(t, "both")
	if got := Typed("snake case"); got != "snake-case" {
		t.Errorf("Typed = %q, want snake-case", got)
	}
	if got := Typed("design"); got != "design" {
		t.Errorf("one word: %q", got)
	}
}

func TestParseJoinersRefusesOthers(t *testing.T) {
	for _, v := range []string{"dash", "space", "--", "_-", "HYPHEN"} {
		if _, err := ParseJoiners(v); err == nil || !strings.Contains(err.Error(), "want hyphen, underscore, both, -, _ or -_") {
			t.Errorf("ParseJoiners(%q): %v", v, err)
		}
	}
}

func TestMatchPrefix(t *testing.T) {
	withJoiners(t, "both")
	if got := MatchPrefix("Machine-"); got != "machine " {
		t.Errorf("MatchPrefix(Machine-) = %q", got)
	}
	if got := MatchPrefix("mach"); got != "mach" {
		t.Errorf("MatchPrefix(mach) = %q", got)
	}
}

// Per setting: a plain tag has each enabled joiner stored as one space; a
// prefixed tag (name:rest) is stored exactly as given; typed form puts
// the joiner back on plain tags only.
func TestJoinerStorageForm(t *testing.T) {
	type row struct {
		value string
		in    string
		want  []string
	}
	rows := []row{}
	for _, v := range []string{"hyphen", "-", "underscore", "_", "both", "-_"} {
		h := v == "hyphen" || v == "-" || v == "both" || v == "-_"
		u := v == "underscore" || v == "_" || v == "both" || v == "-_"
		pick := func(conv, keep string) string {
			if conv == "" {
				return keep
			}
			return conv
		}
		hy := pick(map[bool]string{true: "machine learning"}[h], "machine-learning")
		us := pick(map[bool]string{true: "snake case"}[u], "snake_case")
		rows = append(rows,
			row{v, "Machine-Learning", []string{map[bool]string{true: "Machine Learning", false: "Machine-Learning"}[h]}},
			row{v, "machine-learning", []string{hy}},
			row{v, "snake_case", []string{us}},
			row{v, "--machine--learning--", []string{map[bool]string{true: "machine learning", false: "--machine--learning--"}[h]}},
			row{v, "star-list:dev-tools", []string{"star-list:dev-tools"}},
			row{v, "star-list:dev_tools", []string{"star-list:dev_tools"}},
			row{v, "#lang:go", []string{"lang:go"}},
			row{v, "Lang:Go-Lang", []string{"Lang:Go-Lang"}},
			row{v, "--", nil},
			row{v, "-_-", nil},
		)
	}
	for _, r := range rows {
		t.Run(r.value+"/"+r.in, func(t *testing.T) {
			withJoiners(t, r.value)
			got, err := Parse([]string{r.in})
			if err != nil || !slices.Equal(got, r.want) {
				t.Errorf("Parse(%q) = %q, %v; want %q", r.in, got, err, r.want)
			}
			// What a client sends back (Typed) parses to the same tags.
			var typed []string
			for _, g := range got {
				typed = append(typed, Typed(g))
			}
			if again, _ := Parse(typed); !slices.Equal(again, got) {
				t.Errorf("Parse(Typed(%q)) = %q, want %q", got, again, got)
			}
		})
	}
}

func TestPrefixed(t *testing.T) {
	for in, want := range map[string]bool{
		"star-list:dev-tools": true, "lang:go": true, "a:b": true, "Star_List:x": true, "é-t:x": true,
		"https://x": false, "http://my-site.io": false, "10:30": false, "1a:b": false,
		":x": false, "x:": false, "-x:y": false, "a b:c": false, "plain": false, "a/b:c": false,
	} {
		if got := Prefixed(in); got != want {
			t.Errorf("Prefixed(%q) = %v, want %v", in, got, want)
		}
	}
	withJoiners(t, "both")
	if got := Typed("star-list:dev tools"); got != "star-list:dev tools" {
		t.Errorf("Typed of a prefixed tag = %q, want it unchanged", got)
	}
	if MatchKey("star list:dev tools") != MatchKey("Star-List:dev_tools") {
		t.Error("prefixed tags must still match with joiners as spaces")
	}
	for _, in := range []string{"https://my-site.io", "10:30-11:00"} {
		got, _ := Parse([]string{in})
		if len(got) != 1 || Prefixed(got[0]) {
			t.Errorf("Parse(%q) = %q: a URL or time is a plain tag", in, got)
		}
	}
}
