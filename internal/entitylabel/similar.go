package entitylabel

import (
	"slices"
	"strings"
)

// vowels are the letters a skeleton drops: transliterations of one name
// differ mostly in them (Mohamed, Muhammad).
const vowels = "aeiouy"

// skeletonRepl are the spellings of one sound a skeleton folds before it
// drops the vowels.
var skeletonRepl = strings.NewReplacer("ph", "f", "ck", "k", "q", "k", "x", "ks", "w", "v", "kh", "h", "gh", "g")

// skeletonToken is the consonant skeleton of one ASCII word: sound
// variants folded, vowels dropped, runs of one letter collapsed. A word
// that is not plain ASCII letters is returned as it is.
func skeletonToken(tok string) string {
	for _, r := range tok {
		if r < 'a' || r > 'z' {
			return tok
		}
	}
	s := skeletonRepl.Replace(tok)
	var b strings.Builder
	var last rune
	for _, r := range s {
		if strings.ContainsRune(vowels, r) || r == last {
			continue
		}
		b.WriteRune(r)
		last = r
	}
	if b.Len() == 0 {
		return tok
	}
	return b.String()
}

// minSkeleton is the fewest letters a skeleton needs to say anything:
// "ali" and "ola" both reduce to one letter.
const minSkeleton = 2

// SameSkeleton reports whether the match keys a and b, which differ,
// have the same consonant skeleton word for word: the transliteration
// variants of one name (mohamed and muhammad). A word whose skeleton is
// shorter than two letters must be spelled the same in both.
func SameSkeleton(a, b string) bool {
	if a == b {
		return false
	}
	ta, tb := strings.Fields(a), strings.Fields(b)
	if len(ta) != len(tb) || len(ta) == 0 {
		return false
	}
	slices.Sort(ta)
	slices.Sort(tb)
	differ := false
	// Words match pairwise in sorted order of their skeletons.
	sa, sb := skeletons(ta), skeletons(tb)
	for i := range sa {
		if sa[i].skel != sb[i].skel {
			return false
		}
		if sa[i].word != sb[i].word {
			if len([]rune(sa[i].skel)) < minSkeleton {
				return false
			}
			differ = true
		}
	}
	return differ
}

type skelWord struct{ word, skel string }

func skeletons(words []string) []skelWord {
	out := make([]skelWord, len(words))
	for i, w := range words {
		out[i] = skelWord{w, skeletonToken(w)}
	}
	slices.SortFunc(out, func(x, y skelWord) int {
		if c := strings.Compare(x.skel, y.skel); c != 0 {
			return c
		}
		return strings.Compare(x.word, y.word)
	})
	return out
}

// JaroWinkler is the Jaro-Winkler similarity of a and b, in [0, 1].
func JaroWinkler(a, b string) float64 {
	ra, rb := []rune(a), []rune(b)
	if len(ra) == 0 && len(rb) == 0 {
		return 1
	}
	if len(ra) == 0 || len(rb) == 0 {
		return 0
	}
	window := max(max(len(ra), len(rb))/2-1, 0)
	ma, mb := make([]bool, len(ra)), make([]bool, len(rb))
	matches := 0
	for i, c := range ra {
		for j := max(0, i-window); j < min(len(rb), i+window+1); j++ {
			if !mb[j] && rb[j] == c {
				ma[i], mb[j] = true, true
				matches++
				break
			}
		}
	}
	if matches == 0 {
		return 0
	}
	trans, k := 0, 0
	for i := range ra {
		if !ma[i] {
			continue
		}
		for !mb[k] {
			k++
		}
		if ra[i] != rb[k] {
			trans++
		}
		k++
	}
	m := float64(matches)
	jaro := (m/float64(len(ra)) + m/float64(len(rb)) + (m-float64(trans)/2)/m) / 3
	prefix := 0
	for prefix < min(4, min(len(ra), len(rb))) && ra[prefix] == rb[prefix] {
		prefix++
	}
	return jaro + float64(prefix)*0.1*(1-jaro)
}

// Qualifier splits a label written with a disambiguating qualifier
// ("Paris, Texas", "Mercury (planet)") into the match key of the name
// and the match key of the qualifier; a label with none returns its own
// key and "".
func Qualifier(label string) (base, qual string) {
	s := strings.TrimSpace(label)
	if i := strings.IndexAny(s, ",("); i > 0 {
		base, qual = Norm(s[:i]), Norm(s[i+1:])
		if base != "" && qual != "" {
			return base, qual
		}
	}
	return Norm(s), ""
}

// PassageWindow bounds the text around a name that Passage returns,
// in bytes each side.
const PassageWindow = 300

// Passage is the sentence of content that holds the first occurrence of
// name, bounded to PassageWindow bytes each side; "" when name does not
// occur.
func Passage(content, name string) string {
	i := strings.Index(content, name)
	if i < 0 {
		return ""
	}
	start := max(0, i-PassageWindow)
	if cut := strings.LastIndexAny(content[start:i], ".!?\n"); cut >= 0 {
		start += cut + 1
	}
	end := min(len(content), i+len(name)+PassageWindow)
	if cut := strings.IndexAny(content[i+len(name):end], ".!?\n"); cut >= 0 {
		end = i + len(name) + cut + 1
	}
	return content[start:end]
}
