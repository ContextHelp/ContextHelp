package ftsq

import "testing"

func TestForSQLiteWords(t *testing.T) {
	cases := []struct {
		in      string
		anyWord bool
		want    string
	}{
		{"eiffel tower", true, `"eiffel" OR "tower"`},
		{"eiffel tower", false, `"eiffel" AND "tower"`},
		{"QX-7731-C manifest", true, `"QX 7731 C" OR "manifest"`},
		{"4.2(b)", false, `"4.2 b"`},
		{"a or NOT near", true, `"a" OR "or" OR "NOT" OR "near"`},
		{" -- ? ", true, ""},
	}
	for _, c := range cases {
		if got := ForSQLiteWords(c.in, c.anyWord); got != c.want {
			t.Errorf("ForSQLiteWords(%q, %v) = %q, want %q", c.in, c.anyWord, got, c.want)
		}
	}
}

func TestForPostgresWords(t *testing.T) {
	cases := []struct {
		in      string
		anyWord bool
		want    string
	}{
		{"eiffel tower", true, `"eiffel" or "tower"`},
		{"eiffel tower", false, `"eiffel" "tower"`},
		{"QX-7731-C manifest", true, `"QX 7731 C" or "QX-7731-C" or "manifest"`},
		{"x OR y", true, `"x" or "OR" or "y"`},
		{"", true, ""},
	}
	for _, c := range cases {
		if got := ForPostgresWords(c.in, c.anyWord); got != c.want {
			t.Errorf("ForPostgresWords(%q, %v) = %q, want %q", c.in, c.anyWord, got, c.want)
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
