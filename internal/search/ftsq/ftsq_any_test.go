package ftsq

import "testing"

func TestForSQLiteAny(t *testing.T) {
	cases := map[string]string{
		"eiffel tower":       `"eiffel" OR "tower"`,
		"QX-7731-C manifest": `("QX" AND "7731" AND "C") OR "manifest"`,
		"4.2(b)":             `("4.2" AND "b")`,
		"a or NOT near":      `"a" OR "or" OR "NOT" OR "near"`,
		" -- ? ":             "",
	}
	for in, want := range cases {
		if got := ForSQLiteAny(in); got != want {
			t.Errorf("ForSQLiteAny(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestForPostgresAny(t *testing.T) {
	cases := map[string]string{
		"eiffel tower":       "eiffel or tower",
		"QX-7731-C manifest": "QX 7731 C or manifest",
		"x OR y":             `x or "OR" or y`,
		"":                   "",
	}
	for in, want := range cases {
		if got := ForPostgresAny(in); got != want {
			t.Errorf("ForPostgresAny(%q) = %q, want %q", in, got, want)
		}
	}
}

// websearch_to_tsquery reads a bare "or" as its operator and a quoted one
// as the word, which is how SQLite's quoted form reads it.
func TestForPostgresQuotesOperatorWord(t *testing.T) {
	if got, want := ForPostgres("rent or deposit"), `rent "or" deposit`; got != want {
		t.Errorf("ForPostgres = %q, want %q", got, want)
	}
}
