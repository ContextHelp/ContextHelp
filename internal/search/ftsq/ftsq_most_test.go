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

// The alternatives stay bounded: two words missing at most, and a very long
// query needs every word.
func TestMostWordsIsBounded(t *testing.T) {
	words := func(n int) string {
		w := make([]string, n)
		for i := range w {
			w[i] = fmt.Sprintf("w%d", i)
		}
		return strings.Join(w, " ")
	}
	for n, alternatives := range map[int]int{4: 4, 8: 28, 16: 120, 32: 496, 33: 1, 200: 1} {
		if got := strings.Count(ForSQLiteMostWords(words(n)), " OR ") + 1; got != alternatives {
			t.Errorf("%d words: %d alternatives, want %d", n, got, alternatives)
		}
	}
}

func TestCodeWords(t *testing.T) {
	cases := map[string]string{
		"what is the status of INV-2024-00123?": "INV-2024-00123?",
		"see 4.2(b) and E4021, v2.14.3":         "4.2(b) E4021, v2.14.3",
		"QX-7731-A":                             "QX-7731-A",
		"opened in 1889. Up 12% on 3 sites":     "",
		"the refresh-token rotation":            "",
		"état de la fiche AB12CD34 ?":           "AB12CD34",
	}
	for in, want := range cases {
		if got := CodeWords(in); got != want {
			t.Errorf("CodeWords(%q) = %q, want %q", in, got, want)
		}
	}
}
