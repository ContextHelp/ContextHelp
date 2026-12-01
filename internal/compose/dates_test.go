package compose

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
)

func TestDatesIn(t *testing.T) {
	for in, want := range map[string][]string{
		"Les travaux commencent le 6 mai 2025.":          {"2025-05-06"},
		"opened on 19 June 2026, one week after 12 June": {"2026-06-19"},
		"completion moves from March 2026 to June 2026":  {"2026-03", "2026-06"},
		"on May 6, 2025 and in 1887":                     {"2025-05-06", "1887"},
		"inauguré le 1er août 2004":                      {"2004-08-01"},
		"attendance of 52,300 visitors in 24 days":       nil,
		"a budget of 5.4 million euros":                  nil,
		"built from 1887 to 1889":                        {"1887", "1889"},
		"measured 2025-09-02":                            {"2025-09-02"},
		"the 12 000 seats of 2024 and 1 436 other":       {"2024"},
	} {
		var got []string
		for _, d := range datesIn(in) {
			got = append(got, d.String())
		}
		assert.ElementsMatch(t, want, got, in)
	}
}

func TestEventDate(t *testing.T) {
	st := func(text, asOf string) consolidate.Statement { return consolidate.Statement{Text: text, AsOf: asOf} }
	for name, tc := range map[string]struct {
		written string
		cited   []consolidate.Statement
		want    string
	}{
		"the date of the passage": {"Work began on 6 May 2025.", []consolidate.Statement{st("Les travaux commencent le 6 mai 2025.", "2025")}, "2025-05-06"},
		"a plan is not the event": {"Completion moves from March 2026 to June 2026.", []consolidate.Statement{st("Completion moves from March 2026 to June 2026.", "2025-09-02")}, "2025-09-02"},
		"a date the sources lack": {"Work began on 7 May 2025.", []consolidate.Statement{st("Work began on 6 May 2025.", "2025")}, "2025-05-06"},
		"earliest of a range":     {"It was built from 1887 to 1889.", []consolidate.Statement{st("built from 1887 to 1889", "")}, "1887"},
		"source date when none":   {"The length is 86 meters.", []consolidate.Statement{st("La passerelle mesurera 86 mètres de long.", "2025-03")}, "2025-03"},
		"nothing dated":           {"The cost is 5.4 million euros.", []consolidate.Statement{st("Final cost: 5.4 million euros.", "")}, ""},
	} {
		got, ok := eventDate(tc.written, tc.cited)
		if tc.want == "" {
			assert.False(t, ok, name)
			continue
		}
		assert.Equal(t, tc.want, got.String(), name)
	}
}
