package doclang

import "testing"

func TestContentQuery(t *testing.T) {
	cases := map[string]string{
		// Function words of the query's language go; the rest stays as typed.
		"Who may release a pallet after an excursion?":    "release pallet after excursion?",
		"Quel est le délai de paiement de la facture ?":   "délai paiement facture ?",
		"Combien de jours dans l'entrepôt de Lyon ?":      "jours entrepôt Lyon ?",
		"Combien de temps l’acheteur a-t-il pour payer ?": "temps acheteur payer ?",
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
		"the ai policy":      "ai policy",
		"son of the founder": "son founder",
		// Capitals mark an acronym or a letter, except the words I and A.
		"what is the IT budget": "IT budget",
		"C programming":         "C programming",
		"the vitamin D dosage":  "vitamin D dosage",
		"the plan (a) pricing":  "plan (a) pricing",
		"Can I get A discount":  "get discount",
		// An elided clitic is no typed letter.
		"L'entrepôt est dans la zone ?": "entrepôt zone ?",
		// Nothing stripped: the query comes back as typed.
		"don't panic": "don't panic",
		// Two languages hit as often: unsure, so English, which strips neither.
		"facture de la société": "facture de la société",
		// Nothing but function words keeps the query.
		"what is it": "what is it",
		"":           "",
	}
	for in, want := range cases {
		if got := ContentQuery(in); got != want {
			t.Errorf("ContentQuery(%q) = %q, want %q", in, got, want)
		}
	}
}
