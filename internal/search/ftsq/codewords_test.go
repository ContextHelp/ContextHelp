package ftsq

import (
	"strings"
	"testing"
)

func TestCodeWords(t *testing.T) {
	cases := map[string]string{
		"what is the status of INV-2024-00123?": "INV-2024-00123",
		"see 4.2(b) and E4021, v2.14.3":         "4.2(b) E4021 v2.14.3",
		"(QX-7731-A) or AB12CD34, AB12CD34 ?":   "QX-7731-A AB12CD34",
		"clause 12(a), ticket SUP-4411.":        "12(a) SUP-4411",
		"SUP-4411's status, SUP-4412’s?":        "SUP-4411 SUP-4412",
		"what does (4.2(b)) say, 5.1(c)'s?":     "4.2(b) 5.1(c)",
		"SUP-4411—and ticket:SUP-4412":          "SUP-4411 SUP-4412",
		"SUP-4411/SUP-4412 or INV/2024/00123":   "SUP-4411 SUP-4412 INV/2024/00123",
		"l'E4021 et d'INV-2024-7":               "l'E4021 d'INV-2024-7",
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
