package numnorm

import (
	"reflect"
	"testing"
)

func TestFiguresReadsKindAndCanonicalValue(t *testing.T) {
	for _, c := range []struct {
		name, in string
		want     []Figure
	}{
		{"money fr scale", "Le budget est de 4,2 millions d'euros.", []Figure{{KindMoney, "4200000"}}},
		{"money en scale same value", "The budget is 4.2 million euros.", []Figure{{KindMoney, "4200000"}}},
		{"money symbol before", "Tickets cost $12 and €15", []Figure{{KindMoney, "12"}, {KindMoney, "15"}}},
		{"money plain", "A day pass costs 12 euros.", []Figure{{KindMoney, "12"}}},
		{"length fr", "La passerelle mesurera 86 mètres de long.", []Figure{{KindLength, "86"}}},
		{"length en grouped", "a structural height of 343 meters (1,125 ft)", []Figure{{KindLength, "343"}, {KindLength, "1125"}}},
		{"area before length", "over an area of 72,735 m2 (782,910 sq ft)", []Figure{{KindArea, "72735"}, {KindArea, "782910"}}},
		{"power", "installed capacity 18 MW; 26.9 GWh", []Figure{{KindPower, "18"}, {KindPower, "26.9"}}},
		{"percent", "availability was 98.2 percent, then 97 %", []Figure{{KindPercent, "98.2"}, {KindPercent, "97"}}},
		{"duration", "built in 3 ans, then 24 days", []Figure{{KindDuration, "3"}, {KindDuration, "24"}}},
		{"decimal zero is the integer", "9.0 million euros and 9 million euros", []Figure{{KindMoney, "9000000"}}},
		{"year alone is no figure", "opened in 1889", nil},
		{"glued digits are no figure", "CO2 and km2 and H2O", nil},
		{"ordinal is no figure", "la 3e semaine, the 4th time", nil},
	} {
		if got := Figures(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: Figures(%q) = %v, want %v", c.name, c.in, got, c.want)
		}
	}
}

func TestFiguresReadsDatesInFrenchAndEnglish(t *testing.T) {
	for _, c := range []struct {
		name, in string
		want     []string
	}{
		{"fr day month year", "L'ouverture est prévue le 12 juin 2026.", []string{"2026-06-12"}},
		{"en day month year", "opened on 19 June 2026, one week after 12 June", []string{"2026-06-19"}},
		{"en month day year", "from July 14, 1789 to May 5th, 1789", []string{"1789-07-14", "1789-05-05"}},
		{"month year", "La livraison est prévue en mars 2026; Completion moves to June 2026", []string{"2026-03", "2026-06"}},
		{"accent folded", "le 3 août 1914 et en février 1915", []string{"1914-08-03", "1915-02"}},
		{"first of the month", "le 1er janvier 2000", []string{"2000-01-01"}},
		{"iso", "released 2026-03-12 and 2026-04", []string{"2026-03-12", "2026-04"}},
		{"a bare year is not a date", "In 2019 and 1889", nil},
	} {
		var got []string
		for _, f := range Figures(c.in) {
			if f.Kind == KindDate {
				got = append(got, f.Value)
			}
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: dates of %q = %v, want %v", c.name, c.in, got, c.want)
		}
	}
	// the digits of a date are not read again as another figure
	if got := Figures("le 12 juin 2026 à 14 heures"); !reflect.DeepEqual(got, []Figure{{KindDate, "2026-06-12"}, {KindDuration, "14"}}) {
		t.Errorf("date digits read twice: %v", got)
	}
}

func TestCountsPairsANumberWithItsNoun(t *testing.T) {
	got := Counts("More than 14,000 trains daily, 6 venues, 537 paintings; 36 000 œuvres exposées; 12 euros; 9 million visitors; le 14 juillet 1789; 2019")
	want := []Count{{"trains", "14000"}, {"venues", "6"}, {"paintings", "537"}, {"oeuvres", "36000"}, {"visitors", "9000000"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Counts = %v, want %v", got, want)
	}
	if got := Counts("elle a accueilli 8 lieux et 3 des invités"); !reflect.DeepEqual(got, []Count{{"lieux", "8"}, {"invites", "3"}}) {
		t.Errorf("a linking word is skipped: %v", got)
	}
}
