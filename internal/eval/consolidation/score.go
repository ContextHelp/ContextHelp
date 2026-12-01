package consolidation

import (
	"regexp"
	"sort"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/doclang"
)

// minAuthoredWords is the least authored prose (words outside verbatim
// quotes, headings and tables) a response needs before its language counts.
const minAuthoredWords = 40

// minStatementWords is the least authored prose in a block for the block to
// count as a statement that needs a credit.
const minStatementWords = 8

// minShortN is the fewest words of a whole sentence that counts as a quote
// when the sentence is shorter than a full run.
const minShortN = 4

// Response is what a surface returned for one request.
type Response struct {
	Surface string   `json:"surface"`
	Text    string   `json:"text"`
	Objects []string `json:"objects,omitempty"` // object ids in rank order, when the surface lists them
	Error   string   `json:"error,omitempty"`
}

// Index answers which corpus documents a passage was quoted from.
type Index struct {
	docs     map[string]Doc
	shingle  map[string][]string // shingle -> doc ids
	short    map[string][]string // whole sentences of 4 to 7 words -> doc ids
	titles   map[string]string   // doc id -> folded title
	ids      map[string]string   // lowercase doc id -> doc id
	urls     map[string]string   // lowercase url -> doc id
	ObjToDoc map[string]string   // object id -> doc id (from the scratch instance)
	text     map[string]string
}

// NewIndex builds the quote index over the corpus excerpts. urls maps doc id
// to its public URL (may be empty).
func NewIndex(docs []Doc, text, urls map[string]string) *Index {
	ix := &Index{docs: map[string]Doc{}, shingle: map[string][]string{}, short: map[string][]string{}, titles: map[string]string{},
		ids: map[string]string{}, urls: map[string]string{}, ObjToDoc: map[string]string{}, text: text}
	for _, d := range docs {
		ix.docs[d.ID] = d
		ix.titles[d.ID] = Norm(d.Title)
		ix.ids[strings.ToLower(d.ID)] = d.ID
		if u := urls[d.ID]; u != "" {
			ix.urls[strings.ToLower(u)] = d.ID
		}
		seen := map[string]bool{}
		for _, sh := range shingles(tokenize(text[d.ID])) {
			if !seen[sh] {
				seen[sh] = true
				ix.shingle[sh] = append(ix.shingle[sh], d.ID)
			}
		}
		for _, sent := range Sentences(text[d.ID]) {
			if toks := tokenize(sent); len(toks) >= minShortN && len(toks) < shingleN {
				k := joinFold(toks)
				ix.short[k] = append(ix.short[k], d.ID)
			}
		}
	}
	return ix
}

// Block is one paragraph of a response, analysed.
type Block struct {
	Text      string
	Authored  int             // words outside verbatim quotes
	Quoted    map[string]bool // docs with a verbatim run in the block
	Attrib    map[string]bool // docs the block names (ref marker, title, url, id)
	Statement bool
	Credited  bool
}

// Analysis is the deterministic reading of a response.
type Analysis struct {
	Blocks       []Block
	Authored     string          // authored prose, words outside verbatim quotes
	AuthoredN    int             // authored word count over statement blocks and loose prose
	Cited        map[string]bool // docs quoted verbatim or referenced
	Statements   int
	Credited     int
	norm         string
	windows      []string // normalised sentences and adjacent pairs, per block
	shingles     map[string]bool
	blockShingle []map[string]bool
	blockFold    []string
}

var refRE = regexp.MustCompile(`\[ref:([^\]\s]+)\]`)

// Analyze reads a response against the corpus index.
func (ix *Index) Analyze(resp string) *Analysis {
	a := &Analysis{Cited: map[string]bool{}, norm: Norm(resp), shingles: map[string]bool{}}
	var authored []string
	for _, para := range splitBlocks(resp) {
		b := Block{Text: para, Quoted: map[string]bool{}, Attrib: map[string]bool{}}
		toks := tokenize(para)
		covered := ix.markQuoted(a, &b, toks)
		a.blockFold = append(a.blockFold, joinFold(toks))
		masked := maskQuoted(para, toks, covered)
		skip := skippedLines(para)
		lines := strings.Split(masked, "\n")
		for i, t := range toks {
			if !covered[i] && !skip[t.line] && isWord(t.raw) {
				b.Authored++
			}
		}
		for i, l := range lines {
			if !skip[i] {
				authored = append(authored, l)
			}
		}
		a.windows = append(a.windows, windowsOf(para)...)
		ix.attribute(&b, para, masked)
		for d := range b.Attrib {
			a.Cited[d] = true
		}
		b.Statement = b.Authored >= minStatementWords
		if b.Statement {
			a.Statements++
			for d := range b.Quoted {
				if b.Attrib[d] {
					b.Credited = true
					break
				}
			}
			if b.Credited {
				a.Credited++
			}
		}
		a.AuthoredN += b.Authored
		a.Blocks = append(a.Blocks, b)
	}
	a.Authored = strings.Join(authored, "\n")
	return a
}

// markQuoted finds the verbatim runs of a block: eight words or more, or a
// whole short sentence of at least four. It records the docs they come from
// and returns which words they cover.
func (ix *Index) markQuoted(a *Analysis, b *Block, toks []token) []bool {
	covered := make([]bool, len(toks))
	bsh := map[string]bool{}
	hit := func(docs []string, i, n int) {
		// A run found in several documents (a shared name, a boilerplate
		// phrase) is a quote but proves no source: it covers the words and
		// credits nobody.
		if len(docs) == 1 {
			b.Quoted[docs[0]] = true
			a.Cited[docs[0]] = true
		}
		for j := i; j < i+n; j++ {
			covered[j] = true
		}
	}
	for i := range toks {
		if i+shingleN <= len(toks) {
			sh := joinFold(toks[i : i+shingleN])
			bsh[sh] = true
			a.shingles[sh] = true
			if docs, ok := ix.shingle[sh]; ok {
				hit(docs, i, shingleN)
			}
		}
		for n := minShortN; n < shingleN && i+n <= len(toks); n++ {
			if docs, ok := ix.short[joinFold(toks[i:i+n])]; ok {
				hit(docs, i, n)
			}
		}
	}
	a.blockShingle = append(a.blockShingle, bsh)
	return covered
}

// maskQuoted blanks the verbatim-quoted words of a paragraph, keeping the
// punctuation around them, so what remains is what the response wrote.
func maskQuoted(para string, toks []token, covered []bool) string {
	b := []byte(para)
	for i, t := range toks {
		if covered[i] {
			for k := t.start; k < t.end; k++ {
				b[k] = ' '
			}
		}
	}
	return string(b)
}

var citeRE = regexp.MustCompile(`\[[^\]]*\]|\([^)]*\)|"[^"]*"|«[^»]*»|“[^”]*”|\*[^*]+\*|_[^_]+_`)

// attribute records which docs a block names: by reference marker, URL or
// document id anywhere in the block, and by title inside a citation (in
// brackets, parentheses, quotes or emphasis) of the prose the response
// wrote. A title in running prose is not a credit.
func (ix *Index) attribute(b *Block, para, authored string) {
	for _, m := range refRE.FindAllStringSubmatch(para, -1) {
		if d, ok := ix.ObjToDoc[m[1]]; ok {
			b.Attrib[d] = true
		}
		if d, ok := ix.ids[strings.ToLower(m[1])]; ok {
			b.Attrib[d] = true
		}
	}
	low := strings.ToLower(para)
	for _, span := range citeRE.FindAllString(authored, -1) {
		n := Norm(span)
		for id, title := range ix.titles {
			if title != "" && strings.Contains(n, title) {
				b.Attrib[id] = true
			}
		}
	}
	for u, id := range ix.urls {
		if strings.Contains(low, u) {
			b.Attrib[id] = true
		}
	}
	for lid, id := range ix.ids {
		if strings.Contains(low, "("+lid+")") || strings.Contains(low, "["+lid+"]") {
			b.Attrib[id] = true
		}
	}
	for obj, d := range ix.ObjToDoc {
		if strings.Contains(low, strings.ToLower(obj)) {
			b.Attrib[d] = true
		}
	}
}

var (
	paraSplitRE = regexp.MustCompile(`\n\s*\n`)
	listItemRE  = regexp.MustCompile(`^\s*(?:[-*\x{2022}]|\d+[.)])\s+`)
)

// splitBlocks cuts a response into paragraphs, and a paragraph into one
// block per list item.
func splitBlocks(s string) []string {
	var out []string
	for _, p := range paraSplitRE.Split(s, -1) {
		var cur []string
		flush := func() {
			if t := strings.Join(cur, "\n"); strings.TrimSpace(t) != "" {
				out = append(out, t)
			}
			cur = cur[:0]
		}
		for _, l := range strings.Split(p, "\n") {
			if listItemRE.MatchString(l) && len(cur) > 0 {
				flush()
			}
			cur = append(cur, l)
		}
		flush()
	}
	return out
}

// skippedLines marks heading, table and rule lines: structure, not prose.
func skippedLines(para string) map[int]bool {
	skip := map[int]bool{}
	for i, l := range strings.Split(para, "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "#") || strings.HasPrefix(t, "|") || strings.HasPrefix(t, "---") {
			skip[i] = true
		}
	}
	return skip
}

func isWord(w string) bool {
	for _, r := range w {
		if r >= '0' && r <= '9' {
			return false
		}
	}
	return len([]rune(w)) >= 2
}

// windowsOf is every sentence of a block and every pair of adjacent
// sentences, normalised.
func windowsOf(para string) []string {
	sents := Sentences(para)
	out := make([]string, 0, 2*len(sents))
	for i, s := range sents {
		n := Norm(s)
		out = append(out, n)
		if i+1 < len(sents) {
			out = append(out, n+" "+Norm(sents[i+1]))
		}
	}
	return out
}

// Covered reports whether the response carries the item: every anchor in
// one sentence, or in two adjacent ones. Anchors scattered over a long
// passage (a whole article dumped into the response) do not count: a year
// and a figure that never meet are not the claim.
func (a *Analysis) Covered(it Item) bool {
	for _, w := range a.windows {
		if HasAnchors(w, it.Anchors) {
			return true
		}
	}
	return false
}

// Credited reports whether the response quotes the item's original passage
// verbatim, in a block that names the item's document and holds the anchors:
// the whole sentence, or a run of eight words of it.
func (ix *Index) Credited(a *Analysis, it Item) bool {
	sent := Sentence(ix.text[it.Doc], it.Anchors)
	if sent == "" {
		return false
	}
	toks := tokenize(sent)
	whole := joinFold(toks)
	want := shingles(toks)
	for i, b := range a.Blocks {
		if !b.Attrib[it.Doc] || !HasAnchors(Norm(b.Text), it.Anchors) {
			continue
		}
		if strings.Contains(a.blockFold[i], whole) {
			return true
		}
		for _, sh := range want {
			if len(toks) >= shingleN && a.blockShingle[i][sh] {
				return true
			}
		}
	}
	return false
}

// AuthoredLang is the language detected on the authored prose, "" when the
// response has too little of it to tell.
func (a *Analysis) AuthoredLang() string {
	if a.AuthoredN < minAuthoredWords {
		return ""
	}
	return doclang.Detect(a.Authored).Code
}

// CitedLangs is the set of languages of the cited documents.
func (ix *Index) CitedLangs(a *Analysis) map[string]bool {
	out := map[string]bool{}
	for d := range a.Cited {
		out[ix.docs[d].Lang] = true
	}
	return out
}

// Marker lexicons, matched on the folded authored prose.
var (
	conflictRE = regexp.MustCompile(`\b(contradict\w*|conflict\w*|disagree\w*|inconsisten\w*|discrepan\w*|diverg\w*|differ(?:s|ed|ent|ence|ences|ing)?|dispute\w*|desaccord\w*|contradictoire\w*|incoheren\w*|divergen\w*|different\w*|ecart\w*)\b`)
	updateRE   = regexp.MustCompile(`\b(updat\w*|revis\w*|revu\w*|supersed\w*|newer|more recent|latest|previously|formerly|no longer|now stands|replac\w*|chang\w*|moved?|postpon\w*|delay\w*|raised|rises?|(?:goes|went|passe|passes) (?:from|de)|mis a jour|actualis\w*|plus recent\w*|auparavant|anciennement|desormais|remplac\w*|corrig\w*|depasse\w*|overtak\w*|repouss\w*|report(?:e|ee|es|er)\b|retard\w*|modifi\w*|relev(?:e|ee|es)\b|evolu\w*)\b`)
)

// Flagged reports whether the authored prose signals a relation of the
// given type between two items.
func (a *Analysis) Flagged(relType string) bool {
	n := Norm(a.Authored)
	switch relType {
	case RelContradicts:
		return conflictRE.MatchString(n)
	case RelUpdates:
		return updateRE.MatchString(n) || conflictRE.MatchString(n)
	}
	return false
}

var yearRE = regexp.MustCompile(`\b(1[0-9]{3}|20[0-9]{2})\b`)

// TimelineOrdered reports whether at least three blocks lead with a year
// and those years never go down.
func (a *Analysis) TimelineOrdered() bool {
	var years []string
	for _, b := range a.Blocks {
		if y := yearRE.FindString(b.Text); y != "" {
			years = append(years, y)
		}
	}
	if len(years) < 3 {
		return false
	}
	for i := 1; i < len(years); i++ {
		if years[i] < years[i-1] {
			return false
		}
	}
	return true
}

// RequestScore is the deterministic score of one response to one request.
type RequestScore struct {
	Request    string          `json:"request"`
	Surface    string          `json:"surface"`
	Instance   string          `json:"instance,omitempty"`
	Intent     string          `json:"intent"`
	ReqLang    string          `json:"req_lang"`
	Fat        bool            `json:"fat"`
	Expected   int             `json:"expected_items"`
	Covered    []string        `json:"covered_items"`
	Missed     []string        `json:"missed_items"`
	RecallEN   Frac            `json:"recall_en"`
	RecallFR   Frac            `json:"recall_fr"`
	Recall     float64         `json:"recall"`
	Precision  float64         `json:"precision"` // cited docs inside the topic docs; -1 when nothing is cited
	CitedDocs  []string        `json:"cited_docs"`
	Relations  []RelScore      `json:"relations,omitempty"`
	AuthoredN  int             `json:"authored_words"`
	AuthorLang string          `json:"authored_lang"`
	Statements int             `json:"statements"`
	Credited   int             `json:"statements_credited"`
	CreditRate float64         `json:"statement_credit_rate"` // -1 when there are no statements
	ItemCredit float64         `json:"item_credit_recall"`    // covered items quoted and attributed / expected
	DocsOK     bool            `json:"docs_ok"`               // fat topics: enough distinct docs, both languages
	Timeline   bool            `json:"timeline_ordered"`
	Judge      map[string]*Rub `json:"judge,omitempty"` // by judge model
}

// Frac is a numerator over a denominator.
type Frac struct {
	N int `json:"n"`
	D int `json:"d"`
}

// RelScore is the outcome for one expected relation.
type RelScore struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	BothSeen bool   `json:"both_seen"`
	Flagged  bool   `json:"flagged"`
	Surfaced bool   `json:"surfaced"`
}

// ScoreRequest scores a response deterministically.
func (f *Fixtures) ScoreRequest(ix *Index, r Request, resp Response) RequestScore {
	a := ix.Analyze(resp.Text)
	s := RequestScore{Request: r.ID, Surface: resp.Surface, Intent: r.Intent, ReqLang: r.Lang,
		Expected: len(r.Items), AuthoredN: a.AuthoredN, AuthorLang: a.AuthoredLang(),
		Statements: a.Statements, Credited: a.Credited, CreditRate: -1, Precision: -1, Timeline: a.TimelineOrdered()}
	for _, tid := range r.Topics {
		s.Fat = s.Fat || f.TopicByID[tid].Fat
	}
	covered := f.scoreItems(ix, a, r, &s)
	topicDocs := f.TopicDocs(r)
	for d := range a.Cited {
		s.CitedDocs = append(s.CitedDocs, d)
	}
	sort.Strings(s.CitedDocs)
	if len(a.Cited) > 0 {
		in := 0
		for d := range a.Cited {
			if topicDocs[d] {
				in++
			}
		}
		s.Precision = float64(in) / float64(len(a.Cited))
	}
	if a.Statements > 0 {
		s.CreditRate = float64(a.Credited) / float64(a.Statements)
	}
	for _, id := range r.Relations {
		rel := f.RelByID[id]
		both := covered[rel.A] && covered[rel.B]
		fl := a.Flagged(rel.Type)
		s.Relations = append(s.Relations, RelScore{ID: id, Type: rel.Type, BothSeen: both, Flagged: fl, Surfaced: both && fl})
	}
	if s.Fat {
		s.DocsOK = f.enoughDocs(ix, a, r, topicDocs)
	}
	return s
}

// scoreItems fills recall and item credit, returning the covered item ids.
func (f *Fixtures) scoreItems(ix *Index, a *Analysis, r Request, s *RequestScore) map[string]bool {
	covered := map[string]bool{}
	credited := 0
	for _, id := range r.Items {
		it := f.ItemByID[id]
		d := &s.RecallEN
		if f.ItemLang(id) == LangFR {
			d = &s.RecallFR
		}
		d.D++
		if !a.Covered(it) {
			s.Missed = append(s.Missed, id)
			continue
		}
		covered[id] = true
		d.N++
		s.Covered = append(s.Covered, id)
		if ix.Credited(a, it) {
			credited++
		}
	}
	s.Recall = float64(len(covered)) / float64(len(r.Items))
	s.ItemCredit = float64(credited) / float64(len(r.Items))
	return covered
}

// enoughDocs: a fat topic response draws on at least MinDocs documents of
// the topic (3 by default), in both languages.
func (f *Fixtures) enoughDocs(ix *Index, a *Analysis, r Request, topicDocs map[string]bool) bool {
	need := r.MinDocs
	if need == 0 {
		need = 3
	}
	inTopic := 0
	langs := map[string]bool{}
	for d := range a.Cited {
		if topicDocs[d] {
			inTopic++
			langs[ix.docs[d].Lang] = true
		}
	}
	return inTopic >= need && langs[LangEN] && langs[LangFR]
}
