package doclang

import (
	"fmt"
	"strings"
)

// DefaultMainLanguage is the instance main language when none is set.
const DefaultMainLanguage = "en"

// UnsupportedLanguageError reports a language code outside Codes().
type UnsupportedLanguageError struct {
	Code string
}

func (e *UnsupportedLanguageError) Error() string {
	return fmt.Sprintf("unsupported language %q (supported: %s)", e.Code, strings.Join(Codes(), " "))
}

// Normalize trims and lower-cases a language code.
func Normalize(code string) string {
	return strings.ToLower(strings.TrimSpace(code))
}

// Supported reports whether code is one of Codes(), exactly as written.
func Supported(code string) bool {
	for _, c := range Codes() {
		if c == code {
			return true
		}
	}
	return false
}

// Check validates a language code after normalising it and returns the
// normalised form. An empty code is valid and returns "".
func Check(code string) (string, error) {
	n := Normalize(code)
	if n == "" {
		return "", nil
	}
	if !Supported(n) {
		return "", &UnsupportedLanguageError{Code: strings.TrimSpace(code)}
	}
	return n, nil
}

// Resolve picks the output language: the request's over the configured
// instance main language over DefaultMainLanguage. Both inputs are
// validated, so a bad configured value fails even when the request is
// fine. The result is always one of Codes().
func Resolve(request, configured string) (string, error) {
	conf, err := Check(configured)
	if err != nil {
		return "", err
	}
	req, err := Check(request)
	if err != nil {
		return "", err
	}
	switch {
	case req != "":
		return req, nil
	case conf != "":
		return conf, nil
	}
	return DefaultMainLanguage, nil
}

// FixedStrings are the deterministic words code puts around model-written
// statements: section headings and markers. They are bundled, never
// model-written, so output in each supported language is testable.
type FixedStrings struct {
	KeyFacts       string // heading: key facts by entity
	Conflicts      string // heading: contradiction block
	Sources        string // heading: reference table
	NotChecked     string // marker: claims no link covers
	ConflictMarker string // inline marker on a conflicting statement
	Timeline       string // heading: dated entries
	Current        string // label: the current state of a superseded chain
	Earlier        string // label: what the current state replaced
	Decisions      string // heading: decisions with rationale
	OpenQuestions  string // heading: open questions
	Answer         string // heading: the answer to a factual question
	Overview       string // heading: the lead of a brief
	Comparison     string // heading: side-by-side comparison
	FAQ            string // heading: questions and answers
	Updates        string // heading: statements a newer one replaced
	UpdateMarker   string // inline marker on a statement a newer one replaced
	Disagree       string // line over the sides of a contradiction
	NotCheckedFor  string // line: claims no link covers, with a %d count
	Unavailable    string // body of a section the writer could not produce
	NoConflicts    string // line: no conflict between the sources was found
	More           string // heading: passages the document does not summarize
	Support        string // heading: the evidence behind an answer
	Differs        string // heading: how the subjects of a comparison differ
	Changes        string // heading: what changed, from what to what
	AlsoIn         string // heading: passages the document does not state in its own words
	NoStatement    string // line: a subject the sources say nothing about on an aspect
	Undated        string // heading: entries of a timeline no date can be read for
}

// FixedStringsFor returns the fixed strings for a supported code.
func FixedStringsFor(code string) (FixedStrings, bool) {
	fs, ok := fixedStrings[Normalize(code)]
	return fs, ok
}

var fixedStrings = map[string]FixedStrings{
	"en": {
		KeyFacts: "Key facts", Conflicts: "Conflicts", Sources: "Sources",
		NotChecked: "not checked", ConflictMarker: "[conflict]",
		Timeline: "Timeline", Current: "Current", Earlier: "Earlier",
		Decisions: "Decisions", OpenQuestions: "Open questions",
		Answer: "Answer", Overview: "Overview", Comparison: "Comparison", FAQ: "FAQ",
		Updates: "Updates", UpdateMarker: "[updated]", Disagree: "Sources disagree",
		NotCheckedFor: "not checked for conflicts: %d claims", Unavailable: "section unavailable",
		NoConflicts: "No conflict between the sources was found",
		More:        "Other passages",
		Support:     "Supporting evidence", Differs: "What differs", Changes: "What changed",
		AlsoIn: "Also in the sources", NoStatement: "no statement in the sources", Undated: "Undated",
	},
	"fr": {
		KeyFacts: "Points clés", Conflicts: "Contradictions", Sources: "Sources",
		NotChecked: "non vérifié", ConflictMarker: "[contradiction]",
		Timeline: "Chronologie", Current: "Actuel", Earlier: "Auparavant",
		Decisions: "Décisions", OpenQuestions: "Questions ouvertes",
		Answer: "Réponse", Overview: "Vue d'ensemble", Comparison: "Comparaison", FAQ: "Questions fréquentes",
		Updates: "Mises à jour", UpdateMarker: "[mis à jour]", Disagree: "Les sources se contredisent",
		NotCheckedFor: "non vérifié pour les contradictions : %d affirmations", Unavailable: "section indisponible",
		NoConflicts: "Aucune contradiction entre les sources n'a été trouvée",
		More:        "Autres passages",
		Support:     "Éléments à l'appui", Differs: "Ce qui diffère", Changes: "Ce qui a changé",
		AlsoIn: "Aussi dans les sources", NoStatement: "aucune affirmation dans les sources", Undated: "Sans date",
	},
	"es": {
		KeyFacts: "Puntos clave", Conflicts: "Contradicciones", Sources: "Fuentes",
		NotChecked: "no verificado", ConflictMarker: "[contradicción]",
		Timeline: "Cronología", Current: "Actual", Earlier: "Anteriormente",
		Decisions: "Decisiones", OpenQuestions: "Preguntas abiertas", //nolint:misspell // Spanish
		Answer: "Respuesta", Overview: "Resumen", Comparison: "Comparación", FAQ: "Preguntas frecuentes",
		Updates: "Actualizaciones", UpdateMarker: "[actualizado]", Disagree: "Las fuentes no coinciden",
		NotCheckedFor: "no verificado para contradicciones: %d afirmaciones", Unavailable: "sección no disponible",
		NoConflicts: "No se encontró ninguna contradicción entre las fuentes",
		More:        "Otros pasajes",
		Support:     "Pruebas de apoyo", Differs: "En qué se diferencian", Changes: "Qué ha cambiado",
		AlsoIn: "También en las fuentes", NoStatement: "ninguna afirmación en las fuentes", Undated: "Sin fecha",
	},
	"de": {
		KeyFacts: "Kernpunkte", Conflicts: "Widersprüche", Sources: "Quellen",
		NotChecked: "nicht geprüft", ConflictMarker: "[Widerspruch]",
		Timeline: "Zeitverlauf", Current: "Aktuell", Earlier: "Zuvor",
		Decisions: "Entscheidungen", OpenQuestions: "Offene Fragen",
		Answer: "Antwort", Overview: "Überblick", Comparison: "Vergleich", FAQ: "Häufige Fragen",
		Updates: "Aktualisierungen", UpdateMarker: "[aktualisiert]", Disagree: "Die Quellen widersprechen sich",
		NotCheckedFor: "nicht auf Widersprüche geprüft: %d Aussagen", Unavailable: "Abschnitt nicht verfügbar",
		NoConflicts: "Zwischen den Quellen wurde kein Widerspruch gefunden",
		More:        "Weitere Textstellen",
		Support:     "Belege", Differs: "Worin sie sich unterscheiden", Changes: "Was sich geändert hat",
		AlsoIn: "Auch in den Quellen", NoStatement: "keine Aussage in den Quellen", Undated: "Ohne Datum",
	},
	"it": {
		KeyFacts: "Punti chiave", Conflicts: "Contraddizioni", Sources: "Fonti",
		NotChecked: "non verificato", ConflictMarker: "[contraddizione]", //nolint:misspell // Italian
		Timeline: "Cronologia", Current: "Attuale", Earlier: "In precedenza",
		Decisions: "Decisioni", OpenQuestions: "Questioni aperte",
		Answer: "Risposta", Overview: "Panoramica", Comparison: "Confronto", FAQ: "Domande frequenti",
		Updates: "Aggiornamenti", UpdateMarker: "[aggiornato]", Disagree: "Le fonti non concordano",
		NotCheckedFor: "non verificato per contraddizioni: %d affermazioni", Unavailable: "sezione non disponibile", //nolint:misspell // Italian
		NoConflicts: "Non è stata trovata alcuna contraddizione tra le fonti",
		More:        "Altri passaggi",
		Support:     "Elementi a sostegno", Differs: "In cosa differiscono", Changes: "Cosa è cambiato",
		AlsoIn: "Anche nelle fonti", NoStatement: "nessuna affermazione nelle fonti", Undated: "Senza data",
	},
	"ar": {
		KeyFacts: "النقاط الرئيسية", Conflicts: "التناقضات", Sources: "المصادر",
		NotChecked: "لم يُتحقق منه", ConflictMarker: "[تناقض]",
		Timeline: "التسلسل الزمني", Current: "الحالي", Earlier: "سابقًا",
		Decisions: "القرارات", OpenQuestions: "أسئلة مفتوحة",
		Answer: "الإجابة", Overview: "نظرة عامة", Comparison: "مقارنة", FAQ: "الأسئلة الشائعة",
		Updates: "التحديثات", UpdateMarker: "[محدّث]", Disagree: "المصادر غير متفقة",
		NotCheckedFor: "لم يُتحقق من التناقضات: %d ادعاءات", Unavailable: "القسم غير متاح",
		NoConflicts: "لم يُعثر على أي تناقض بين المصادر",
		More:        "مقاطع أخرى",
		Support:     "أدلة داعمة", Differs: "ما يختلف", Changes: "ما تغيّر",
		AlsoIn: "أيضًا في المصادر", NoStatement: "لا توجد عبارة في المصادر", Undated: "بلا تاريخ",
	},
	"pt": {
		KeyFacts: "Pontos principais", Conflicts: "Contradições", Sources: "Fontes",
		NotChecked: "não verificado", ConflictMarker: "[contradição]",
		Timeline: "Cronologia", Current: "Atual", Earlier: "Anteriormente",
		Decisions: "Decisões", OpenQuestions: "Questões em aberto",
		Answer: "Resposta", Overview: "Visão geral", Comparison: "Comparação", FAQ: "Perguntas frequentes",
		Updates: "Atualizações", UpdateMarker: "[atualizado]", Disagree: "As fontes discordam",
		NotCheckedFor: "não verificado quanto a contradições: %d afirmações", Unavailable: "seção indisponível",
		NoConflicts: "Nenhuma contradição entre as fontes foi encontrada",
		More:        "Outras passagens", //nolint:misspell // Portuguese
		Support:     "Evidências de apoio", Differs: "O que difere", Changes: "O que mudou",
		AlsoIn: "Também nas fontes", NoStatement: "nenhuma afirmação nas fontes", Undated: "Sem data",
	},
}

// NameOf is the English name of a supported language code ("French" for
// "fr"), or the code itself when it is not supported. Prompts name the
// output language with it.
func NameOf(code string) string {
	n := Normalize(code)
	for _, p := range profiles {
		if p.lang.Code == n {
			return p.lang.Name
		}
	}
	return code
}

// languageNames are the names of the supported languages in each supported
// language: a source line reads "(French, 2024)" in an English document and
// "(anglais, 2024)" in a French one. The bare ISO codes would read as words
// to a detector: "en" is a Spanish function word.
var languageNames = map[string]map[string]string{
	"en": {"en": "English", "fr": "French", "es": "Spanish", "de": "German", "it": "Italian", "ar": "Arabic", "pt": "Portuguese"},
	"fr": {"en": "anglais", "fr": "français", "es": "espagnol", "de": "allemand", "it": "italien", "ar": "arabe", "pt": "portugais"},
	"es": {"en": "inglés", "fr": "francés", "es": "español", "de": "alemán", "it": "italiano", "ar": "árabe", "pt": "portugués"},
	"de": {"en": "Englisch", "fr": "Französisch", "es": "Spanisch", "de": "Deutsch", "it": "Italienisch", "ar": "Arabisch", "pt": "Portugiesisch"}, //nolint:misspell // German
	"it": {"en": "inglese", "fr": "francese", "es": "spagnolo", "de": "tedesco", "it": "italiano", "ar": "arabo", "pt": "portoghese"},              //nolint:misspell // Italian
	"pt": {"en": "inglês", "fr": "francês", "es": "espanhol", "de": "alemão", "it": "italiano", "ar": "árabe", "pt": "português"},
	"ar": {"en": "الإنجليزية", "fr": "الفرنسية", "es": "الإسبانية", "de": "الألمانية", "it": "الإيطالية", "ar": "العربية", "pt": "البرتغالية"},
}

// LanguageName is the name of the language code in the language in, or ""
// when either is not supported.
func LanguageName(in, code string) string {
	return languageNames[Normalize(in)][Normalize(code)]
}
