// Package episodespec parses and evaluates --episodes filter expressions for
// selective podcast and YouTube backfill and sync.
//
// # Supported Selectors
//
// Selectors may be combined (space-separated) and are evaluated together:
//   - Negative count: -N (e.g. -10) or latest:N -> latest N episodes (newest first).
//   - Positive count: N (e.g. 10) -> earliest N episodes (oldest first).
//   - 1-based index ranges: 1-3,7 -> episodes at 1-based positions 1, 2, 3, and 7.
//   - Explicit IDs/GUIDs: id:<id>, guid:<guid>, yt:video:<id>, youtube:<id>.
//   - Exact date: YYYY-MM-DD (ISO) or MM/DD/YYYY (slash month-first).
//     Ambiguous hyphenated MM-DD-YYYY (e.g. 05-12-2025) is explicitly rejected.
//   - Date range: start..end, start.., ..end, or standalone relative span (7d, 30d).
//     Supports ISO YYYY-MM-DD, MM/DD/YYYY, and internal/timeframe relative durations.
//   - Keywords and quoted phrases: e.g. circadian or "sleep architecture",
//     matched case-insensitively against title, description, and stored transcript.
package episodespec

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/ideacrafterslabs/ctxt/internal/timeframe"
)

// ErrInvalidSpec marks a malformed, empty, ambiguous, or conflicting --episodes spec.
var ErrInvalidSpec = errors.New("invalid episodes spec")

const rangeSeparator = ".."

var (
	ambiguousHyphenDateRe = regexp.MustCompile(`^[0-9]{1,2}-[0-9]{1,2}-[0-9]{4}$`)
	isoDateRe             = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
	slashDateRe           = regexp.MustCompile(`^[0-9]{1,2}/[0-9]{1,2}/[0-9]{4}$`)
	relativeSpanRe        = regexp.MustCompile(`^[0-9]{1,6}[mhdw]$`)
	negCountRe            = regexp.MustCompile(`^-[0-9]+$`)
	posCountRe            = regexp.MustCompile(`^[0-9]+$`)
	indexExprRe           = regexp.MustCompile(`^[0-9]+(-[0-9]+)?(,[0-9]+(-[0-9]+)?)*$`)
	numericHyphenLikeRe   = regexp.MustCompile(`^[0-9-]+$`)
	numericSlashLikeRe    = regexp.MustCompile(`^[0-9/]+$`)
)

// Candidate represents one episode available in a feed or channel catalog.
type Candidate struct {
	// Index is the optional 1-based position in the source catalog (defaults to slice index + 1).
	Index               int
	GUID                string
	SourceKey           string
	VideoID             string
	Title               string
	Description         string
	Link                string
	Published           string
	Transcript          string
	HasStoredTranscript bool
	Raw                 map[string]any
}

// Result is the outcome of evaluating a Spec against a candidate list.
type Result struct {
	Matched               []Candidate
	TotalCandidates       int
	TranscriptUnavailable bool
}

// dateSelector stores a single normalized timeframe selector ready for evaluation at now.
type dateSelector struct {
	raw        string
	sinceOnly  bool
	rangeValue string
}

// Spec is a parsed --episodes specification.
type Spec struct {
	Raw      string
	Count    int // <0: latest (-Count), >0: earliest (Count), 0: unset
	Indices  map[int]bool
	MaxIndex int
	IDs      []string
	Dates    []dateSelector
	Keywords []string
	Location *time.Location
	hasCount bool
	idSet    map[string]bool
	videoIDs map[string]bool
}

// Parse parses raw using time.UTC for bare calendar dates.
func Parse(raw string) (*Spec, error) {
	return ParseWithLocation(raw, time.UTC)
}

// ParseWithLocation parses raw using loc for bare calendar dates and relative spans.
func ParseWithLocation(raw string, loc *time.Location) (*Spec, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: spec cannot be empty", ErrInvalidSpec)
	}
	if loc == nil {
		loc = time.UTC
	}

	tokens, err := tokenize(trimmed)
	if err != nil {
		return nil, err
	}
	if len(tokens) == 0 {
		return nil, fmt.Errorf("%w: spec cannot be empty", ErrInvalidSpec)
	}

	spec := &Spec{
		Raw:      trimmed,
		Location: loc,
	}
	for _, tok := range tokens {
		if err := spec.addToken(tok); err != nil {
			return nil, err
		}
	}
	return spec, nil
}

type token struct {
	text   string
	quoted bool
}

func tokenize(s string) ([]token, error) {
	var tokens []token
	var cur strings.Builder
	inQuote := false
	var quoteChar rune

	for _, r := range s {
		if inQuote {
			if r == quoteChar {
				inQuote = false
				text := strings.TrimSpace(cur.String())
				if text == "" {
					return nil, fmt.Errorf("%w: empty quoted phrase", ErrInvalidSpec)
				}
				tokens = append(tokens, token{text: text, quoted: true})
				cur.Reset()
				continue
			}
			cur.WriteRune(r)
			continue
		}
		if r == '"' || r == '\'' {
			if cur.Len() > 0 {
				tokens = append(tokens, token{text: cur.String()})
				cur.Reset()
			}
			inQuote = true
			quoteChar = r
			continue
		}
		if unicode.IsSpace(r) {
			if cur.Len() > 0 {
				tokens = append(tokens, token{text: cur.String()})
				cur.Reset()
			}
			continue
		}
		cur.WriteRune(r)
	}

	if inQuote {
		return nil, fmt.Errorf("%w: unclosed quote in %q", ErrInvalidSpec, s)
	}
	if cur.Len() > 0 {
		tokens = append(tokens, token{text: cur.String()})
	}
	return tokens, nil
}

func (s *Spec) addToken(tok token) error {
	if tok.quoted {
		s.Keywords = append(s.Keywords, strings.ToLower(tok.text))
		return nil
	}
	handled, err := s.tryAddDateOrIDToken(tok.text)
	if handled || err != nil {
		return err
	}
	return s.addCountIndexOrKeyword(tok.text)
}

func (s *Spec) tryAddDateOrIDToken(raw string) (bool, error) {
	lower := strings.ToLower(raw)
	switch {
	case strings.Contains(raw, rangeSeparator):
		return true, s.addDateRange(raw)
	case strings.HasPrefix(lower, "latest:"):
		return true, s.addLatestPrefix(raw)
	case s.tryAddExplicitID(raw):
		return true, nil
	case strings.HasPrefix(lower, "id:") || strings.HasPrefix(lower, "guid:"):
		return true, fmt.Errorf("%w: empty identifier in %q", ErrInvalidSpec, raw)
	case ambiguousHyphenDateRe.MatchString(raw):
		return true, fmt.Errorf("%w: ambiguous hyphenated date %q; use ISO YYYY-MM-DD or slash MM/DD/YYYY", ErrInvalidSpec, raw)
	case isoDateRe.MatchString(raw) || slashDateRe.MatchString(raw):
		return true, s.addExactDate(raw)
	case relativeSpanRe.MatchString(raw):
		return true, s.addRelativeSpan(raw)
	default:
		return false, nil
	}
}

func (s *Spec) addCountIndexOrKeyword(raw string) error {
	switch {
	case negCountRe.MatchString(raw):
		return s.addSignedCount(raw, true)
	case posCountRe.MatchString(raw):
		return s.addSignedCount(raw, false)
	case indexExprRe.MatchString(raw) && (strings.Contains(raw, "-") || strings.Contains(raw, ",")):
		return s.addIndexExpr(raw)
	case numericHyphenLikeRe.MatchString(raw) || numericSlashLikeRe.MatchString(raw):
		return fmt.Errorf("%w: malformed date or numeric selector %q", ErrInvalidSpec, raw)
	default:
		return s.addKeyword(raw)
	}
}

func (s *Spec) addLatestPrefix(raw string) error {
	val := strings.TrimSpace(raw[len("latest:"):])
	n, err := strconv.Atoi(val)
	if err != nil || n <= 0 {
		return fmt.Errorf("%w: %q requires a positive integer", ErrInvalidSpec, raw)
	}
	return s.setCount(-n, raw)
}

func (s *Spec) addSignedCount(raw string, negative bool) error {
	numStr := raw
	if negative {
		numStr = raw[1:]
	}
	n, err := strconv.Atoi(numStr)
	if err != nil || n <= 0 {
		return fmt.Errorf("%w: count %q must be a non-zero integer", ErrInvalidSpec, raw)
	}
	if negative {
		return s.setCount(-n, raw)
	}
	return s.setCount(n, raw)
}

func (s *Spec) setCount(count int, raw string) error {
	if s.hasCount {
		return fmt.Errorf("%w: multiple count selectors (%q conflicts with existing count)", ErrInvalidSpec, raw)
	}
	s.Count = count
	s.hasCount = true
	return nil
}

func (s *Spec) tryAddExplicitID(raw string) bool {
	lower := strings.ToLower(raw)
	var id string
	switch {
	case strings.HasPrefix(lower, "id:"):
		id = strings.TrimSpace(raw[3:])
	case strings.HasPrefix(lower, "guid:"):
		id = strings.TrimSpace(raw[5:])
	case strings.HasPrefix(raw, "yt:video:"):
		id = strings.TrimSpace(raw)
	case strings.HasPrefix(raw, "youtube:"):
		id = strings.TrimSpace(raw)
	default:
		return false
	}
	if id == "" {
		return false
	}
	for _, part := range strings.Split(id, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		s.addID(part)
	}
	return len(s.IDs) > 0
}

func (s *Spec) addID(id string) {
	if s.idSet == nil {
		s.idSet = make(map[string]bool)
		s.videoIDs = make(map[string]bool)
	}
	s.IDs = append(s.IDs, id)
	s.idSet[id] = true
	if rest, ok := strings.CutPrefix(id, "yt:video:"); ok && rest != "" {
		s.videoIDs[rest] = true
		s.idSet["youtube:"+rest] = true
	} else if rest, ok := strings.CutPrefix(id, "youtube:"); ok && rest != "" {
		s.videoIDs[rest] = true
		s.idSet["yt:video:"+rest] = true
	} else {
		s.videoIDs[id] = true
	}
}

func (s *Spec) addIndexExpr(raw string) error {
	if s.Indices == nil {
		s.Indices = make(map[int]bool)
	}
	parts := strings.Split(raw, ",")
	for _, part := range parts {
		if strings.Contains(part, "-") {
			bounds := strings.Split(part, "-")
			if len(bounds) != 2 {
				return fmt.Errorf("%w: invalid index range %q", ErrInvalidSpec, raw)
			}
			start, err1 := strconv.Atoi(bounds[0])
			end, err2 := strconv.Atoi(bounds[1])
			if err1 != nil || err2 != nil || start <= 0 || end < start {
				return fmt.Errorf("%w: invalid index range %q", ErrInvalidSpec, raw)
			}
			if end-start > 10000 {
				return fmt.Errorf("%w: index range %q is too large", ErrInvalidSpec, raw)
			}
			for i := start; i <= end; i++ {
				s.Indices[i] = true
				if i > s.MaxIndex {
					s.MaxIndex = i
				}
			}
			continue
		}
		idx, err := strconv.Atoi(part)
		if err != nil || idx <= 0 {
			return fmt.Errorf("%w: invalid index %q", ErrInvalidSpec, raw)
		}
		s.Indices[idx] = true
		if idx > s.MaxIndex {
			s.MaxIndex = idx
		}
	}
	return nil
}

func (s *Spec) addExactDate(raw string) error {
	iso, err := normalizeDateBound(raw, s.Location)
	if err != nil {
		return err
	}
	if _, err := timeframe.Resolve(timeframe.Flags{Ranges: []string{iso}}, timeframe.Options{Location: s.Location}); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidSpec, err)
	}
	s.Dates = append(s.Dates, dateSelector{raw: raw, rangeValue: iso})
	return nil
}

func (s *Spec) addRelativeSpan(raw string) error {
	ref := time.Now().In(s.Location)
	if _, err := timeframe.Resolve(timeframe.Flags{Since: raw}, timeframe.Options{
		Now:      func() time.Time { return ref },
		Location: s.Location,
	}); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidSpec, err)
	}
	s.Dates = append(s.Dates, dateSelector{raw: raw, sinceOnly: true, rangeValue: raw})
	return nil
}

func (s *Spec) addDateRange(raw string) error {
	if strings.Count(raw, rangeSeparator) != 1 {
		return fmt.Errorf("%w: invalid date range %q", ErrInvalidSpec, raw)
	}
	fromRaw, toRaw, _ := strings.Cut(raw, rangeSeparator)
	fromRaw = strings.TrimSpace(fromRaw)
	toRaw = strings.TrimSpace(toRaw)
	if fromRaw == "" && toRaw == "" {
		return fmt.Errorf("%w: empty date range %q", ErrInvalidSpec, raw)
	}

	fromNorm, err := normalizeDateBound(fromRaw, s.Location)
	if err != nil {
		return err
	}
	toNorm, err := normalizeDateBound(toRaw, s.Location)
	if err != nil {
		return err
	}

	normalized := fromNorm + rangeSeparator + toNorm
	ref := time.Now().In(s.Location)
	if _, err := timeframe.Resolve(timeframe.Flags{Ranges: []string{normalized}}, timeframe.Options{
		Now:      func() time.Time { return ref },
		Location: s.Location,
	}); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidSpec, err)
	}
	s.Dates = append(s.Dates, dateSelector{raw: raw, rangeValue: normalized})
	return nil
}

func normalizeDateBound(raw string, loc *time.Location) (string, error) {
	if raw == "" {
		return "", nil
	}
	if ambiguousHyphenDateRe.MatchString(raw) {
		return "", fmt.Errorf("%w: ambiguous hyphenated date %q; use ISO YYYY-MM-DD or slash MM/DD/YYYY", ErrInvalidSpec, raw)
	}
	if slashDateRe.MatchString(raw) {
		t, err := parseSlashDate(raw, loc)
		if err != nil {
			return "", err
		}
		return t.Format(time.DateOnly), nil
	}
	if isoDateRe.MatchString(raw) {
		if _, err := time.ParseInLocation(time.DateOnly, raw, loc); err != nil {
			return "", fmt.Errorf("%w: invalid date %q", ErrInvalidSpec, raw)
		}
		return raw, nil
	}
	return raw, nil
}

func parseSlashDate(raw string, loc *time.Location) (time.Time, error) {
	parts := strings.Split(raw, "/")
	if len(parts) != 3 {
		return time.Time{}, fmt.Errorf("%w: invalid slash date %q", ErrInvalidSpec, raw)
	}
	month, errM := strconv.Atoi(parts[0])
	day, errD := strconv.Atoi(parts[1])
	year, errY := strconv.Atoi(parts[2])
	if errM != nil || errD != nil || errY != nil || month < 1 || month > 12 || day < 1 || day > 31 {
		return time.Time{}, fmt.Errorf("%w: invalid MM/DD/YYYY date %q", ErrInvalidSpec, raw)
	}
	iso := fmt.Sprintf("%04d-%02d-%02d", year, month, day)
	t, err := time.ParseInLocation(time.DateOnly, iso, loc)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: invalid MM/DD/YYYY date %q", ErrInvalidSpec, raw)
	}
	return t, nil
}

func (s *Spec) addKeyword(raw string) error {
	if strings.HasPrefix(raw, "-") {
		return fmt.Errorf("%w: unrecognized selector %q", ErrInvalidSpec, raw)
	}
	hasAlphaNum := false
	for _, r := range raw {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			hasAlphaNum = true
			break
		}
	}
	if !hasAlphaNum {
		return fmt.Errorf("%w: invalid token %q", ErrInvalidSpec, raw)
	}
	s.Keywords = append(s.Keywords, strings.ToLower(raw))
	return nil
}
