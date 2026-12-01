package ftsq

import "testing"

func TestForSQLiteAny(t *testing.T) {
	cases := map[string]string{
		"eiffel tower":     `"eiffel" OR "tower"`,
		"credit-eligible":  `"credit" OR "eligible"`,
		"a or b":           `"a" OR "or" OR "b"`,
		"NOT near and now": `"NOT" OR "near" OR "and" OR "now"`,
		"   ":              "",
	}
	for in, want := range cases {
		if got := ForSQLiteAny(in); got != want {
			t.Errorf("ForSQLiteAny(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestForPostgresAny(t *testing.T) {
	cases := map[string]string{
		"eiffel tower": "eiffel or tower",
		"x OR y":       "x or y",
		"":             "",
	}
	for in, want := range cases {
		if got := ForPostgresAny(in); got != want {
			t.Errorf("ForPostgresAny(%q) = %q, want %q", in, got, want)
		}
	}
}
