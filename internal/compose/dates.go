package compose

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
	"github.com/ideacrafterslabs/ctxt/internal/entitylabel"
)

// A civil date as a text states it: a year, then a month and a day when the
// text gives them. A timeline is ordered by these, read from the passages by
// code; the model never types a date.
type civil struct{ y, m, d int }

// String is the partial ISO form, "2025", "2025-05" or "2025-05-06".
func (c civil) String() string {
	switch {
	case c.y == 0:
		return ""
	case c.m == 0:
		return fmt.Sprintf("%04d", c.y)
	case c.d == 0:
		return fmt.Sprintf("%04d-%02d", c.y, c.m)
	}
	return fmt.Sprintf("%04d-%02d-%02d", c.y, c.m, c.d)
}

// covers reports whether c states d: the same year, and the month and day d
// gives are c's. A year-only d is stated by any date of that year.
func (c civil) covers(d civil) bool {
	return c.y == d.y && (d.m == 0 || c.m == d.m) && (d.d == 0 || c.d == d.d)
}

// monthNames maps a folded month name to its number, in every language of
// the lexicons that spells months with words.
var monthNames = map[string]int{}

func init() {
	for n, names := range [][]string{
		{"january", "janvier", "enero", "januar", "gennaio", "janeiro"},
		{"february", "fevrier", "febrero", "februar", "febbraio", "fevereiro"},
		{"march", "mars", "marzo", "marz", "marco"},
		{"april", "avril", "abril", "aprile"},
		{"may", "mai", "mayo", "maggio", "maio"},
		{"june", "juin", "junio", "juni", "giugno", "junho"},
		{"july", "juillet", "julio", "juli", "luglio", "julho"},
		{"august", "aout", "agosto", "ago"},
		{"september", "septembre", "septiembre", "settembre", "setembro"},
		{"october", "octobre", "octubre", "oktober", "ottobre", "outubro"},
		{"november", "novembre", "noviembre", "novembro"},
		{"december", "decembre", "diciembre", "dezember", "dicembre", "dezembro"}, //nolint:misspell // month names of several languages
	} {
		for _, name := range names {
			monthNames[name] = n + 1
		}
	}
}

var (
	isoDateRE = regexp.MustCompile(`\b(\d{4})-(\d{2})(?:-(\d{2}))?\b`)
	// "6 May 2025", "6th of May, 2025", "1er mars 2024".
	dmyRE = regexp.MustCompile(`\b(\d{1,2})(?:st|nd|rd|th|er|e)?\s+(?:of\s+|de\s+|del\s+)?(\pL+)\.?,?\s+(\d{4})\b`)
	// "May 6, 2025", "May 2025".
	mdyRE  = regexp.MustCompile(`\b(\pL+)\s+(?:(\d{1,2})(?:st|nd|rd|th)?,?\s+)?(\d{4})\b`)
	yearRE = regexp.MustCompile(`(?:^|[^\d.,/-])((?:1[0-9]|20)\d{2})(?:$|[^\d,/-]|[.,]\D)`)
)

// dateScan reads the dates of one text, each span of it once.
type dateScan struct {
	s     string
	taken []bool
	out   []civil
}

func (d *dateScan) mark(a, b int) {
	for i := a; i < b && i < len(d.s); i++ {
		d.taken[i] = true
	}
}

func (d *dateScan) free(a, b int) bool {
	for i := a; i < b && i < len(d.s); i++ {
		if d.taken[i] {
			return false
		}
	}
	return true
}

func (d *dateScan) add(c civil, a, b int) {
	d.out = append(d.out, c)
	d.mark(a, b)
}

// num reads the digits of a submatch; absent is 0.
func (d *dateScan) num(m []int, g int) int {
	if m[2*g] < 0 {
		return 0
	}
	n, _ := strconv.Atoi(d.s[m[2*g]:m[2*g+1]])
	return n
}

// month reads the month a submatch names, 0 when it names none.
func (d *dateScan) month(m []int, g int) int {
	return monthNames[entitylabel.Norm(d.s[m[2*g]:m[2*g+1]])]
}

// datesIn reads the dates a text states, in order of appearance. Month names
// are matched folded, so "août" and "aout" are one.
func datesIn(s string) []civil {
	d := &dateScan{s: s, taken: make([]bool, len(s))}
	for _, m := range isoDateRE.FindAllStringSubmatchIndex(s, -1) {
		if mo, day := d.num(m, 2), d.num(m, 3); mo >= 1 && mo <= 12 && day <= 31 && d.free(m[0], m[1]) {
			d.add(civil{d.num(m, 1), mo, day}, m[0], m[1])
		}
	}
	for _, m := range dmyRE.FindAllStringSubmatchIndex(s, -1) {
		if mo, day := d.month(m, 2), d.num(m, 1); mo > 0 && day >= 1 && day <= 31 && d.free(m[0], m[1]) {
			d.add(civil{d.num(m, 3), mo, day}, m[0], m[1])
		}
	}
	for _, m := range mdyRE.FindAllStringSubmatchIndex(s, -1) {
		if mo := d.month(m, 1); mo > 0 && d.free(m[0], m[1]) {
			d.add(civil{d.num(m, 3), mo, d.num(m, 2)}, m[0], m[1])
		}
	}
	for _, m := range yearRE.FindAllStringSubmatchIndex(s, -1) {
		if d.free(m[2], m[3]) {
			d.add(civil{d.num(m, 1), 0, 0}, m[2], m[3])
		}
	}
	return d.out
}

// asOfDate reads a statement's as_of ("2025", "2025-09", "2025-09-02", or a
// timestamp).
func asOfDate(s string) (civil, bool) {
	ds := isoDateRE.FindStringSubmatch(s)
	if ds != nil {
		y, _ := strconv.Atoi(ds[1])
		m, _ := strconv.Atoi(ds[2])
		d := 0
		if ds[3] != "" {
			d, _ = strconv.Atoi(ds[3])
		}
		return civil{y, m, d}, true
	}
	if y, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && y >= 1000 && y <= 2999 {
		return civil{y, 0, 0}, true
	}
	if len(s) >= 4 {
		if y, err := strconv.Atoi(s[:4]); err == nil && y >= 1000 {
			return civil{y, 0, 0}, true
		}
	}
	return civil{}, false
}

// after reports whether c lies after the as_of date a, compared at the
// precision both give: a plan for 2026 stated in a 2025 note is later.
func (c civil) after(a civil) bool {
	switch {
	case c.y != a.y:
		return c.y > a.y
	case c.m == 0 || a.m == 0:
		return false
	case c.m != a.m:
		return c.m > a.m
	case c.d == 0 || a.d == 0:
		return false
	}
	return c.d > a.d
}

// eventDate is the date a written statement is placed at in a timeline:
// the earliest date its sentence states that one of the statements it
// cites states too and that is not later than the date of the source (a
// plan is not the event), else the source's date, else none. The model's
// words are checked against the sources, never trusted.
func eventDate(written string, cited []consolidate.Statement) (civil, bool) {
	var stated []civil
	var asOf civil
	hasAsOf := false
	for _, s := range cited {
		stated = append(stated, datesIn(s.Text)...)
		for _, e := range s.Evidence {
			stated = append(stated, datesIn(e.Quote)...)
			stated = append(stated, datesIn(e.Context)...)
		}
		if d, ok := asOfDate(s.AsOf); ok && (!hasAsOf || d.y < asOf.y || (d.y == asOf.y && d.m != 0 && asOf.m == 0)) {
			asOf, hasAsOf = d, true
		}
	}
	var valid []civil
	for _, c := range datesIn(written) {
		if hasAsOf && c.after(asOf) {
			continue
		}
		for _, x := range stated {
			if x.covers(c) {
				valid = append(valid, c)
				break
			}
		}
	}
	if len(valid) == 0 {
		// The statements' own dates, the plans left out, else the source's.
		for _, x := range stated {
			if !hasAsOf || !x.after(asOf) {
				valid = append(valid, x)
			}
		}
	}
	if len(valid) > 0 {
		sort.SliceStable(valid, func(i, j int) bool { return valid[i].String() < valid[j].String() })
		return valid[0], true
	}
	return asOf, hasAsOf
}
