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
		"x OR y":             "x or y",
		"":                   "",
	}
	for in, want := range cases {
		if got := ForPostgresAny(in); got != want {
			t.Errorf("ForPostgresAny(%q) = %q, want %q", in, got, want)
		}
	}
}

// websearch_to_tsquery reads a bare "or" as its operator, which SQLite's
// quoted form never does: the all-words form must not carry it.
func TestForPostgresDropsOperatorWord(t *testing.T) {
	if got := ForPostgres("rent or deposit"); got != "rent deposit" {
		t.Errorf("ForPostgres = %q, want %q", got, "rent deposit")
	}
}
