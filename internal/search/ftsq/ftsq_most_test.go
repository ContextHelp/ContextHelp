package ftsq

import (
	"fmt"
	"strings"
	"testing"
)

// Three words in four, at most two missing; under four words, all of them.
func TestMostWords(t *testing.T) {
	sqlite := map[string]string{
		"":            "",
		"a b c":       `"a" AND "b" AND "c"`,
		"a b c d":     `"b" AND "c" AND "d" OR "a" AND "c" AND "d" OR "a" AND "b" AND "d" OR "a" AND "b" AND "c"`,
		"QX-7731 b c": `"QX 7731" AND "b" AND "c"`,
	}
	for in, want := range sqlite {
		if got := ForSQLiteMostWords(in); got != want {
			t.Errorf("ForSQLiteMostWords(%q) = %q, want %q", in, got, want)
		}
	}
	want := `"b" "c" "d" or "a" "c" "d" or "a" "b" "d" or "a" "b" "c"`
	if got := ForPostgresMostWords("a b c d"); got != want {
		t.Errorf("ForPostgresMostWords = %q, want %q", got, want)
	}
}

// The expression stays bounded however long the query: at most maxMostWords
// words are read, two of them missing at most.
func TestMostWordsIsBounded(t *testing.T) {
	words := func(n int) string {
		w := make([]string, n)
		for i := range w {
			w[i] = fmt.Sprintf("w%d", i)
		}
		return strings.Join(w, " ")
	}
	for n, want := range map[int]struct{ alternatives, phrases int }{
		4: {4, 12}, 8: {28, 168}, 12: {66, 660}, 16: {66, 660}, 64: {66, 660}, 500: {66, 660},
	} {
		got := ForSQLiteMostWords(words(n))
		if a, p := strings.Count(got, " OR ")+1, strings.Count(got, `"`)/2; a != want.alternatives || p != want.phrases {
			t.Errorf("%d words: %d alternatives of %d phrases, want %d of %d", n, a, p, want.alternatives, want.phrases)
		}
	}
}

// Past the bound the longest words are the ones read, in the query's order,
// and a word counts once.
func TestMostWordsReadsTheLongest(t *testing.T) {
	long := []string{"alphabet", "boulevard", "carpenter", "dromedary", "envelopes", "fireplace", "gardening", "hairbrush", "islanders", "jellyfish", "kangaroos", "lampshade"}
	q := "ox " + strings.Join(long[:6], " ") + " elk " + strings.Join(long[6:], " ") + " ox cat"
	got := ForSQLiteMostWords(q)
	for _, short := range []string{`"ox"`, `"elk"`, `"cat"`} {
		if strings.Contains(got, short) {
			t.Errorf("a short word is read past the bound: %s", short)
		}
	}
	if first, _, _ := strings.Cut(got, " OR "); !strings.HasPrefix(first, `"carpenter" AND "dromedary"`) {
		t.Errorf("first alternative %q does not keep the query's order", first)
	}
	if want := ForSQLiteMostWords("a b c d"); ForSQLiteMostWords("a b A c d b") != want {
		t.Errorf("repeated words are counted again: %q", ForSQLiteMostWords("a b A c d b"))
	}
}

func TestCodeWords(t *testing.T) {
	cases := map[string]string{
		"what is the status of INV-2024-00123?": "INV-2024-00123",
		"see 4.2(b) and E4021, v2.14.3":         "4.2(b) E4021 v2.14.3",
		"(QX-7731-A) or AB12CD34, AB12CD34 ?":   "QX-7731-A AB12CD34",
		"clause 12(a), ticket SUP-4411.":        "12(a) SUP-4411",
		"the 2nd, 21st and 100th floors":        "",
		"3.5 of 24/7 in a 2-bedroom, 5G in Q3":  "",
		"1990s, 100km, 50k and 2026-03-01":      "",
		"$1,200 or 1850€ for COVID-19 and IL-6": "",
		"opened in 1889. Up 12% on 3 sites":     "",
		"the refresh-token rotation":            "",
	}
	for in, want := range cases {
		if got := strings.Join(CodeWords(in), " "); got != want {
			t.Errorf("CodeWords(%q) = %q, want %q", in, got, want)
		}
	}
}
