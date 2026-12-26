package doclang

import "testing"

func TestContentQuery(t *testing.T) {
	cases := map[string]string{
		// Function words of the query's language go; the rest stays as typed.
		"Who may release a pallet after an excursion?":    "release pallet after excursion?",
		"Quel est le délai de paiement de la facture ?":   "délai paiement facture ?",
		"Combien de jours dans l'entrepôt de Lyon ?":      "jours entrepôt Lyon ?",
		"Combien de temps l’acheteur a-t-il pour payer ?": "temps acheteur payer ?",
		// Articles that are no content word anywhere go without a language.
		"facture de Dupont":       "facture Dupont",
		"contrat de bail":         "contrat bail",
		"prix de la location":     "prix location",
		"prix pour la location":   "prix location",
		"zzz999 de Dupont":        "zzz999 Dupont",
		"Kündigung der Wohnung":   "Kündigung Wohnung",
		"el contrato de alquiler": "contrato alquiler",
		"il contratto della casa": "contratto casa",
		// "die" is an English word too: it goes only in a German query.
		"die Kündigung":    "Kündigung",
		"die casting mold": "die casting mold",
		// An elided article goes, and the word after it stays.
		"délai d'entrepôt": "délai entrepôt",
		"l’Oréal contract": "Oréal contract",
		"O'Brien invoice":  "O'Brien invoice",
		"don't panic":      "don't panic",
		// A word holding one content token is kept whole: identifier parts
		// that look like function words survive.
		"What does 4.2(a) say about the NT-ERR-GAP code?": "4.2(a) say NT-ERR-GAP code?",
		// No function word of any language: nothing is stripped.
		"refresh-token rotation reuse": "refresh-token rotation reuse",
		// One language is stripped, English unless another is clearly the
		// query's: a word that only another language reads as grammar stays.
		"AI policy":          "AI policy",
		"ai policy":          "ai policy",
		"OS upgrade":         "OS upgrade",
		"MIT license terms":  "MIT license terms",
		"US tax":             "US tax",
		"the ai policy":      "ai policy",
		"son of the founder": "son founder",
		// Capitals mark an acronym or a letter, except the words I and A.
		"what is the IT budget":             "IT budget",
		"C programming":                     "C programming",
		"the vitamin D dosage":              "vitamin D dosage",
		"the plan (a) pricing":              "plan (a) pricing",
		"Can I get A discount":              "get discount",
		"LA office":                         "LA office",
		"rent or zzz999":                    "rent zzz999",
		"where is our zzz999 report":        "zzz999 report",
		"he said she lost his and her keys": "said lost keys",
		// In capitals OR is a name, and so is a word the lists would drop.
		"OR gate":        "OR gate",
		"UN sanctions":   "UN sanctions",
		"DES encryption": "DES encryption",
		"DU command":     "DU command",
		"EIN number":     "EIN number",
		// Grammar words only: there is no content.
		"what is it": "",
		"de la":      "",
		"":           "",
	}
	for in, want := range cases {
		if got := ContentQuery(in); got != want {
			t.Errorf("ContentQuery(%q) = %q, want %q", in, got, want)
		}
	}
}
