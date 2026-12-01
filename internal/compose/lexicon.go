package compose

import (
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/entitylabel"
)

// A marker is a word or phrase that names an intent. Markers are written
// as people write them and matched on the folded query (case, accents and
// punctuation folded, as entity labels are), whole words only; a trailing
// "*" on the last word matches any word that starts with it ("contradict*"
// reads contradiction, contradictory, contradicts).
//
// Every language of doclang.Codes() has a lexicon, so an instance in any of
// them routes a question in any of them: the same word never means two
// intents across the supported languages, and the matcher reads every
// lexicon. The mode detector of the full-text search (English only) is not
// used: a French question must not fall back to a brief because its words
// are not English.
type lexicon struct {
	conflicts, comparison, timeline, changes, decisions, faq, brief []string
	// question holds the words a factual question starts with.
	question []string
}

var lexicons = map[string]lexicon{
	"en": {
		conflicts:  []string{"disagree*", "disagreement*", "contradict*", "conflict*", "inconsisten*", "discrepan*", "open questions", "open issues", "unresolved", "unanswered", "do the sources agree", "do sources agree"},
		comparison: []string{"compare", "compared to", "compared with", "comparison", "versus", "vs", "difference between", "differences between", "differ from"},
		timeline:   []string{"timeline", "chronolog*", "history of", "over time", "evolution", "evolved", "milestones"},
		changes:    []string{"what changed", "what has changed", "what have changed", "changed since", "what is new", "what s new", "latest changes"},
		decisions:  []string{"decided", "decision", "decisions", "decision log", "rationale", "why did we", "why was it decided"},
		faq:        []string{"faq", "frequently asked", "common questions", "recurring questions"},
		brief:      []string{"brief me", "brief on", "a brief", "overview", "summar*", "tell me about", "what do we know", "everything about", "write up", "rundown", "background on"},
		question:   []string{"what is", "what was", "what are", "what were", "when", "where", "who", "which", "how many", "how much", "how long", "how tall", "how high", "how big", "how old", "how far", "is the", "are the", "does", "did", "was the"},
	},
	"fr": {
		conflicts:  []string{"contradict*", "contredi*", "desaccord*", "diverge*", "divergen*", "incoheren*", "questions ouvertes", "non resolu*", "irresolu*", "sont elles d accord", "sont ils d accord", "pas d accord"},
		comparison: []string{"compar*", "par rapport a", "difference entre", "differences entre", "versus", "vs", "face a"},
		timeline:   []string{"chronolog*", "frise", "historique", "evolution", "evolu*", "etapes", "jalons", "calendrier"},
		changes:    []string{"ce qui a change", "a change", "ont change", "change depuis", "mises a jour", "nouveautes", "ce qui a evolue", "a evolue", "ont evolue", "evolue depuis"},
		decisions:  []string{"decide*", "decision", "decisions", "pourquoi a t on", "pourquoi avons nous", "justification", "motif"},
		faq:        []string{"faq", "foire aux questions", "questions frequentes", "questions courantes"},
		brief:      []string{"note de synthese", "synthese", "resume*", "resumer", "point d ensemble", "point sur", "apercu", "presentation", "ce que nous savons", "ce qu on sait", "tout sur", "parle moi de", "dis moi tout"},
		question:   []string{"quel", "quelle", "quels", "quelles", "quand", "ou", "qui", "combien", "comment", "est ce que", "qu est ce que", "quoi"},
	},
	"es": {
		conflicts:  []string{"contradic*", "desacuerdo*", "discrepan*", "preguntas abiertas", "sin resolver", "no resuelto*", "inconsisten*", "las fuentes coinciden"},
		comparison: []string{"compar*", "diferencia entre", "diferencias entre", "frente a", "versus", "vs"},
		timeline:   []string{"cronolog*", "linea de tiempo", "historial", "evolucion", "ha evolucionado", "hitos"},
		changes:    []string{"que ha cambiado", "que cambio", "ha cambiado", "novedades"},
		decisions:  []string{"decidio", "decidido", "decision", "decisiones", "por que se decidio", "justificacion", "motivo"}, //nolint:misspell // Spanish
		faq:        []string{"faq", "preguntas frecuentes", "preguntas habituales"},
		brief:      []string{"resumen", "resume", "resumir", "vision general", "panorama", "hablame de", "cuentame sobre", "todo sobre", "que sabemos sobre", "informe sobre"},
		question:   []string{"que", "cual", "cuales", "cuando", "donde", "quien", "cuanto", "cuantos", "cuantas", "como"},
	},
	"de": {
		conflicts:  []string{"widerspr*", "uneinig*", "diskrepanz*", "offene fragen", "ungeklart*", "ungelost*", "stimmen die quellen"},
		comparison: []string{"vergleich*", "gegenuber", "unterschied zwischen", "unterschiede zwischen", "versus", "vs"},
		timeline:   []string{"zeitleiste", "chronolog*", "zeitstrahl", "verlauf", "entwicklung", "meilensteine"},
		changes:    []string{"was hat sich geandert", "was anderte sich", "geandert seit", "neuigkeiten"},
		decisions:  []string{"entschied*", "entscheidung*", "warum wurde", "begrundung"},
		faq:        []string{"faq", "haufige fragen", "haufigen fragen", "haufig gestellte fragen"},
		brief:      []string{"uberblick", "zusammenfassung", "zusammenfass*", "ubersicht", "erzahl mir von", "alles uber", "was wissen wir uber"},
		question:   []string{"was", "wann", "wo", "wer", "welche", "welcher", "welches", "wie viele", "wie viel", "wie lang", "wie hoch", "wie gros"},
	},
	"it": {
		conflicts:  []string{"contraddi*", "disaccord*", "discrepan*", "domande aperte", "irrisolt*", "incoerenz*", "le fonti concordano"},
		comparison: []string{"confront*", "parago*", "differenza tra", "differenze tra", "rispetto a", "versus", "vs"},
		timeline:   []string{"cronolog*", "linea del tempo", "storico", "evoluzione", "tappe"},
		changes:    []string{"e cambiato", "cosa e cambiato", "che cosa e cambiato", "cambiato dal", "novita"},
		decisions:  []string{"deciso", "decisione", "decisioni", "perche e stato deciso", "motivazione"},
		faq:        []string{"faq", "domande frequenti"},
		brief:      []string{"riepilogo", "riassunto", "riassum*", "panoramica", "sintesi", "parlami di", "tutto su", "cosa sappiamo su", "quadro generale"},
		question:   []string{"che cosa", "cosa", "quando", "dove", "chi", "quale", "quali", "quanto", "quanti", "quante", "come"},
	},
	"pt": {
		conflicts:  []string{"contradi*", "contradiz*", "contraditor*", "desacordo*", "discord*", "discrepanc*", "perguntas em aberto", "perguntas abertas", "nao resolvid*", "inconsistenc*"},
		comparison: []string{"compar*", "diferenca entre", "diferencas entre", "versus", "vs", "em relacao a"},
		timeline:   []string{"cronolog*", "linha do tempo", "historico", "evolucao", "marcos"},
		changes:    []string{"o que mudou", "mudou desde", "novidades"},
		decisions:  []string{"decidiu", "decidido", "decisao", "decisoes", "por que foi decidido", "justificativa", "motivo"},
		faq:        []string{"faq", "perguntas frequentes"},
		brief:      []string{"resumo", "resuma", "resumir", "visao geral", "panorama", "fale me sobre", "fale sobre", "tudo sobre", "o que sabemos sobre", "sintese"},
		question:   []string{"qual", "quais", "quando", "onde", "quem", "quanto", "quantos", "quantas", "como", "o que"},
	},
	"ar": {
		conflicts:  []string{"تناقض", "تناقضات", "متناقض", "تتناقض", "خلاف", "اختلاف المصادر", "أسئلة مفتوحة", "غير محسوم", "غير محلول", "تضارب"},
		comparison: []string{"قارن", "مقارنة", "قارنوا", "الفرق بين", "الفروق بين", "مقابل"},
		timeline:   []string{"جدول زمني", "تسلسل زمني", "كرونولوجيا", "تطور", "محطات"},
		changes:    []string{"ما الذي تغير", "ماذا تغير", "تغير منذ", "مستجدات"},
		decisions:  []string{"قرر", "تقرر", "قرار", "قرارات", "لماذا تقرر", "مبررات"},
		faq:        []string{"الأسئلة الشائعة", "أسئلة متكررة"},
		brief:      []string{"ملخص", "لخص", "نظرة عامة", "حدثني عن", "كل شيء عن", "ماذا نعرف عن", "موجز"},
		question:   []string{"ما هو", "ما هي", "ماذا", "متى", "اين", "من", "كم", "كيف"},
	},
}

// compiled markers, folded once.
type marker struct {
	words  []string
	prefix bool // the last word matches by prefix
	raw    string
}

var compiled = compileLexicons()

type compiledLexicon struct {
	byStructure map[string][]marker
	question    []marker
}

func compileLexicons() map[string]compiledLexicon {
	out := make(map[string]compiledLexicon, len(lexicons))
	for code, lx := range lexicons {
		c := compiledLexicon{byStructure: map[string][]marker{}}
		for name, list := range map[string][]string{
			Conflicts: lx.conflicts, Comparison: lx.comparison, Timeline: lx.timeline, Changes: lx.changes,
			Decisions: lx.decisions, FAQ: lx.faq, Brief: lx.brief,
		} {
			c.byStructure[name] = compileMarkers(list)
		}
		c.question = compileMarkers(lx.question)
		out[code] = c
	}
	return out
}

func compileMarkers(list []string) []marker {
	out := make([]marker, 0, len(list))
	for _, raw := range list {
		prefix := strings.HasSuffix(raw, "*")
		words := strings.Fields(entitylabel.Norm(strings.TrimSuffix(raw, "*")))
		if len(words) == 0 {
			continue
		}
		out = append(out, marker{words: words, prefix: prefix, raw: raw})
	}
	return out
}

// matches reports whether the marker's words appear in order, whole words,
// in the folded query tokens.
func (m marker) matches(tokens []string) bool {
	n := len(m.words)
	for i := 0; i+n <= len(tokens); i++ {
		ok := true
		for j, w := range m.words {
			last := j == n-1
			if tokens[i+j] == w || (last && m.prefix && strings.HasPrefix(tokens[i+j], w)) {
				continue
			}
			ok = false
			break
		}
		if ok {
			return true
		}
	}
	return false
}

// startsWith reports whether the tokens begin with the marker's words.
func (m marker) startsWith(tokens []string) bool {
	if len(tokens) < len(m.words) {
		return false
	}
	for j, w := range m.words {
		if tokens[j] != w {
			return false
		}
	}
	return true
}

// changeWords are the words a change is told with, per language, folded: a
// statement that holds one states a value that moved. Whole words, matched on
// the folded text; a trailing "*" is any ending.
var changeWords = map[string][]string{
	"en": {"changed", "change", "changes", "moves", "moved", "rises", "rose", "raised", "increased", "decreased", "became", "previously", "formerly", "no longer", "replaced", "updated", "revised", "postponed", "delayed", "newer", "latest"},
	"fr": {"change", "changee", "passe", "passee", "releve", "relevee", "repousse", "repoussee", "devenu", "devient", "desormais", "auparavant", "anciennement", "remplace", "remplacee", "mis a jour", "revise", "retarde", "augmente", "diminue", "plus recent"},
	"es": {"cambio", "cambiado", "paso", "ahora", "antes", "anteriormente", "reemplazado", "actualizado", "revisado", "aplazado", "aumento"},
	"de": {"geandert", "wurde", "jetzt", "fruher", "bisher", "ersetzt", "aktualisiert", "verschoben", "erhoht"},
	"it": {"cambiato", "ora", "prima", "precedentemente", "sostituito", "aggiornato", "rinviato", "aumentato"},
	"pt": {"mudou", "mudado", "agora", "antes", "anteriormente", "substituido", "atualizado", "adiado", "aumentou"},
	"ar": {"تغير", "أصبح", "الآن", "سابقا", "استبدل", "حدث", "تأجل"},
}

// saysChange reports whether a text holds a word of a change in any
// supported language.
func saysChange(text string) bool {
	tokens := strings.Fields(entitylabel.Norm(text))
	for code := range changeWords {
		for _, m := range compiledChange[code] {
			if m.matches(tokens) {
				return true
			}
		}
	}
	return false
}

var compiledChange = func() map[string][]marker {
	out := map[string][]marker{}
	for code, ws := range changeWords {
		out[code] = compileMarkers(ws)
	}
	return out
}()
